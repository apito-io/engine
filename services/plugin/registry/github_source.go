package registry

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	plugin "github.com/apito-io/engine/services/plugin"
)

// GitHubSource reads one plugin from a GitHub repository whose CI publishes, per tag vX.Y.Z,
// a release with <id>-vX.Y.Z-<os>-<arch>.zip assets and <id>-vX.Y.Z-checksums.txt (sha256sum
// format). Metadata (id, runtime, capabilities, contributions) comes from config.yml at the tag.
// A token is sent only to api.github.com; assets are downloaded through the API, so private
// repositories work the same way.
type GitHubSource struct {
	Repo    Repository
	Token   string
	HTTP    *http.Client
	APIBase string // default https://api.github.com (tests point it at a local server)
}

type ghRelease struct {
	TagName    string    `json:"tag_name"`
	Draft      bool      `json:"draft"`
	Prerelease bool      `json:"prerelease"`
	Assets     []ghAsset `json:"assets"`
}

type ghAsset struct {
	Name   string `json:"name"`
	URL    string `json:"url"` // API URL: download with Accept: application/octet-stream
	Size   int64  `json:"size"`
	Digest string `json:"digest"` // "sha256:<hex>" on newer releases
}

var zipAssetName = regexp.MustCompile(`^(.+)-(v?\d+\.\d+\.\d+[0-9A-Za-z.+-]*)-(linux|darwin|windows)-(amd64|arm64)\.zip$`)

const maxMetaBytes = 1 << 20

func (g *GitHubSource) api() string {
	if g.APIBase != "" {
		return strings.TrimRight(g.APIBase, "/")
	}
	return "https://" + tokenHost
}

func (g *GitHubSource) client() *http.Client {
	if g.HTTP != nil {
		return g.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second, CheckRedirect: boundedRedirects}
}

func (g *GitHubSource) get(ctx context.Context, rawURL, accept string) ([]byte, error) {
	if !AllowLocalhostDownloads || !strings.HasPrefix(rawURL, "http://") {
		if err := rejectBadURL(rawURL); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "ApitoEngine-plugin-repository")
	setRepoAuth(req, g.Token)
	resp, err := g.client().Do(req)
	if err != nil {
		return nil, coded(CodeRegistryUnavailable, "GitHub is not reachable", err)
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, coded(CodeRepoAuth, "GitHub refused the token (401): check it is valid and not expired", nil)
	case resp.StatusCode == http.StatusForbidden:
		return nil, coded(CodeRepoAuth, "GitHub refused access (403): the token needs Contents read access, or the rate limit is reached", nil)
	case resp.StatusCode == http.StatusNotFound:
		msg := "repository or file not found (404)"
		if g.Token == "" {
			msg += ": a private repository needs a token"
		}
		return nil, coded(CodeRepoAuth, msg, nil)
	case resp.StatusCode != http.StatusOK:
		return nil, coded(CodeRegistryUnavailable, fmt.Sprintf("GitHub answered %d", resp.StatusCode), nil)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxMetaBytes))
}

// Latest returns the newest installable release as a catalog entry.
func (g *GitHubSource) Latest(ctx context.Context) (*CatalogEntry, error) {
	owner, repo, err := ParseGitHubRepo(g.Repo.URL)
	if err != nil {
		return nil, err
	}
	base := fmt.Sprintf("%s/repos/%s/%s", g.api(), owner, repo)
	raw, err := g.get(ctx, base+"/releases?per_page=30", "application/vnd.github+json")
	if err != nil {
		return nil, err
	}
	var releases []ghRelease
	if err := json.Unmarshal(raw, &releases); err != nil {
		return nil, coded(CodeRegistryUnavailable, "unreadable releases list", err)
	}
	var lastErr error
	for _, rel := range releases {
		if rel.Draft || (rel.Prerelease && !g.Repo.IncludePrereleases) {
			continue
		}
		entry, err := g.entryFor(ctx, base, rel)
		if err != nil {
			lastErr = err
			continue
		}
		if entry != nil {
			return entry, nil
		}
	}
	if lastErr != nil {
		return nil, lastErr
	}
	return nil, coded(CodeNotFound, "no release with plugin zips and checksums yet (push a vX.Y.Z tag)", nil)
}

func (g *GitHubSource) entryFor(ctx context.Context, base string, rel ghRelease) (*CatalogEntry, error) {
	var zips []ghAsset
	var sums *ghAsset
	for i, a := range rel.Assets {
		switch {
		case strings.HasSuffix(a.Name, "-checksums.txt"):
			sums = &rel.Assets[i]
		case zipAssetName.MatchString(a.Name):
			zips = append(zips, a)
		}
	}
	if len(zips) == 0 {
		return nil, nil
	}
	cfgRaw, err := g.get(ctx, fmt.Sprintf("%s/contents/config.yml?ref=%s", base, rel.TagName), "application/vnd.github.raw+json")
	if err != nil {
		return nil, fmt.Errorf("config.yml at %s: %w", rel.TagName, err)
	}
	var cfg plugin.YAMLPluginConfig
	if err := yaml.Unmarshal(cfgRaw, &cfg); err != nil || strings.TrimSpace(cfg.Plugin.ID) == "" {
		return nil, coded(CodeConfigMismatch, "config.yml at "+rel.TagName+" has no plugin id", err)
	}
	p := cfg.Plugin
	checksums := map[string]string{}
	if sums != nil {
		if b, err := g.get(ctx, sums.URL, "application/octet-stream"); err == nil {
			checksums = parseChecksums(b)
		}
	}
	version := strings.TrimPrefix(rel.TagName, "v")
	entry := &CatalogEntry{
		ID:            p.ID,
		Name:          firstNonEmpty(p.Title, p.ID),
		Publisher:     p.Author,
		Repository:    g.Repo.URL,
		Description:   p.Description,
		Icon:          p.Icon,
		Language:      p.Language,
		Capabilities:  p.Capabilities,
		PluginVersion: version,
		Trust:         g.Repo.Kind,
		Status:        "available",
		Runtime: RuntimeContract{
			ID: p.ID, Version: version, BinaryPath: p.BinaryPath, Capabilities: p.Capabilities,
			Handshake: Handshake{
				ProtocolVersion:  p.HandshakeConfig.ProtocolVersion,
				MagicCookieKey:   p.HandshakeConfig.MagicCookieKey,
				MagicCookieValue: p.HandshakeConfig.MagicCookieValue,
			},
		},
		Contributions:    p.Contributions,
		SourceRepository: g.Repo.ID,
	}
	for _, a := range zips {
		m := zipAssetName.FindStringSubmatch(a.Name)
		if m[1] != p.ID {
			continue
		}
		sha := checksums[a.Name]
		if sha == "" && strings.HasPrefix(a.Digest, "sha256:") {
			sha = strings.TrimPrefix(a.Digest, "sha256:")
		}
		if sha == "" || a.URL == "" {
			continue // never offer an asset we cannot verify
		}
		entry.Releases = append(entry.Releases, ReleaseAsset{OS: m[3], Arch: m[4], URL: a.URL, Size: a.Size, SHA256: strings.ToLower(sha)})
	}
	if len(entry.Releases) == 0 {
		return nil, coded(CodeChecksumMismatch, "release "+rel.TagName+" has no zips with a checksum for "+p.ID, nil)
	}
	return entry, nil
}

// parseChecksums reads sha256sum output: "<hex>  <name>" (name may carry * or a path).
func parseChecksums(b []byte) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 2 || len(f[0]) != 64 {
			continue
		}
		out[path.Base(strings.TrimPrefix(f[1], "*"))] = strings.ToLower(f[0])
	}
	return out
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
