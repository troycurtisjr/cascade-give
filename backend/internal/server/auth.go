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
//
// Missing/malformed/unknown tokens yield 401 (domain.ErrUnauthorized); a valid token
// belonging to a different organization than {orgID} yields 403 (domain.ErrForbidden).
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

		pathOrgID := strings.TrimSpace(chi.URLParam(r, "orgID"))
		if pathOrgID == "" || !strings.EqualFold(org.ID, pathOrgID) {
			writeError(w, domain.ErrForbidden)
			return
		}

		ctx := context.WithValue(r.Context(), orgContextKey{}, org)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// orgFromContext returns the authenticated Organization stored by requireOrgAuth.
func orgFromContext(ctx context.Context) (*domain.Organization, bool) {
	org, ok := ctx.Value(orgContextKey{}).(*domain.Organization)
	return org, ok && org != nil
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
