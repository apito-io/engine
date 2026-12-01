package main

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	_const "github.com/apito-io/engine/const"
	"github.com/apito-io/engine/models"
	"github.com/apito-io/engine/utility"
)

const (
	ossDefaultPort    = "5051"
	ossBrankaDir      = ".apito"
	ossBrankaFileName = "branka.key"
)

// applyOSSHostDefaults adjusts only the public engine binary. The private
// engine, Cloud, and Studio keep the values in their own env files.
func applyOSSHostDefaults(cfg *models.Config, lookupEnv func(string) (string, bool)) {
	if cfg == nil {
		return
	}
	if envPort, ok := lookupEnv("SERVE_PORT"); !ok || strings.TrimSpace(envPort) == "" {
		cfg.ServePort = ossDefaultPort
	}
	if envSys, ok := lookupEnv("SYSTEM_DB_ENGINE"); !ok || strings.TrimSpace(envSys) == "" {
		cfg.SystemDatabaseEngine = _const.SQLiteDriver
	}
	envRT, rtOK := lookupEnv("REALTIME_ENGINE")
	if !rtOK || strings.TrimSpace(envRT) == "" {
		if strings.TrimSpace(cfg.RealtimeNatsURL) == "" {
			cfg.RealtimeEngine = "memory"
		}
	} else if strings.EqualFold(strings.TrimSpace(cfg.RealtimeEngine), "nats") && strings.TrimSpace(cfg.RealtimeNatsURL) == "" {
		cfg.RealtimeEngine = "memory"
	}
	if strings.TrimSpace(cfg.RealtimeEngine) == "" {
		cfg.RealtimeEngine = "memory"
	}
}

// resolveBrankaKey returns created=true when it writes a new key file.
// loaded=true when it reuses .apito/branka.key. It never returns the key in an error.
func resolveBrankaKey(cfg *models.Config, keyFile string) (created bool, loaded bool, err error) {
	if cfg == nil {
		return false, false, errors.New("config is nil")
	}
	if cfg.BrankaKey != "" {
		if len(cfg.BrankaKey) != 32 {
			return false, false, errors.New("BRANKA_KEY must be exactly 32 bytes")
		}
		return false, false, nil
	}

	if raw, readErr := os.ReadFile(keyFile); readErr == nil {
		key := strings.TrimSpace(string(raw))
		if len(key) != 32 {
			return false, false, fmt.Errorf("%s must contain exactly 32 bytes", keyFile)
		}
		cfg.BrankaKey = key
		return false, true, nil
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return false, false, fmt.Errorf("read %s: %w", keyFile, readErr)
	}

	buf := make([]byte, 24)
	if _, err = rand.Read(buf); err != nil {
		return false, false, fmt.Errorf("generate branka key: %w", err)
	}
	key := base64.RawURLEncoding.EncodeToString(buf)
	if len(key) != 32 {
		return false, false, fmt.Errorf("internal error: generated branka key length %d != 32", len(key))
	}
	if err = os.MkdirAll(filepath.Dir(keyFile), 0o700); err != nil {
		return false, false, fmt.Errorf("create %s: %w", filepath.Dir(keyFile), err)
	}
	if err = os.WriteFile(keyFile, []byte(key), 0o600); err != nil {
		return false, false, fmt.Errorf("write %s: %w", keyFile, err)
	}
	cfg.BrankaKey = key
	return true, false, nil
}

func ensureOSSDirectories(cfg *models.Config) error {
	if cfg == nil {
		return nil
	}
	if dir := strings.TrimSpace(cfg.SQLiteDataDir); dir != "" {
		sysDir, err := utility.ExpandPath(filepath.Join(dir, "sqlite", "system"))
		if err != nil {
			return err
		}
		if err := os.MkdirAll(sysDir, 0o755); err != nil {
			return err
		}
	}
	if dir := strings.TrimSpace(cfg.DefaultDatabaseDir); dir != "" {
		projDir, err := utility.ExpandPath(dir)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(projDir, 0o755); err != nil {
			return err
		}
	}
	return nil
}
