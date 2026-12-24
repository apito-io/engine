package registry

import (
	"context"
	"net/http"
	"sync"
	"time"
)

// RepositoryCatalog reads every enabled repository and caches what each offers, so the
// Plugins page does not call GitHub on every load (default 5 minutes; Refresh forces it).
type RepositoryCatalog struct {
	Store   *RepositoryStore
	HTTP    *http.Client
	APIBase string
	TTL     time.Duration

	mu    sync.Mutex
	cache map[string]repoResult
}

type repoResult struct {
	entry *CatalogEntry
	err   error
	at    time.Time
}

func (rc *RepositoryCatalog) ttl() time.Duration {
	if rc.TTL > 0 {
		return rc.TTL
	}
	return 5 * time.Minute
}

func (rc *RepositoryCatalog) source(r Repository) (*GitHubSource, error) {
	tok, err := rc.Store.Token(&r)
	if err != nil {
		return nil, err
	}
	return &GitHubSource{Repo: r, Token: tok, HTTP: rc.HTTP, APIBase: rc.APIBase}, nil
}

func (rc *RepositoryCatalog) read(ctx context.Context, r Repository, force bool) repoResult {
	rc.mu.Lock()
	if rc.cache == nil {
		rc.cache = map[string]repoResult{}
	}
	cached, ok := rc.cache[r.ID]
	rc.mu.Unlock()
	if ok && !force && time.Since(cached.at) < rc.ttl() && cached.at.After(r.UpdatedAt) {
		return cached
	}
	res := repoResult{at: time.Now()}
	src, err := rc.source(r)
	if err == nil {
		res.entry, err = src.Latest(ctx)
	}
	res.err = err
	rc.mu.Lock()
	rc.cache[r.ID] = res
	rc.mu.Unlock()
	return res
}

// Forget drops a repository's cached answer (after it is changed or removed).
func (rc *RepositoryCatalog) Forget(id string) {
	rc.mu.Lock()
	delete(rc.cache, id)
	rc.mu.Unlock()
}

// Read returns the entries of enabled repositories and a view of every repository with what
// it offers or why it failed.
func (rc *RepositoryCatalog) Read(ctx context.Context, force bool) ([]CatalogEntry, []RepositoryView, error) {
	if rc == nil || rc.Store == nil {
		return nil, nil, nil
	}
	rows, err := rc.Store.List()
	if err != nil {
		return nil, nil, err
	}
	var entries []CatalogEntry
	views := make([]RepositoryView, 0, len(rows))
	for _, r := range rows {
		v := r.View()
		if r.Enabled {
			res := rc.read(ctx, r, force)
			v.CheckedAt = res.at.UTC().Format(time.RFC3339)
			if res.err != nil {
				v.Error = res.err.Error()
			} else if res.entry != nil {
				v.PluginID = res.entry.ID
				v.LatestVersion = res.entry.PluginVersion
				entries = append(entries, *res.entry)
			}
		}
		views = append(views, v)
	}
	return entries, views, nil
}

// Check reads one repository now (Test connection), enabled or not.
func (rc *RepositoryCatalog) Check(ctx context.Context, id string) (RepositoryView, error) {
	r, err := rc.Store.Get(id)
	if err != nil {
		return RepositoryView{}, err
	}
	res := rc.read(ctx, *r, true)
	v := r.View()
	v.CheckedAt = res.at.UTC().Format(time.RFC3339)
	if res.err != nil {
		v.Error = res.err.Error()
		return v, nil
	}
	v.PluginID = res.entry.ID
	v.LatestVersion = res.entry.PluginVersion
	return v, nil
}

// Find returns a repository's current entry for a plugin and the token to download it, reading
// GitHub again so an install never uses a stale answer.
func (rc *RepositoryCatalog) Find(ctx context.Context, pluginID string) (*CatalogEntry, string, error) {
	if rc == nil || rc.Store == nil {
		return nil, "", nil
	}
	rows, err := rc.Store.List()
	if err != nil {
		return nil, "", err
	}
	var lastErr error
	for _, r := range rows {
		if !r.Enabled {
			continue
		}
		res := rc.read(ctx, r, true)
		if res.err != nil {
			lastErr = res.err
			continue
		}
		if res.entry != nil && res.entry.ID == pluginID {
			tok, err := rc.Store.Token(&r)
			if err != nil {
				return nil, "", err
			}
			return res.entry, tok, nil
		}
	}
	return nil, "", lastErr
}
