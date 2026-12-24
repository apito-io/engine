package registry

import (
	"runtime"
	"strings"
)

// Where an installed plugin came from.
const (
	SourceCatalog = "catalog" // installed from the catalog (an install record exists)
	SourceLocal   = "local"   // placed in the plugins folder by hand or by a build
	// SourceRepository: installed from a plugin repository (install record with a repository).
	SourceRepository = "repository"
)

// InstalledInfo is local host state for a plugin id.
type InstalledInfo struct {
	Version  string
	Health   string
	Source   string             // SourceCatalog | SourceLocal
	Manifest *InstalledManifest // the installed plugin's own config.yml details
}

// InstalledManifest is what the installed plugin says about itself.
type InstalledManifest struct {
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	Icon        string `json:"icon,omitempty"`
	Author      string `json:"author,omitempty"`
}

// Merge overlays signed catalog metadata with local install/health.
func Merge(cat *Catalog, installed map[string]InstalledInfo, engineVer, goos, goarch string) []MergedPlugin {
	if goos == "" {
		goos = runtime.GOOS
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	if installed == nil {
		installed = map[string]InstalledInfo{}
	}
	seen := map[string]struct{}{}
	var out []MergedPlugin
	if cat != nil {
		for _, e := range cat.Plugins {
			m := mergeOne(e, installed[e.ID], engineVer, goos, goarch)
			out = append(out, m)
			seen[e.ID] = struct{}{}
		}
	}
	for id, info := range installed {
		if _, ok := seen[id]; ok {
			continue
		}
		entry := CatalogEntry{
			ID:            id,
			Name:          id,
			PluginVersion: info.Version,
			Status:        "installed-local",
			Trust:         "community",
		}
		if mf := info.Manifest; mf != nil {
			if strings.TrimSpace(mf.Name) != "" {
				entry.Name = mf.Name
			}
			entry.Description = mf.Description
			entry.Icon = mf.Icon
			entry.Publisher = mf.Author
		}
		out = append(out, MergedPlugin{
			CatalogEntry:      entry,
			Installed:         true,
			InstalledVersion:  info.Version,
			Health:            info.Health,
			Source:            sourceOrLocal(info.Source),
			InstalledManifest: info.Manifest,
			Compatible:        true,
			PlatformSupported: true,
		})
	}
	return out
}

func mergeOne(e CatalogEntry, info InstalledInfo, engineVer, goos, goarch string) MergedPlugin {
	m := MergedPlugin{
		CatalogEntry:      e,
		Compatible:        CompatibleEngine(engineVer, e.EngineSemver),
		PlatformSupported: e.SelectRelease(goos, goarch) != nil,
	}
	if info.Version != "" || info.Health != "" {
		m.Installed = true
		m.InstalledVersion = info.Version
		m.Health = info.Health
		m.Source = sourceOrLocal(info.Source)
		m.InstalledManifest = info.Manifest
		m.LocalNewer = VersionNewer(info.Version, e.PluginVersion)
	}
	switch strings.ToLower(e.Status) {
	case "blocked":
		m.BlockedReason = "plugin is blocked in the registry"
		m.PlatformSupported = false
	case "catalog-stub":
		m.BlockedReason = "catalog stub; no reviewed release"
		m.PlatformSupported = false
	}
	if !m.Compatible {
		m.BlockedReason = "incompatible with this Engine version"
	}
	if m.Compatible && !m.PlatformSupported && e.Status == "available" && len(e.Releases) > 0 {
		m.BlockedReason = "no artifact for this host OS/architecture"
	}
	if m.Installed {
		// An update is only offered when the catalog has a release this host can install.
		m.UpdateAvailable = m.BlockedReason == "" && VersionNewer(e.PluginVersion, m.InstalledVersion)
		// The plugin already runs here: install blockers (stub, platform, engine range) don't apply.
		// A plugin the registry blocked stays flagged.
		if !strings.EqualFold(e.Status, "blocked") {
			m.BlockedReason = ""
		}
	}
	return m
}

func sourceOrLocal(s string) string {
	if s == SourceCatalog || s == SourceRepository {
		return s
	}
	return SourceLocal
}

// WithRepositories adds repository entries to the signed catalog. The signed catalog wins for a
// plugin it can install, unless the plugin was installed from a repository (fromRepo[id]), in
// which case its repository entry is the one that offers updates.
func WithRepositories(cat *Catalog, repo []CatalogEntry, fromRepo map[string]bool) *Catalog {
	if len(repo) == 0 {
		return cat
	}
	out := &Catalog{}
	if cat != nil {
		out.SchemaVersion, out.GeneratedAt = cat.SchemaVersion, cat.GeneratedAt
		out.Plugins = append(out.Plugins, cat.Plugins...)
	}
	for _, e := range repo {
		idx := -1
		for i := range out.Plugins {
			if out.Plugins[i].ID == e.ID {
				idx = i
				break
			}
		}
		switch {
		case idx < 0:
			out.Plugins = append(out.Plugins, e)
		case out.Plugins[idx].SourceRepository != "":
			// Two repositories offer the same id: keep the first.
		case fromRepo[e.ID] || installable(&out.Plugins[idx]) != nil:
			out.Plugins[idx] = e
		}
	}
	return out
}
