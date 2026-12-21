package hyrule

import (
	"context"
	"encoding/json"
	"net/url"
	"reflect"
	"testing"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
)

func TestCatalogActionsUseTheHTTPIndex(t *testing.T) {
	bridge := newCatalogBridge()
	bridge.add("local", "/media/Show.S01E02.mkv", []byte("video"))
	service := catalogTestService(t, bridge, "")
	page := waitCatalog(t, service)
	if len(page.Items) != 1 {
		t.Fatalf("page = %+v", page)
	}
	call := func(action string, args map[string]string, target any) int {
		t.Helper()
		body, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		response := service.Action(context.Background(), &pluginsdk.ActionRequest{Action: action, CallerPlugin: "AISubtitle", Body: body})
		if target != nil {
			var envelope struct{ Data json.RawMessage }
			if err := json.Unmarshal(response.Body, &envelope); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(envelope.Data, target); err != nil {
				t.Fatal(err)
			}
		}
		return response.StatusCode
	}
	var listed CatalogPage
	if status := call("catalog_list", map[string]string{"type": "tv", "page_size": "10"}, &listed); status != 200 || listed.Total != 1 || listed.Items[0].ID != page.Items[0].ID {
		t.Fatalf("RPC list %d: %+v", status, listed)
	}
	var fromRPC, fromHTTP CatalogTargets
	id := page.Items[0].ID
	if status := call("catalog_targets", map[string]string{"id": id}, &fromRPC); status != 200 {
		t.Fatal(status)
	}
	catalogHTTP(t, service, "GET", "/catalog/targets?id="+url.QueryEscape(id), &fromHTTP)
	if !reflect.DeepEqual(fromRPC, fromHTTP) {
		t.Fatalf("RPC/HTTP targets differ: %+v / %+v", fromRPC, fromHTTP)
	}
	if status := call("catalog_list", map[string]string{"page_size": "1000"}, nil); status != 400 {
		t.Fatal(status)
	}
	if status := call("catalog_targets", map[string]string{"id": "missing"}, nil); status != 404 {
		t.Fatal(status)
	}
}
