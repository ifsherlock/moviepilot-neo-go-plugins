package assets

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadHyruleManifestUsesPluginDirectory(t *testing.T) {
	dir := t.TempDir()
	want := []byte("id: HyruleSubtitle")
	if err := os.WriteFile(filepath.Join(dir, "manifest.yaml"), want, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MP_PLUGIN_DIR", dir)

	got, err := ReadHyruleManifest()
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("manifest = %q, want %q", got, want)
	}
}
