package server

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/troycurtisjr/cascade-give/internal/eth"
)

// Transferer executes Ethereum value transfers.
type Transferer interface {
	Transfer(ctx context.Context, req eth.TransferRequest) (*eth.TransferResult, error)
}

// Server holds dependencies and routing for the HTTP API.
type Server struct {
	logger     *slog.Logger
	router     chi.Router
	transferer Transferer
}

// New constructs a Server with standard middleware and routes registered.
func New(logger *slog.Logger, transferer Transferer) *Server {
	if logger == nil {
		logger = slog.Default()
	}

	s := &Server{
		logger:     logger,
		router:     chi.NewRouter(),
		transferer: transferer,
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
}
