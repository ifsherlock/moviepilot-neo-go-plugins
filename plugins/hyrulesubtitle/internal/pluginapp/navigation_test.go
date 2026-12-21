package pluginapp

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

func TestSidebarNavWirePreservesExplicitEmpty(t *testing.T) {
	for _, tc := range []struct {
		name string
		nav  []pluginsdk.SidebarNavItem
		want string
	}{
		{"unchanged", nil, "null"},
		{"hidden", []pluginsdk.SidebarNavItem{}, "[]"},
		{"visible", []pluginsdk.SidebarNavItem{{NavKey: "hyrule", Title: "Hyrule"}}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, response := range []any{pluginsdk.InitResponse{SidebarNav: tc.nav}, pluginsdk.HealthResponse{SidebarNav: tc.nav}} {
				data, err := json.Marshal(response)
				if err != nil {
					t.Fatal(err)
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(data, &fields); err != nil {
					t.Fatal(err)
				}
				raw, ok := fields["sidebar_nav"]
				if !ok || tc.want != "" && string(raw) != tc.want {
					t.Fatalf("sidebar_nav wire=%s want=%s", raw, tc.want)
				}
				var decoded []pluginsdk.SidebarNavItem
				if err := json.Unmarshal(raw, &decoded); err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(tc.nav, decoded) {
					t.Fatal("navigation changed across JSON serialization")
				}
			}
		})
	}
}
