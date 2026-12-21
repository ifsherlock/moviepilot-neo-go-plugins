// Command plugins discovers plugin manifests and checks release selections.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

func main() {
	dir := flag.String("plugin", "", "plugin directory name")
	tag := flag.String("tag", "", "release tag <directory>-v<version>")
	flag.Parse()
	if err := list(*dir, *tag); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func list(dir, tag string) error {
	paths, err := filepath.Glob("plugins/*/manifest.yaml")
	if err != nil {
		return err
	}
	validDir := regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]*$")
	seen := make(map[string]string)
	var rows []string
	for _, path := range paths {
		name := filepath.Base(filepath.Dir(path))
		if !validDir.MatchString(name) {
			return fmt.Errorf("invalid plugin directory %q", name)
		}
		if dir != "" && dir != name {
			continue
		}
		manifest, err := pluginsdk.LoadManifestFile(path)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		key := strings.ToLower(manifest.ID)
		if first, ok := seen[key]; ok {
			return fmt.Errorf("duplicate plugin ID %s in %s and %s", manifest.ID, first, name)
		}
		seen[key] = name
		version := strings.TrimLeft(manifest.Version, "vV")
		// Legacy v* tags belong exclusively to the original subtitle plugin.
		legacy := manifest.ID == "HyruleSubtitle" && tag == "v"+version
		if tag != "" && !legacy && tag != name+"-v"+version {
			continue
		}
		rows = append(rows, fmt.Sprintf("%s\t%s\t%s\t%s", name, manifest.ID, manifest.Version, manifest.Binary))
	}
	if len(rows) == 0 {
		return fmt.Errorf("no matching plugins/*/manifest.yaml (plugin=%q, tag=%q)", dir, tag)
	}
	fmt.Println(strings.Join(rows, "\n"))
	return nil
}
