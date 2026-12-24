package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testRepoConfig = `plugin:
  id: "hc-test-plugin"
  title: "Test plugin"
  author: "Acme"
  version: "1.0.0"
  binary_path: "hc-test-plugin"
  capabilities:
    - project.graphql
  handshake_config:
    protocol_version: 1
    magic_cookie_key: "APITO_PLUGIN"
    magic_cookie_value: "apito_plugin_magic_cookie_v1"
`

// fakeGitHub serves releases, config.yml and assets like api.github.com for a private repo.
type fakeGitHub struct {
	mu       sync.Mutex
	token    string
	zip      []byte
	sha      string
	tags     []string
	sawToken bool
}

func (f *fakeGitHub) handler(base func() string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer "+f.token {
			http.NotFound(w, r) // GitHub hides private repositories without a token
			return
		}
		f.sawToken = true
		switch {
		case r.URL.Path == "/repos/acme/hc-test-plugin/releases":
			var rels []map[string]any
			for i := len(f.tags) - 1; i >= 0; i-- {
				tag := f.tags[i]
				rels = append(rels, map[string]any{
					"tag_name": tag,
					"assets": []map[string]any{
						{"name": "hc-test-plugin-" + tag + "-linux-amd64.zip", "url": base() + "/repos/acme/hc-test-plugin/releases/assets/zip-" + tag, "size": len(f.zip)},
						{"name": "hc-test-plugin-" + tag + "-checksums.txt", "url": base() + "/repos/acme/hc-test-plugin/releases/assets/sums-" + tag, "size": 100},
					},
				})
			}
			rels = append([]map[string]any{{"tag_name": "v9.0.0", "draft": true}}, rels...)
			_ = json.NewEncoder(w).Encode(rels)
		case r.URL.Path == "/repos/acme/hc-test-plugin/contents/config.yml":
			_, _ = w.Write([]byte(testRepoConfig))
		case strings.HasPrefix(r.URL.Path, "/repos/acme/hc-test-plugin/releases/assets/zip-"):
			_, _ = w.Write(f.zip)
		case strings.HasPrefix(r.URL.Path, "/repos/acme/hc-test-plugin/releases/assets/sums-"):
			tag := strings.TrimPrefix(r.URL.Path, "/repos/acme/hc-test-plugin/releases/assets/sums-")
			fmt.Fprintf(w, "%s  hc-test-plugin-%s-linux-amd64.zip\n", f.sha, tag)
		default:
			http.NotFound(w, r)
		}
	}
}

func setupFakeGitHub(t *testing.T) (*fakeGitHub, *httptest.Server) {
	t.Helper()
	AllowLocalhostDownloads = true
	oldHost := tokenHost
	t.Cleanup(func() { AllowLocalhostDownloads = false; tokenHost = oldHost })
	zipPath, _, sha := writeGoodZip(t, t.TempDir(), "hc-test-plugin")
	b, err := os.ReadFile(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	gh := &fakeGitHub{token: "ghp_test_token_123456", zip: b, sha: sha, tags: []string{"v1.0.0"}}
	var srv *httptest.Server
	srv = httptest.NewServer(gh.handler(func() string { return srv.URL }))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	tokenHost = u.Hostname()
	return gh, srv
}

func TestRepositoryStoreSealsTokens(t *testing.T) {
	dir := t.TempDir()
	st := &RepositoryStore{Path: RepositoriesPath(dir), Key: RepositoryKey("0123456789abcdef0123456789abcdef")}
	if _, err := st.Create(RepositoryInput{URL: "https://github.com/acme/hc-test-plugin", Kind: RepoKindPrivate}, "admin", time.Now()); err == nil {
		t.Fatal("private repository without a token accepted")
	}
	if _, err := st.Create(RepositoryInput{URL: "https://gitlab.com/acme/x"}, "admin", time.Now()); err == nil {
		t.Fatal("non-GitHub URL accepted")
	}
	tok := "ghp_secret_value_987654"
	r, err := st.Create(RepositoryInput{URL: "https://github.com/acme/hc-test-plugin.git", Kind: RepoKindPrivate, Token: &tok}, "admin", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if r.ID != "acme-hc-test-plugin" || r.URL != "https://github.com/acme/hc-test-plugin" || !r.Enabled {
		t.Fatalf("repository %+v", r)
	}
	raw, _ := os.ReadFile(RepositoriesPath(dir))
	if strings.Contains(string(raw), tok) {
		t.Fatal("token saved in plain text")
	}
	if v := r.View(); !v.HasToken || v.TokenHint != "…7654" {
		t.Fatalf("view %+v", v)
	}
	if got, err := st.Token(r); err != nil || got != tok {
		t.Fatalf("token %q %v", got, err)
	}
	other := &RepositoryStore{Path: st.Path, Key: RepositoryKey("another-engine-secret-000000000000")}
	if _, err := other.Token(r); err == nil {
		t.Fatal("token opened with another engine secret")
	}
	if _, err := st.Create(RepositoryInput{URL: "https://github.com/acme/hc-test-plugin", Token: &tok}, "admin", time.Now()); err == nil {
		t.Fatal("duplicate repository accepted")
	}
	empty := ""
	if _, err := st.Update(r.ID, RepositoryInput{Token: &empty}, time.Now()); err == nil {
		t.Fatal("token removed from a private repository")
	}
	if err := st.Delete(r.ID); err != nil {
		t.Fatal(err)
	}
	if rows, _ := st.List(); len(rows) != 0 {
		t.Fatalf("rows after delete: %d", len(rows))
	}
}

func TestRepositoryInstallAndUpdate(t *testing.T) {
	gh, srv := setupFakeGitHub(t)
	dir := t.TempDir()
	st := &RepositoryStore{Path: RepositoriesPath(dir), Key: RepositoryKey("0123456789abcdef0123456789abcdef")}
	tok := gh.token
	if _, err := st.Create(RepositoryInput{URL: "https://github.com/acme/hc-test-plugin", Kind: RepoKindPrivate, Token: &tok}, "admin", time.Now()); err != nil {
		t.Fatal(err)
	}
	rc := &RepositoryCatalog{Store: st, APIBase: srv.URL}
	ctx := context.Background()
	entries, views, err := rc.Read(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].ID != "hc-test-plugin" || entries[0].PluginVersion != "1.0.0" || entries[0].Releases[0].SHA256 != gh.sha {
		t.Fatalf("entries %+v views %+v", entries, views)
	}
	if views[0].LatestVersion != "1.0.0" || views[0].Error != "" {
		t.Fatalf("view %+v", views[0])
	}

	in := &Installer{PluginPath: dir, EngineVersion: "2.15.0", Repos: rc, GOOS: "linux", GOARCH: "amd64"}
	rec, err := in.Install(ctx, "hc-test-plugin", "", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Repository != "acme-hc-test-plugin" || rec.Version != "1.0.0" {
		t.Fatalf("record %+v", rec)
	}
	if _, err := os.Stat(filepath.Join(dir, "hc-test-plugin", "hc-test-plugin")); err != nil {
		t.Fatal(err)
	}

	gh.mu.Lock()
	gh.tags = append(gh.tags, "v1.1.0")
	gh.mu.Unlock()
	entries, _, _ = rc.Read(ctx, true)
	merged := Merge(WithRepositories(nil, entries, map[string]bool{"hc-test-plugin": true}),
		map[string]InstalledInfo{"hc-test-plugin": {Version: "1.0.0", Health: "loaded", Source: SourceRepository}}, "2.15.0", "linux", "amd64")
	if len(merged) != 1 || !merged[0].UpdateAvailable || merged[0].PluginVersion != "1.1.0" || merged[0].Source != SourceRepository {
		t.Fatalf("merged %+v", merged)
	}
	rec, err = in.Update(ctx, "hc-test-plugin", "admin")
	if err != nil {
		t.Fatal(err)
	}
	if rec.Version != "1.1.0" || rec.PreviousVersion != "1.0.0" {
		t.Fatalf("update record %+v", rec)
	}
}

func TestRepositoryWithoutTokenSaysSo(t *testing.T) {
	_, srv := setupFakeGitHub(t)
	src := &GitHubSource{Repo: Repository{ID: "x", URL: "https://github.com/acme/hc-test-plugin", Kind: RepoKindCommunity}, APIBase: srv.URL}
	_, err := src.Latest(context.Background())
	if err == nil || !strings.Contains(err.Error(), "needs a token") {
		t.Fatalf("err %v", err)
	}
}

func TestRedirectDropsToken(t *testing.T) {
	req, _ := http.NewRequest(http.MethodGet, "https://objects.githubusercontent.com/asset", nil)
	req.Header.Set("Authorization", "Bearer secret")
	if err := boundedRedirects(req, []*http.Request{{}}); err != nil {
		t.Fatal(err)
	}
	if req.Header.Get("Authorization") != "" {
		t.Fatal("token forwarded to the asset host")
	}
	set, _ := http.NewRequest(http.MethodGet, "https://objects.githubusercontent.com/asset", nil)
	setRepoAuth(set, "secret")
	if set.Header.Get("Authorization") != "" {
		t.Fatal("token sent to a host other than the API")
	}
}

func TestOfficialCatalogWinsUnlessInstalledFromRepository(t *testing.T) {
	official := &Catalog{Plugins: []CatalogEntry{{ID: "p", PluginVersion: "1.0.0", Trust: "official", Status: "available", Releases: []ReleaseAsset{{OS: "linux", Arch: "amd64", URL: "u", SHA256: "s"}}}}}
	repo := []CatalogEntry{{ID: "p", PluginVersion: "2.0.0", Trust: RepoKindPrivate, Status: "available", SourceRepository: "r"}}
	if got := WithRepositories(official, repo, nil); got.Plugins[0].PluginVersion != "1.0.0" {
		t.Fatal("repository replaced an installable official plugin")
	}
	if got := WithRepositories(official, repo, map[string]bool{"p": true}); got.Plugins[0].PluginVersion != "2.0.0" {
		t.Fatal("plugin installed from a repository does not follow it")
	}
	stub := &Catalog{Plugins: []CatalogEntry{{ID: "p", Status: "catalog-stub", Trust: "official"}}}
	if got := WithRepositories(stub, repo, nil); got.Plugins[0].SourceRepository != "r" {
		t.Fatal("repository did not replace a catalog stub")
	}
}
