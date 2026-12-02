package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/apito-io/engine/models"
)

func TestApplyOSSHostDefaults(t *testing.T) {
	cfg := models.Config{
		ServePort:            "5050",
		SystemDatabaseEngine: "coredb",
		DefaultDatabaseDir:   "~/.apito/db",
		RealtimeEngine:       "nats",
	}
	applyOSSHostDefaults(&cfg, func(string) (string, bool) { return "", false })
	if cfg.ServePort != "5051" || cfg.SystemDatabaseEngine != "sqlite" || cfg.DefaultDatabaseDir != "./db" || cfg.RealtimeEngine != "memory" {
		t.Fatalf("defaults = port %s db %s dir %s rt %s", cfg.ServePort, cfg.SystemDatabaseEngine, cfg.DefaultDatabaseDir, cfg.RealtimeEngine)
	}

	cfg = models.Config{ServePort: "5055", SystemDatabaseEngine: "sqlite", DefaultDatabaseDir: "/data", RealtimeEngine: "memory"}
	env := map[string]string{"SERVE_PORT": "5055", "SYSTEM_DB_ENGINE": "sqlite", "DEFAULT_DATABASE_DIR": "/data", "REALTIME_ENGINE": "memory"}
	applyOSSHostDefaults(&cfg, func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	})
	if cfg.ServePort != "5055" || cfg.DefaultDatabaseDir != "/data" || cfg.RealtimeEngine != "memory" {
		t.Fatalf("explicit env overwritten: port=%s dir=%s", cfg.ServePort, cfg.DefaultDatabaseDir)
	}
}

func TestCombinedOSSLookup_RespectsDotEnv(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	if err := os.WriteFile(envPath, []byte("SERVE_PORT=5055\nDEFAULT_DATABASE_DIR=\"/data\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := models.Config{
		ServePort:            "5055",
		SystemDatabaseEngine: "coredb",
		DefaultDatabaseDir:   "/data",
		RealtimeEngine:       "nats",
	}
	applyOSSHostDefaults(&cfg, combinedOSSLookup(envPath, func(string) (string, bool) { return "", false }))
	if cfg.ServePort != "5055" || cfg.DefaultDatabaseDir != "/data" {
		t.Fatalf("dotenv overridden: port=%s dir=%s", cfg.ServePort, cfg.DefaultDatabaseDir)
	}
	if cfg.SystemDatabaseEngine != "sqlite" || cfg.RealtimeEngine != "memory" {
		t.Fatalf("unset keys not defaulted: db=%s rt=%s", cfg.SystemDatabaseEngine, cfg.RealtimeEngine)
	}
}

func TestResolveBrankaKey(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, ".apito", "branka.key")
	var cfg models.Config
	created, loaded, err := resolveBrankaKey(&cfg, keyPath)
	if err != nil || !created || loaded || len(cfg.BrankaKey) != 32 {
		t.Fatalf("create: created=%v loaded=%v len=%d err=%v", created, loaded, len(cfg.BrankaKey), err)
	}
	info, err := os.Stat(keyPath)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode: %v %v", info, err)
	}

	var again models.Config
	created, loaded, err = resolveBrankaKey(&again, keyPath)
	if err != nil || created || !loaded || again.BrankaKey != cfg.BrankaKey {
		t.Fatalf("reuse: created=%v loaded=%v err=%v", created, loaded, err)
	}

	bad := models.Config{BrankaKey: "short"}
	_, _, err = resolveBrankaKey(&bad, filepath.Join(dir, "missing.key"))
	if err == nil || err.Error() != "BRANKA_KEY must be exactly 32 bytes" || strings.Contains(err.Error(), "short") {
		t.Fatalf("bad key error: %v", err)
	}
}
