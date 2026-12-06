package server

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/ethereum/go-ethereum/common"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/troycurtisjr/cascade-give/internal/eth"
)

// Transferer executes Ethereum value transfers.
type Transferer interface {
	Transfer(ctx context.Context, req eth.TransferRequest) (*eth.TransferResult, error)
}

// CampaignManager deploys and interacts with MatchingDonationCampaign smart contracts.
type CampaignManager interface {
	DeployCampaign(ctx context.Context, req eth.DeployCampaignRequest) (*eth.DeployCampaignResult, error)
	DonateToCampaign(ctx context.Context, req eth.DonateCampaignRequest) (*eth.DonateCampaignResult, error)
	EndCampaign(ctx context.Context, req eth.EndCampaignRequest) (*eth.EndCampaignResult, error)
	GetCampaign(ctx context.Context, campaign common.Address) (*eth.CampaignStatus, error)
}

// Option customizes a Server instance.
type Option func(*Server)

// WithCampaignManager sets the CampaignManager implementation for campaign endpoints.
func WithCampaignManager(campaigns CampaignManager) Option {
	return func(s *Server) {
		s.campaigns = campaigns
	}
}

// Server holds dependencies and routing for the HTTP API.
type Server struct {
	logger     *slog.Logger
	router     chi.Router
	transferer Transferer
	campaigns  CampaignManager
}

// New constructs a Server with standard middleware and routes registered.
func New(logger *slog.Logger, transferer Transferer, opts ...Option) *Server {
	if logger == nil {
		logger = slog.Default()
	}

	s := &Server{
		logger:     logger,
		router:     chi.NewRouter(),
		transferer: transferer,
	}
	if cm, ok := transferer.(CampaignManager); ok {
		s.campaigns = cm
	}
	for _, opt := range opts {
		opt(s)
	}
	s.routes()
	return s
}

// Handler returns the root http.Handler for net/http.Server.
func (s *Server) Handler() http.Handler {
	return s.router
}

func (s *Server) routes() {
	s.router.Use(middleware.RequestID)
	s.router.Use(middleware.RealIP)
	s.router.Use(middleware.Recoverer)

	s.router.Get("/healthz", s.handleHealthz)
	s.router.Post("/transfers", s.handleCreateTransfer)

	s.router.Route("/campaigns", func(r chi.Router) {
		r.Post("/", s.handleCreateCampaign)
		r.Get("/{address}", s.handleGetCampaign)
		r.Post("/{address}/donate", s.handleDonateCampaign)
		r.Post("/{address}/end", s.handleEndCampaign)
	})
}
