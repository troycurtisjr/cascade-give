package server

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

type orgContextKey struct{}

// requireOrgAuth authenticates an Organization via Authorization: Bearer <token>
// and verifies that the authenticated organization owns the {orgID} path parameter.
func (s *Server) requireOrgAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.requireService(w) {
			return
		}

		token, ok := extractBearerToken(r.Header.Get("Authorization"))
		if !ok {
			writeError(w, domain.ErrUnauthorized)
			return
		}

		org, err := s.svc.AuthenticateOrganization(r.Context(), token)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				writeError(w, domain.ErrUnauthorized)
				return
			}
			writeError(w, err)
			return
		}
		if org == nil {
			writeError(w, domain.ErrUnauthorized)
			return
		}

		pathOrgID := chi.URLParam(r, "orgID")
		if pathOrgID == "" || org.ID != pathOrgID {
			writeError(w, domain.ErrForbidden)
			return
		}

		ctx := context.WithValue(r.Context(), orgContextKey{}, org)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func extractBearerToken(header string) (string, bool) {
	header = strings.TrimSpace(header)
	if header == "" {
		return "", false
	}
	scheme, token, ok := strings.Cut(header, " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return "", false
	}
	token = strings.TrimSpace(token)
	if token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", false
	}
	return token, true
}
