//go:generate go tool oapi-codegen -config oapi-codegen.yaml openapi.yaml

package server

import (
	"net/http"
	"reflect"

	"github.com/go-chi/chi/v5"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

var _ ServerInterface = (*Server)(nil)

// Server wires OpenAPI-generated chi routes, strict JSON validation, bearer-token
// authentication, and the embedded OpenAPI UI over a domain.Service implementation.
type Server struct {
	svc          domain.Service
	router       chi.Router
	bearerRoutes map[string]struct{}
}

// NewHandler constructs an http.Handler serving the Cascade Give HTTP API and /ui docs.
// A nil (or typed-nil) svc yields 503 responses on every service-backed route.
func NewHandler(svc domain.Service) http.Handler {
	if isNilService(svc) {
		svc = nil
	}
	s := &Server{
		svc:          svc,
		router:       chi.NewRouter(),
		bearerRoutes: loadBearerProtectedRoutes(),
	}
	s.routes()
	return s.router
}

func (s *Server) routes() {
	s.router.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, ErrorResponse{Error: "route not found"})
	})
	s.router.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusMethodNotAllowed, ErrorResponse{Error: "method not allowed"})
	})

	s.mountOpenAPIUI()

	HandlerWithOptions(s, ChiServerOptions{
		BaseRouter:  s.router,
		Middlewares: []MiddlewareFunc{s.openAPIAuthMiddleware},
		ErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			writeJSON(w, http.StatusBadRequest, ErrorResponse{Error: err.Error()})
		},
	})
}

// GetHealthz handles GET /healthz.
func (s *Server) GetHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, HealthResponse{Status: "ok"})
}

func (s *Server) requireService(w http.ResponseWriter) bool {
	if s.svc == nil {
		writeError(w, errNilService)
		return false
	}
	return true
}

func isNilService(svc domain.Service) bool {
	if svc == nil {
		return true
	}
	rv := reflect.ValueOf(svc)
	switch rv.Kind() {
	case reflect.Ptr, reflect.Interface, reflect.Map, reflect.Slice, reflect.Chan, reflect.Func:
		return rv.IsNil()
	default:
		return false
	}
}
