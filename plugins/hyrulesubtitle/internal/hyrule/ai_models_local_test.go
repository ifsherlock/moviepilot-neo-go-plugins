package hyrule

import (
	"testing"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/aisubtitle"
)

func TestLocalModelsProxy(t *testing.T) {
	h, raw := combinedFixture(t, "https://example.invalid")
	s := combinedOpen(t, h, raw, aisubtitle.Options{})
	var data struct {
		Models []struct {
			ID, State string
			Bytes     *int64
		}
	}
	combinedHTTP(t, s, "GET", "/ai/models/local", nil, 200, &data)
	if len(data.Models) == 0 || data.Models[0].ID != "tiny" || data.Models[0].State != "missing" || data.Models[0].Bytes == nil || *data.Models[0].Bytes != 0 {
		t.Fatalf("unexpected inventory: %+v", data)
	}
	combinedHTTP(t, s, "GET", "/ai/models/local?profile_id=unknown", nil, 400, nil)
}
