package hyrule

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/ifsherlock/moviepilot-neo-go-plugins/plugins/hyrulesubtitle/internal/httpapi"
)

func (s *Service) catalogRoutes() {
	if s.catalogProvider == nil {
		s.catalog = newMediaCatalog(s.queue, s.dir)
		s.catalogProvider = &localCatalogProvider{index: s.catalog}
	}
	s.mux.HandleFunc("GET /catalog", s.listCatalogHTTP)
	s.mux.HandleFunc("GET /catalog/targets", s.catalogTargetsHTTP)
	s.mux.HandleFunc("POST /catalog/refresh", s.refreshCatalogHTTP)
}

func (s *Service) listCatalogHTTP(w http.ResponseWriter, r *http.Request) {
	page, err := s.catalogProvider.List(r.Context(), r.URL.Query())
	if err != nil {
		httpapi.Error(w, catalogErrorStatus(err), err)
		return
	}
	httpapi.OK(w, page)
}

func (s *Service) catalogTargetsHTTP(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		httpapi.Error(w, 400, fmt.Errorf("缺少媒体 id"))
		return
	}
	targets, found, err := s.catalogProvider.Targets(r.Context(), id)
	if err != nil {
		httpapi.Error(w, catalogErrorStatus(err), err)
		return
	}
	if !found {
		httpapi.Error(w, 404, fmt.Errorf("媒体不存在或已移出媒体库"))
		return
	}
	httpapi.OK(w, targets)
}

func (s *Service) refreshCatalogHTTP(w http.ResponseWriter, r *http.Request) {
	status, err := s.catalogProvider.Refresh(r.Context())
	if err != nil {
		httpapi.Error(w, catalogErrorStatus(err), err)
		return
	}
	httpapi.OK(w, status)
}

func catalogErrorStatus(err error) int {
	var invalid catalogQueryError
	switch {
	case errors.As(err, &invalid):
		return http.StatusBadRequest
	case errors.Is(err, context.Canceled):
		return http.StatusRequestTimeout
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout
	default:
		return http.StatusBadGateway
	}
}
