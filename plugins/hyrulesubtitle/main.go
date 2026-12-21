package main

import (
	"log"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/assets"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/hyrule"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/pluginapp"
)

func main() {
	manifest, err := assets.ReadHyruleManifest()
	if err != nil {
		log.Fatal(err)
	}
	p, err := pluginapp.New(manifest, hyrule.New)
	if err != nil {
		log.Fatal(err)
	}
	if err = pluginsdk.Serve(p); err != nil {
		log.Fatal(err)
	}
}
