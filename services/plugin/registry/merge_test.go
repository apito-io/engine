package registry

import "testing"

func TestMergeLocalAndRemote(t *testing.T) {
	cat := &Catalog{SchemaVersion: 1, Plugins: []CatalogEntry{{
		ID: "hc-test-plugin", Name: "Test", PluginVersion: "1.1.0",
		Status: "available", EngineSemver: ">=2.0.0",
		Releases: []ReleaseAsset{{OS: "linux", Arch: "amd64", URL: "https://github.com/apito-io/x/releases/download/v1/x.zip", SHA256: "ab"}},
	}}}
	out := Merge(cat, map[string]InstalledInfo{"hc-test-plugin": {Version: "1.0.0", Health: "loaded"}}, "2.4.49", "linux", "amd64")
	if len(out) != 1 {
		t.Fatalf("len=%d", len(out))
	}
	if !out[0].Installed || !out[0].UpdateAvailable || out[0].Health != "loaded" {
		t.Fatalf("%+v", out[0])
	}
}

func TestMergeInstalledSourceAndUpdates(t *testing.T) {
	rel := []ReleaseAsset{{OS: "linux", Arch: "amd64", URL: "https://github.com/apito-io/x/releases/download/v1/x.zip", SHA256: "ab"}}
	cat := &Catalog{Plugins: []CatalogEntry{
		{ID: "stub", Name: "Stub", Status: "catalog-stub", PluginVersion: "1.0.0"},
		{ID: "real", Name: "Real", Status: "available", PluginVersion: "0.1.5", EngineSemver: ">=2.0.0", Releases: rel},
		{ID: "older", Name: "Older", Status: "available", PluginVersion: "0.0.1", EngineSemver: ">=2.0.0", Releases: rel},
		{ID: "bad", Name: "Bad", Status: "blocked", PluginVersion: "9.0.0"},
	}}
	mf := &InstalledManifest{Name: "Event webhooks", Description: "Send events"}
	installed := map[string]InstalledInfo{
		"stub":  {Version: "0.2.0", Health: "loaded", Manifest: mf},
		"real":  {Version: "0.1.1", Health: "loaded", Source: SourceCatalog},
		"older": {Version: "0.1.0", Health: "loaded"},
		"bad":   {Version: "1.0.0", Health: "loaded", Source: SourceCatalog},
		"solo":  {Version: "0.3.0", Health: "loaded", Manifest: mf},
	}
	got := map[string]MergedPlugin{}
	for _, p := range Merge(cat, installed, "2.8.2", "linux", "amd64") {
		got[p.ID] = p
	}
	if s := got["stub"]; s.UpdateAvailable || s.BlockedReason != "" || s.Source != SourceLocal || s.InstalledManifest == nil {
		t.Fatalf("installed over a stub: no update, no blocker, local: %+v", s)
	}
	if r := got["real"]; !r.UpdateAvailable || r.Source != SourceCatalog || r.LocalNewer {
		t.Fatalf("catalog install with a newer release: %+v", r)
	}
	if o := got["older"]; o.UpdateAvailable || !o.LocalNewer {
		t.Fatalf("local build newer than catalog: %+v", o)
	}
	if b := got["bad"]; b.BlockedReason == "" || b.UpdateAvailable {
		t.Fatalf("registry-blocked stays flagged: %+v", b)
	}
	if s := got["solo"]; s.Name != "Event webhooks" || s.Description != "Send events" || s.Source != SourceLocal {
		t.Fatalf("local-only plugin uses its manifest: %+v", s)
	}
}
