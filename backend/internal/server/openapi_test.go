package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/troycurtisjr/cascade-give/internal/server"
)

func TestCampaignEndTimeRFC3339Only(t *testing.T) {
	svc := newMockService()
	h := newHandler(t, svc)
	orgID, token := createOrgViaAPI(t, h, "Org RFC3339", "Strict timestamp check")

	t.Run("accepts RFC3339Nano timestamp", func(t *testing.T) {
		endTime := time.Now().Add(48 * time.Hour).UTC().Format(time.RFC3339Nano)
		body := map[string]any{
			"name":        "RFC3339Nano Campaign",
			"description": "Valid RFC3339Nano end_time",
			"end_time":    endTime,
			"beneficiary": "0x1111111111111111111111111111111111111111",
			"token":       "0x2222222222222222222222222222222222222222",
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/"+orgID+"/campaigns", jsonBody(body), token))
		assertStatus(t, rec, http.StatusCreated)
	})

	t.Run("rejects Unix seconds integer with 400", func(t *testing.T) {
		body := map[string]any{
			"name":        "Unix Int Campaign",
			"description": "Unix int should fail",
			"end_time":    time.Now().Add(24 * time.Hour).Unix(),
			"beneficiary": "0x1111111111111111111111111111111111111111",
			"token":       "0x2222222222222222222222222222222222222222",
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/"+orgID+"/campaigns", jsonBody(body), token))
		assertStatus(t, rec, http.StatusBadRequest)
		assertErrorBody(t, rec, "end_time")
	})

	t.Run("rejects Unix seconds numeric string with 400", func(t *testing.T) {
		body := map[string]any{
			"name":        "Unix String Campaign",
			"description": "Unix string should fail",
			"end_time":    "1800000000",
			"beneficiary": "0x1111111111111111111111111111111111111111",
			"token":       "0x2222222222222222222222222222222222222222",
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/"+orgID+"/campaigns", jsonBody(body), token))
		assertStatus(t, rec, http.StatusBadRequest)
		assertErrorBody(t, rec, "end_time")
	})

	t.Run("rejects Unix epoch RFC3339 timestamp with 400", func(t *testing.T) {
		body := map[string]any{
			"name":        "Epoch Campaign",
			"description": "Epoch timestamp should fail",
			"end_time":    "1970-01-01T00:00:00Z",
			"beneficiary": "0x1111111111111111111111111111111111111111",
			"token":       "0x2222222222222222222222222222222222222222",
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/"+orgID+"/campaigns", jsonBody(body), token))
		assertStatus(t, rec, http.StatusBadRequest)
		assertErrorBody(t, rec, "end_time")
	})
}

func TestOpenAPISpecAndUIEndpoints(t *testing.T) {
	// Documentation endpoints must work even without a backing domain.Service.
	h := server.NewHandler(nil)

	t.Run("GET /ui serves embedded dark-mode Scalar UI HTML", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodGet, "/ui", nil))
		assertStatus(t, rec, http.StatusOK)

		ct := rec.Header().Get("Content-Type")
		if !strings.Contains(ct, "text/html") {
			t.Fatalf("expected text/html content-type, got %q", ct)
		}
		html := rec.Body.String()
		for _, want := range []string{
			"Cascade Give API",
			"/openapi.json",
			"Scalar.createApiReference",
			"darkMode: true",
			"/ui/_assets/browser/standalone.min.js",
			"/ui/_assets/style.min.css",
		} {
			if !strings.Contains(html, want) {
				t.Fatalf("expected /ui HTML to contain %q", want)
			}
		}
	})

	t.Run("GET /ui/_assets/* serves offline embedded Scalar JS and CSS assets", func(t *testing.T) {
		for _, assetPath := range []string{
			"/ui/_assets/style.min.css",
			"/ui/_assets/browser/standalone.min.js",
			"/ui/_assets/favicon.png",
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req(http.MethodGet, assetPath, nil))
			assertStatus(t, rec, http.StatusOK)
			if rec.Body.Len() == 0 {
				t.Fatalf("expected non-empty embedded asset for %q", assetPath)
			}
		}
	})

	t.Run("GET /ui/ redirects to /ui", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodGet, "/ui/", nil))
		assertStatus(t, rec, http.StatusMovedPermanently)
		if loc := rec.Header().Get("Location"); loc != "/ui" {
			t.Fatalf("expected redirect Location /ui, got %q", loc)
		}
	})

	expectedPaths := []string{
		"/healthz",
		"/organizations",
		"/organizations/{orgID}",
		"/organizations/{orgID}/campaigns",
		"/organizations/{orgID}/campaigns/{campaignID}/nfts/{tokenID}/burn",
		"/campaigns",
		"/campaigns/{campaignID}",
		"/campaigns/{campaignID}/matching-donors",
		"/campaigns/{campaignID}/donors",
		"/campaigns/{campaignID}/nfts",
		"/campaigns/{campaignID}/matching-tx",
		"/campaigns/{campaignID}/donate-tx",
	}

	validateSpec := func(t *testing.T, raw []byte) {
		t.Helper()
		doc, err := openapi3.NewLoader().LoadFromData(raw)
		if err != nil {
			t.Fatalf("load OpenAPI spec: %v", err)
		}
		if err := doc.Validate(context.Background()); err != nil {
			t.Fatalf("validate OpenAPI 3.0 spec: %v", err)
		}
		if doc.Info == nil || doc.Info.Title != "Cascade Give API" {
			t.Fatalf("unexpected spec info: %+v", doc.Info)
		}
		if _, ok := doc.Components.SecuritySchemes["BearerAuth"]; !ok {
			t.Fatal("expected BearerAuth security scheme in OpenAPI components")
		}
		for _, p := range expectedPaths {
			if doc.Paths.Find(p) == nil {
				t.Fatalf("missing expected path %q in OpenAPI spec", p)
			}
		}
		createCampaignSchema := doc.Components.Schemas["CreateCampaignRequest"]
		if createCampaignSchema == nil || createCampaignSchema.Value == nil {
			t.Fatal("missing CreateCampaignRequest schema")
		}
		endTimeProp := createCampaignSchema.Value.Properties["end_time"]
		if endTimeProp == nil || endTimeProp.Value == nil || endTimeProp.Value.Format != "date-time" {
			t.Fatalf("expected CreateCampaignRequest.end_time format date-time, got %+v", endTimeProp)
		}
	}

	t.Run("GET /openapi.json serves valid OpenAPI 3.0 JSON", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodGet, "/openapi.json", nil))
		assertStatus(t, rec, http.StatusOK)

		ct := rec.Header().Get("Content-Type")
		if !strings.Contains(ct, "application/json") {
			t.Fatalf("expected application/json content-type, got %q", ct)
		}
		validateSpec(t, rec.Body.Bytes())
	})

	t.Run("GET /openapi.yaml serves valid OpenAPI 3.0 YAML", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodGet, "/openapi.yaml", nil))
		assertStatus(t, rec, http.StatusOK)

		ct := rec.Header().Get("Content-Type")
		if !strings.Contains(ct, "application/yaml") {
			t.Fatalf("expected application/yaml content-type, got %q", ct)
		}
		validateSpec(t, rec.Body.Bytes())
	})
}
