package registry

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Plugin repositories are extra sources next to the signed official catalog: a GitHub
// repository whose releases carry a plugin built by its own CI (see GitHubSource). Each is
// community, third_party or private; a private one needs a read token. They are saved in
// <PluginPath>/.repositories.json beside the install records, tokens sealed with AES-GCM.

// Repository kinds.
const (
	RepoKindCommunity  = "community"
	RepoKindThirdParty = "third_party"
	RepoKindPrivate    = "private"
)

// Error codes for repositories.
const (
	CodeRepoInvalid  = "REPOSITORY_INVALID"
	CodeRepoNotFound = "REPOSITORY_NOT_FOUND"
	CodeRepoAuth     = "REPOSITORY_AUTH_FAILED"
)

// Repository is one plugin source. TokenSealed is never sent to a client.
type Repository struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	Kind               string    `json:"kind"`
	URL                string    `json:"url"`
	Enabled            bool      `json:"enabled"`
	IncludePrereleases bool      `json:"include_prereleases,omitempty"`
	TokenSealed        string    `json:"token_sealed,omitempty"`
	TokenHint          string    `json:"token_hint,omitempty"`
	CreatedBy          string    `json:"created_by,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// RepositoryView is what the API returns: the token only as "set" and its last characters.
type RepositoryView struct {
	ID                 string    `json:"id"`
	Name               string    `json:"name"`
	Kind               string    `json:"kind"`
	URL                string    `json:"url"`
	Enabled            bool      `json:"enabled"`
	IncludePrereleases bool      `json:"include_prereleases"`
	HasToken           bool      `json:"has_token"`
	TokenHint          string    `json:"token_hint,omitempty"`
	CreatedBy          string    `json:"created_by,omitempty"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
	// Filled by the catalog: what the repository offers right now.
	PluginID      string `json:"plugin_id,omitempty"`
	LatestVersion string `json:"latest_version,omitempty"`
	CheckedAt     string `json:"checked_at,omitempty"`
	Error         string `json:"error,omitempty"`
}

// View hides the token.
func (r Repository) View() RepositoryView {
	return RepositoryView{
		ID: r.ID, Name: r.Name, Kind: r.Kind, URL: r.URL, Enabled: r.Enabled,
		IncludePrereleases: r.IncludePrereleases, HasToken: r.TokenSealed != "", TokenHint: r.TokenHint,
		CreatedBy: r.CreatedBy, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
}

// RepositoryInput creates or changes a repository. Token nil keeps the saved one; "" removes it.
type RepositoryInput struct {
	Name               string  `json:"name"`
	Kind               string  `json:"kind"`
	URL                string  `json:"url"`
	Enabled            *bool   `json:"enabled"`
	IncludePrereleases *bool   `json:"include_prereleases"`
	Token              *string `json:"token"`
}

var githubRepoPath = regexp.MustCompile(`^/([A-Za-z0-9_.-]+)/([A-Za-z0-9_.-]+?)(?:\.git)?/?$`)

// ParseGitHubRepo returns owner and repo from https://github.com/<owner>/<repo>.
func ParseGitHubRepo(raw string) (owner, repo string, err error) {
	u, perr := url.Parse(strings.TrimSpace(raw))
	if perr != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") {
		return "", "", coded(CodeRepoInvalid, "repository URL must be https://github.com/<owner>/<repo>", perr)
	}
	m := githubRepoPath.FindStringSubmatch(u.Path)
	if m == nil {
		return "", "", coded(CodeRepoInvalid, "repository URL must be https://github.com/<owner>/<repo>", nil)
	}
	return m[1], m[2], nil
}

// RepositoryStore keeps repositories in one JSON file. Key seals tokens (32 bytes).
type RepositoryStore struct {
	Path string
	Key  []byte
	mu   sync.Mutex
}

// RepositoryKey derives the token key from the engine secret, so a copied file alone is useless.
func RepositoryKey(engineSecret string) []byte {
	if strings.TrimSpace(engineSecret) == "" {
		return nil
	}
	sum := sha256.Sum256([]byte("apito-plugin-repository-token:v1\x00" + engineSecret))
	return sum[:]
}

// RepositoriesPath is where a plugin folder keeps its repositories.
func RepositoriesPath(pluginPath string) string {
	return filepath.Join(pluginPath, ".repositories.json")
}

func (s *RepositoryStore) load() ([]Repository, error) {
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rows []Repository
	if err := json.Unmarshal(b, &rows); err != nil {
		return nil, fmt.Errorf("read %s: %w", s.Path, err)
	}
	return rows, nil
}

func (s *RepositoryStore) save(rows []Repository) error {
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].CreatedAt.Before(rows[j].CreatedAt) })
	b, err := json.MarshalIndent(rows, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o755); err != nil {
		return err
	}
	tmp := s.Path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.Path)
}

// List returns every repository.
func (s *RepositoryStore) List() ([]Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

// Get returns one repository.
func (s *RepositoryStore) Get(id string) (*Repository, error) {
	rows, err := s.List()
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if rows[i].ID == id {
			return &rows[i], nil
		}
	}
	return nil, coded(CodeRepoNotFound, "repository not found", nil)
}

// Token opens a repository's saved token ("" when none).
func (s *RepositoryStore) Token(r *Repository) (string, error) {
	if r == nil || r.TokenSealed == "" {
		return "", nil
	}
	return openToken(s.Key, r.TokenSealed)
}

// Create adds a repository. The id is derived from the GitHub owner/repo.
func (s *RepositoryStore) Create(in RepositoryInput, actor string, now time.Time) (*Repository, error) {
	owner, repo, err := ParseGitHubRepo(in.URL)
	if err != nil {
		return nil, err
	}
	r := Repository{
		ID:        strings.ToLower(owner + "-" + repo),
		URL:       "https://github.com/" + owner + "/" + repo,
		Enabled:   true,
		CreatedBy: actor,
		CreatedAt: now.UTC(),
		UpdatedAt: now.UTC(),
	}
	if err := s.apply(&r, in, true); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.load()
	if err != nil {
		return nil, err
	}
	for _, o := range rows {
		if o.ID == r.ID {
			return nil, coded(CodeRepoInvalid, "this repository is already added", nil)
		}
	}
	rows = append(rows, r)
	if err := s.save(rows); err != nil {
		return nil, err
	}
	return &r, nil
}

// Update changes a repository's name, kind, switches or token. The URL cannot change.
func (s *RepositoryStore) Update(id string, in RepositoryInput, now time.Time) (*Repository, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.load()
	if err != nil {
		return nil, err
	}
	for i := range rows {
		if rows[i].ID != id {
			continue
		}
		r := rows[i]
		in.URL = ""
		if err := s.apply(&r, in, false); err != nil {
			return nil, err
		}
		r.UpdatedAt = now.UTC()
		rows[i] = r
		if err := s.save(rows); err != nil {
			return nil, err
		}
		return &r, nil
	}
	return nil, coded(CodeRepoNotFound, "repository not found", nil)
}

// Delete removes a repository. Installed plugins stay installed.
func (s *RepositoryStore) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.load()
	if err != nil {
		return err
	}
	out := rows[:0]
	found := false
	for _, r := range rows {
		if r.ID == id {
			found = true
			continue
		}
		out = append(out, r)
	}
	if !found {
		return coded(CodeRepoNotFound, "repository not found", nil)
	}
	return s.save(out)
}

func (s *RepositoryStore) apply(r *Repository, in RepositoryInput, creating bool) error {
	if name := strings.TrimSpace(in.Name); name != "" {
		r.Name = name
	} else if creating {
		r.Name = strings.TrimPrefix(r.URL, "https://github.com/")
	}
	if kind := strings.TrimSpace(in.Kind); kind != "" || creating {
		switch kind {
		case "":
			kind = RepoKindCommunity
		case RepoKindCommunity, RepoKindThirdParty, RepoKindPrivate:
		default:
			return coded(CodeRepoInvalid, "kind must be community, third_party or private", nil)
		}
		r.Kind = kind
	}
	if in.Enabled != nil {
		r.Enabled = *in.Enabled
	}
	if in.IncludePrereleases != nil {
		r.IncludePrereleases = *in.IncludePrereleases
	}
	if in.Token != nil {
		tok := strings.TrimSpace(*in.Token)
		if tok == "" {
			r.TokenSealed, r.TokenHint = "", ""
		} else {
			sealed, err := sealToken(s.Key, tok)
			if err != nil {
				return err
			}
			r.TokenSealed = sealed
			r.TokenHint = tokenHint(tok)
		}
	}
	if r.Kind == RepoKindPrivate && r.TokenSealed == "" {
		return coded(CodeRepoInvalid, "a private repository needs a read token", nil)
	}
	return nil
}

func tokenHint(tok string) string {
	if len(tok) <= 8 {
		return "…"
	}
	return "…" + tok[len(tok)-4:]
}

func sealToken(key []byte, tok string) (string, error) {
	if len(key) != 32 {
		return "", coded(CodeRepoInvalid, "the engine has no secret to protect repository tokens (BRANKA_KEY)", nil)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(tok), []byte("plugin-repository"))), nil
}

func openToken(key []byte, sealed string) (string, error) {
	if len(key) != 32 {
		return "", coded(CodeRepoAuth, "the engine has no secret to open repository tokens (BRANKA_KEY)", nil)
	}
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil {
		return "", coded(CodeRepoAuth, "saved token is unreadable: enter it again", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", coded(CodeRepoAuth, "saved token is unreadable: enter it again", nil)
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], []byte("plugin-repository"))
	if err != nil {
		return "", coded(CodeRepoAuth, "saved token cannot be opened (engine secret changed?): enter it again", err)
	}
	return string(plain), nil
}
