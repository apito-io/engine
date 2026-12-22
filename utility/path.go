package utility

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/apito-io/engine/models"
)

// expandPath expands ~ to home directory and converts to absolute path.
// If the path starts with ./ or ../, it resolves relative to the current working directory.
func ExpandPath(path string) (string, error) {
	if strings.HasPrefix(path, "~/") {
		homeDir, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		path = filepath.Join(homeDir, path[2:])
	} else if strings.HasPrefix(path, "./") || strings.HasPrefix(path, "../") {
		// Leave as-is; filepath.Abs will resolve relative to current working directory
		// No transformation needed
	}
	return filepath.Abs(path)
}

// PluginDataRoot is <DefaultDatabaseDir>/plugin-data, the parent of every plugin's data
// folder (each plugin gets <root>/<plugin id>). "" means no data directory is configured.
func PluginDataRoot(cfg *models.Config) (string, error) {
	if cfg == nil || strings.TrimSpace(cfg.DefaultDatabaseDir) == "" {
		return "", nil
	}
	base, err := ExpandPath(strings.TrimSpace(cfg.DefaultDatabaseDir))
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "plugin-data"), nil
}
