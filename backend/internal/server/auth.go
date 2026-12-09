package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/go-chi/chi/v5"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

const bearerSecurityScheme = "BearerAuth"

type orgContextKey struct{}

// loadBearerProtectedRoutes inspects the embedded OpenAPI specification and returns
// the set of "METHOD /route/pattern" keys that require BearerAuth.
func loadBearerProtectedRoutes() map[string]struct{} {
	spec, err := GetSpec()
	if err != nil {
		panic(fmt.Sprintf("load embedded OpenAPI spec: %v", err))
	}

	protected := make(map[string]struct{})
	if spec.Paths == nil {
		return protected
	}

	for routePattern, pathItem := range spec.Paths.Map() {
		if pathItem == nil {
			continue
		}
		for method, op := range pathItem.Operations() {
			if operationRequiresScheme(spec, op, bearerSecurityScheme) {
				key := strings.ToUpper(method) + " " + routePattern
				protected[key] = struct{}{}
			}
		}
	}
	return protected
}

func operationRequiresScheme(spec *openapi3.T, op *openapi3.Operation, scheme string) bool {
	if op == nil {
		return false
	}
	reqs := op.Security
	if reqs == nil && spec != nil && len(spec.Security) > 0 {
		reqs = &spec.Security
	}
	if reqs == nil {
		return false
	}
	for _, req := range *reqs {
		if _, ok := req[scheme]; ok {
			return true
		}
	}
	return false
}

// openAPIAuthMiddleware enforces Organization bearer-token authentication and {orgID}
// ownership for every OpenAPI operation marked with BearerAuth security.
//
// Missing/malformed/unknown tokens yield 401 (domain.ErrUnauthorized); a valid token
// belonging to a different organization than {orgID} yields 403 (domain.ErrForbidden).
func (s *Server) openAPIAuthMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var routePattern string
		if rctx := chi.RouteContext(r.Context()); rctx != nil {
			routePattern = rctx.RoutePattern()
		}
		if _, protected := s.bearerRoutes[r.Method+" "+routePattern]; !protected {
			next.ServeHTTP(w, r)
			return
		}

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

// orgFromContext returns the authenticated Organization stored by openAPIAuthMiddleware.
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
