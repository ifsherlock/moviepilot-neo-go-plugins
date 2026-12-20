// Package assets loads the manifest installed beside the plugin binary.
package assets

import (
	"os"
	"path/filepath"
)

func ReadHyruleManifest() ([]byte, error) {
	return os.ReadFile(filepath.Join(os.Getenv("MP_PLUGIN_DIR"), "manifest.yaml"))
}
