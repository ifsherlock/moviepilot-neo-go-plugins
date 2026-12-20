package main

import (
	"log"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/hyrule-subtitle-master/internal/assets"
	"github.com/ifsherlock/hyrule-subtitle-master/internal/hyrule"
	"github.com/ifsherlock/hyrule-subtitle-master/internal/pluginapp"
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
