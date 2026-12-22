package utility

import (
	"path/filepath"
	"testing"

	"github.com/apito-io/engine/models"
)

func TestPluginDataRoot(t *testing.T) {
	if got, err := PluginDataRoot(&models.Config{}); got != "" || err != nil {
		t.Fatalf("no data dir: %q %v", got, err)
	}
	dir := t.TempDir()
	got, err := PluginDataRoot(&models.Config{DefaultDatabaseDir: dir})
	if err != nil || got != filepath.Join(dir, "plugin-data") {
		t.Fatalf("%q %v", got, err)
	}
}
