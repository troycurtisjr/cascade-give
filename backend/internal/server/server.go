package server

import (
	"net/http"
	"reflect"

	"github.com/go-chi/chi/v5"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// Server wires HTTP routes, strict JSON validation, and bearer-token authentication
// over a domain.Service implementation.
type Server struct {
	svc    domain.Service
	router chi.Router
}

// NewHandler constructs an http.Handler serving the Cascade Give HTTP API.
// A nil (or typed-nil) svc yields 503 responses on every service-backed route.
func NewHandler(svc domain.Service) http.Handler {
	if isNilService(svc) {
		svc = nil
	}
	s := &Server{
		svc:    svc,
		router: chi.NewRouter(),
	}
	s.routes()
	return s.router
}

func (s *Server) routes() {
	s.router.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, errorResponse{Error: "route not found"})
	})
	s.router.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
	})

	s.router.Get("/healthz", s.handleHealthz)

	s.router.Route("/organizations", func(r chi.Router) {
		r.Post("/", s.handleCreateOrganization)
		r.Get("/", s.handleListOrganizations)

		r.Route("/{orgID}", func(r chi.Router) {
			r.Get("/", s.handleGetOrganization)
			r.Get("/campaigns", s.handleListOrganizationCampaigns)

			// Organization write routes require a bearer token owned by {orgID}.
			r.Group(func(r chi.Router) {
				r.Use(s.requireOrgAuth)
				r.Post("/campaigns", s.handleCreateCampaign)
				r.Post("/campaigns/{campaignID}/nfts/{tokenID}/burn", s.handleBurnImpactNFT)
			})
		})
	})

	s.router.Route("/campaigns", func(r chi.Router) {
		r.Get("/", s.handleListCampaigns)
		r.Route("/{campaignID}", func(r chi.Router) {
			r.Get("/", s.handleGetCampaign)
			r.Get("/matching-donors", s.handleListCampaignMatchingDonors)
			r.Get("/donors", s.handleGetCampaignDonors)
			r.Get("/nfts", s.handleListCampaignImpactNFTs)
			r.Post("/matching-tx", s.handleBuildMatchingTx)
			r.Post("/donate-tx", s.handleBuildDonateTx)
		})
	})
}

type healthResponse struct {
	Status string `json:"status"`
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, healthResponse{Status: "ok"})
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
