package hyrule

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/4Nest/moviepilot-neo-go/pkg/pluginsdk"
	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/jobqueue"
)

type providerCall struct {
	operation string
	ctx       context.Context
	query     url.Values
	id        string
}

type testCatalogProvider struct {
	calls   []providerCall
	err     error
	missing bool
}

func (p *testCatalogProvider) record(call providerCall) error {
	p.calls = append(p.calls, call)
	if err := call.ctx.Err(); err != nil {
		return err
	}
	return p.err
}

func (p *testCatalogProvider) List(ctx context.Context, query url.Values) (CatalogPage, error) {
	err := p.record(providerCall{operation: "list", ctx: ctx, query: query})
	return CatalogPage{Items: []CatalogItem{{ID: "provider-item", Title: "Injected source"}}, Total: 1, Page: 2, PageSize: 10}, err
}

func (p *testCatalogProvider) Targets(ctx context.Context, id string) (CatalogTargets, bool, error) {
	err := p.record(providerCall{operation: "targets", ctx: ctx, id: id})
	return CatalogTargets{Media: CatalogItem{ID: id}, Seasons: []int{1}, Targets: []CatalogTarget{{Name: "Provider.mkv"}}}, !p.missing, err
}

func (p *testCatalogProvider) Refresh(ctx context.Context) (CatalogStatus, error) {
	err := p.record(providerCall{operation: "refresh", ctx: ctx})
	return CatalogStatus{State: "queued", Refreshing: true, MediaCount: 1}, err
}

type providerTestBridge struct {
	*testBridge
	indexReads atomic.Int32
}

func (b *providerTestBridge) ListDirectories(context.Context) ([]pluginsdk.DirectoryMapping, error) {
	b.indexReads.Add(1)
	return nil, errors.New("injected provider must not read local roots")
}

func (b *providerTestBridge) ListStorageFiles(context.Context, string, string) ([]pluginsdk.StorageEntry, error) {
	b.indexReads.Add(1)
	return nil, errors.New("injected provider must not scan local media")
}

func openProviderService(t *testing.T, provider CatalogProvider) (*Service, *providerTestBridge) {
	t.Helper()
	b := &providerTestBridge{testBridge: &testBridge{files: map[string][]byte{}, kv: map[string]json.RawMessage{}}}
	s, err := NewServiceWithOptions(b, pluginsdk.InitRequest{DataDir: t.TempDir(), TempDir: t.TempDir()}, Options{Catalog: provider})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return s, b
}

func callCatalogProvider(t *testing.T, s *Service, ctx context.Context, transport, operation string, args map[string]string) (int, []byte) {
	t.Helper()
	if transport == "action" {
		body, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		res := s.Action(ctx, &pluginsdk.ActionRequest{Action: "catalog_" + operation, Body: body})
		return res.StatusCode, res.Body
	}
	method, path := http.MethodGet, "/catalog"
	if operation == "targets" {
		path += "/targets"
	}
	if operation == "refresh" {
		method, path = http.MethodPost, path+"/refresh"
	}
	query := make(url.Values)
	for key, value := range args {
		query.Set(key, value)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(method, path+"?"+query.Encode(), nil).WithContext(ctx))
	return w.Code, w.Body.Bytes()
}

func assertNoLocalCatalog(t *testing.T, s *Service, b *providerTestBridge) {
	t.Helper()
	if s.catalog != nil || b.indexReads.Load() != 0 {
		t.Fatal("injected source enabled a second local index")
	}
	if _, err := os.Stat(filepath.Join(s.dir, "catalog.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("local snapshot was created: %v", err)
	}
}

func TestCatalogProviderInjectionSharesHTTPAndActions(t *testing.T) {
	p := &testCatalogProvider{}
	s, b := openProviderService(t, p)
	type traceKey struct{}
	ctx := context.WithValue(context.Background(), traceKey{}, "request")
	for _, tc := range []struct {
		operation string
		args      map[string]string
	}{
		{"list", map[string]string{"query": "媒体 + test", "type": "tv", "page": "002", "page_size": "010"}},
		{"targets", map[string]string{"id": "provider-item"}},
		{"refresh", map[string]string{}},
	} {
		var prior any
		for _, transport := range []string{"http", "action"} {
			code, body := callCatalogProvider(t, s, ctx, transport, tc.operation, tc.args)
			var envelope struct {
				Success bool
				Data    any
			}
			if code != 200 {
				t.Fatalf("%s %s: %d %s", transport, tc.operation, code, body)
			}
			if err := json.Unmarshal(body, &envelope); err != nil {
				t.Fatal(err)
			}
			if !envelope.Success || envelope.Data == nil {
				t.Fatal("missing success/data envelope")
			}
			if prior != nil && !reflect.DeepEqual(prior, envelope.Data) {
				t.Fatal("HTTP and action returned different sources")
			}
			prior = envelope.Data
			call := p.calls[len(p.calls)-1]
			if call.operation != tc.operation || call.ctx.Value(traceKey{}) != "request" {
				t.Fatal("provider lost operation or request context")
			}
			if tc.operation == "list" {
				for key, value := range tc.args {
					if call.query.Get(key) != value {
						t.Fatalf("query %s was changed", key)
					}
				}
			}
			if tc.operation == "targets" && call.id != tc.args["id"] {
				t.Fatal("target ID was changed")
			}
		}
	}
	if len(p.calls) != 6 {
		t.Fatalf("provider calls=%d", len(p.calls))
	}
	assertNoLocalCatalog(t, s, b)
}

func TestCatalogProviderErrorsAndCancellationDoNotFallback(t *testing.T) {
	p := &testCatalogProvider{}
	s, b := openProviderService(t, p)
	for _, transport := range []string{"http", "action"} {
		for _, operation := range []string{"list", "targets", "refresh"} {
			p.err = errors.New("upstream HTTP 404")
			code, body := callCatalogProvider(t, s, context.Background(), transport, operation, map[string]string{"id": "missing"})
			if code != 502 || !strings.Contains(string(body), p.err.Error()) {
				t.Fatalf("provider error hidden: %d %s", code, body)
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			code, _ = callCatalogProvider(t, s, ctx, transport, operation, map[string]string{"id": "missing"})
			if code != 408 || !errors.Is(p.calls[len(p.calls)-1].ctx.Err(), context.Canceled) {
				t.Fatal("request cancellation was not propagated")
			}
		}
		p.err, p.missing = nil, true
		if code, _ := callCatalogProvider(t, s, context.Background(), transport, "targets", map[string]string{"id": "missing"}); code != 404 {
			t.Fatal("missing target lost HTTP 404")
		}
	}
	assertNoLocalCatalog(t, s, b)
}

func TestCatalogProviderRejectsOldLocalRefreshJob(t *testing.T) {
	s, b := openProviderService(t, &testCatalogProvider{})
	job, err := s.queue.Submit("catalog", "old-local-refresh", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for {
		current, _ := s.queue.Get(job.ID)
		if current.State == jobqueue.Failed {
			if !strings.Contains(current.Error, "旧本地刷新任务已停用") {
				t.Fatal(current.Error)
			}
			break
		}
		select {
		case <-deadline.C:
			t.Fatal("old local task did not terminate")
		case <-tick.C:
		}
	}
	assertNoLocalCatalog(t, s, b)
}

func TestLocalCatalogProviderCancelledRequestDoesNotRefresh(t *testing.T) {
	s := catalogTestService(t, newCatalogBridge(), "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, transport := range []string{"http", "action"} {
		for _, operation := range []string{"list", "targets", "refresh"} {
			if code, _ := callCatalogProvider(t, s, ctx, transport, operation, map[string]string{"id": "missing"}); code != 408 {
				t.Fatalf("%s %s ignored cancellation", transport, operation)
			}
		}
	}
	if len(s.queue.List()) != 0 {
		t.Fatal("cancelled request started a local scan")
	}
}
