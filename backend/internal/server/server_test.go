package server_test

import (
	"context"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/google/uuid"
	"github.com/troycurtisjr/cascade-give/internal/domain"
	"github.com/troycurtisjr/cascade-give/internal/server"
)

// mockService records inputs and returns canned results/errors for black-box route tests.
type mockService struct {
	orgs           map[string]*domain.Organization
	campaigns      map[string]*domain.Campaign
	orgCampaigns   map[string][]*domain.Campaign
	matchingDonors map[string][]*domain.MatchingDonor
	donorsResult   *domain.CampaignDonorsResult
	impactNFTs     map[string][]*domain.ImpactNFT
	matchingTxs    []domain.UnsignedTx
	donateTxs      []domain.UnsignedTx

	createOrgErr        error
	createCampaignErr   error
	getOrgErr           error
	listOrgsErr         error
	listCampaignsErr    error
	getCampaignErr      error
	listOrgCampaignsErr error
	matchingDonorsErr   error
	donorsErr           error
	nftsErr             error
	burnErr             error
	matchingTxErr       error
	donateTxErr         error

	authNilOrg bool

	lastBurnOrgID      string
	lastBurnCampaignID string
	lastBurnTokenID    *big.Int

	orgToken      string
	orgTokenOrgID string
}

func newMockService() *mockService {
	return &mockService{
		orgs:           map[string]*domain.Organization{},
		campaigns:      map[string]*domain.Campaign{},
		orgCampaigns:   map[string][]*domain.Campaign{},
		matchingDonors: map[string][]*domain.MatchingDonor{},
		impactNFTs:     map[string][]*domain.ImpactNFT{},
	}
}

func (m *mockService) CreateOrganization(ctx context.Context, input domain.CreateOrganizationInput) (*domain.CreateOrganizationResult, error) {
	if m.createOrgErr != nil {
		return nil, m.createOrgErr
	}
	id := uuid.NewString()
	org := &domain.Organization{
		ID:            id,
		Name:          input.Name,
		Mission:       input.Mission,
		WalletAddress: common.HexToAddress("0x1234567890123456789012345678901234567890"),
		CreatedAt:     time.Unix(1700000000, 0).UTC(),
	}
	m.orgs[id] = org
	m.orgToken = "test-api-token-" + id
	m.orgTokenOrgID = id
	return &domain.CreateOrganizationResult{Organization: *org, APIToken: m.orgToken}, nil
}

func (m *mockService) AuthenticateOrganization(ctx context.Context, bearerToken string) (*domain.Organization, error) {
	if m.authNilOrg {
		return nil, nil
	}
	if bearerToken == m.orgToken {
		org := m.orgs[m.orgTokenOrgID]
		if org != nil {
			return org, nil
		}
	}
	return nil, domain.ErrNotFound
}

func (m *mockService) GetOrganization(ctx context.Context, orgID string) (*domain.Organization, error) {
	if m.getOrgErr != nil {
		return nil, m.getOrgErr
	}
	if org, ok := m.orgs[orgID]; ok {
		return org, nil
	}
	return nil, domain.ErrNotFound
}

func (m *mockService) ListOrganizations(ctx context.Context, query string) ([]domain.Organization, error) {
	if m.listOrgsErr != nil {
		return nil, m.listOrgsErr
	}
	out := []domain.Organization{}
	for _, org := range m.orgs {
		out = append(out, *org)
	}
	return out, nil
}

func (m *mockService) CreateCampaign(ctx context.Context, input domain.CreateCampaignInput) (*domain.Campaign, error) {
	if m.createCampaignErr != nil {
		return nil, m.createCampaignErr
	}
	id := uuid.NewString()
	c := &domain.Campaign{
		ID:                 id,
		OrgID:              input.OrgID,
		Name:               input.Name,
		Description:        input.Description,
		TokenAddress:       input.TokenAddress,
		BeneficiaryAddress: input.BeneficiaryAddress,
		ContractAddress:    common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
		NFTContractAddress: common.HexToAddress("0xbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"),
		EndTime:            input.EndTime,
		Status:             domain.CampaignStatusInProgress,
		SeedBlock:          12345,
		LastScannedBlock:   12345,
		CreatedAt:          time.Unix(1700000000, 0).UTC(),
	}
	m.campaigns[id] = c
	m.orgCampaigns[input.OrgID] = append(m.orgCampaigns[input.OrgID], c)
	return c, nil
}

func (m *mockService) BurnImpactNFT(ctx context.Context, orgID, campaignID string, tokenID *big.Int) (*domain.ImpactNFT, error) {
	m.lastBurnOrgID = orgID
	m.lastBurnCampaignID = campaignID
	m.lastBurnTokenID = new(big.Int).Set(tokenID)
	if m.burnErr != nil {
		return nil, m.burnErr
	}
	nft := &domain.ImpactNFT{
		ID:                   uuid.NewString(),
		CampaignID:           campaignID,
		TokenID:              new(big.Int).Set(tokenID),
		DonorAddress:         common.HexToAddress("0x1111111111111111111111111111111111111111"),
		MatchingDonorAddress: common.HexToAddress("0x2222222222222222222222222222222222222222"),
		ImpactAmount:         big.NewInt(50),
		TxHash:               common.HexToHash("0x3333333333333333333333333333333333333333333333333333333333333333"),
		Burned:               true,
	}
	m.impactNFTs[campaignID] = append(m.impactNFTs[campaignID], nft)
	return nft, nil
}

func (m *mockService) GetCampaign(ctx context.Context, campaignID string) (*domain.Campaign, error) {
	if m.getCampaignErr != nil {
		return nil, m.getCampaignErr
	}
	if c, ok := m.campaigns[campaignID]; ok {
		return c, nil
	}
	return nil, domain.ErrNotFound
}

func (m *mockService) ListCampaigns(ctx context.Context, filter domain.CampaignFilter) ([]domain.Campaign, error) {
	if m.listCampaignsErr != nil {
		return nil, m.listCampaignsErr
	}
	out := []domain.Campaign{}
	for _, c := range m.campaigns {
		if filter.OrgID != "" && c.OrgID != filter.OrgID {
			continue
		}
		if filter.Status != "" && c.Status != filter.Status {
			continue
		}
		if filter.Query != "" {
			nameLower := strings.ToLower(c.Name)
			descLower := strings.ToLower(c.Description)
			if !strings.Contains(nameLower, strings.ToLower(filter.Query)) &&
				!strings.Contains(descLower, strings.ToLower(filter.Query)) {
				continue
			}
		}
		out = append(out, *c)
	}
	return out, nil
}

func (m *mockService) ListCampaignMatchingDonors(ctx context.Context, campaignID string) ([]domain.MatchingDonor, error) {
	if m.matchingDonorsErr != nil {
		return nil, m.matchingDonorsErr
	}
	ptr := m.matchingDonors[campaignID]
	out := make([]domain.MatchingDonor, 0, len(ptr))
	for _, d := range ptr {
		if d != nil {
			out = append(out, *d)
		}
	}
	return out, nil
}

func (m *mockService) GetCampaignDonors(ctx context.Context, campaignID string) (*domain.CampaignDonorsResult, error) {
	if m.donorsErr != nil {
		return nil, m.donorsErr
	}
	return m.donorsResult, nil
}

func (m *mockService) ListCampaignImpactNFTs(ctx context.Context, campaignID string) ([]domain.ImpactNFT, error) {
	if m.nftsErr != nil {
		return nil, m.nftsErr
	}
	ptr := m.impactNFTs[campaignID]
	out := make([]domain.ImpactNFT, 0, len(ptr))
	for _, n := range ptr {
		if n != nil {
			out = append(out, *n)
		}
	}
	return out, nil
}

func (m *mockService) BuildMatchingTx(ctx context.Context, campaignID string, from common.Address, amount *big.Int) ([]domain.UnsignedTx, error) {
	if m.matchingTxErr != nil {
		return nil, m.matchingTxErr
	}
	return m.matchingTxs, nil
}

func (m *mockService) BuildDonateTx(ctx context.Context, campaignID string, from common.Address, amount *big.Int) ([]domain.UnsignedTx, error) {
	if m.donateTxErr != nil {
		return nil, m.donateTxErr
	}
	return m.donateTxs, nil
}

func newHandler(t *testing.T, svc domain.Service) http.Handler {
	t.Helper()
	return server.NewHandler(svc)
}

func req(method, path string, body io.Reader, authToken ...string) *http.Request {
	r := httptest.NewRequest(method, path, body)
	if len(authToken) > 0 && authToken[0] != "" {
		r.Header.Set("Authorization", "Bearer "+authToken[0])
	}
	return r
}

func jsonBody(v any) io.Reader {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return strings.NewReader(string(b))
}

func decodeBody(t *testing.T, rec *httptest.ResponseRecorder, into any) {
	t.Helper()
	if err := json.NewDecoder(rec.Body).Decode(into); err != nil {
		t.Fatalf("decode response body: %v (raw: %s)", err, rec.Body.String())
	}
}

func assertStatus(t *testing.T, rec *httptest.ResponseRecorder, want int) {
	t.Helper()
	if rec.Code != want {
		t.Fatalf("expected status %d, got %d: %s", want, rec.Code, rec.Body.String())
	}
}

func assertErrorBody(t *testing.T, rec *httptest.ResponseRecorder, wantErr string) {
	t.Helper()
	var body struct {
		Error string `json:"error"`
	}
	decodeBody(t, rec, &body)
	if !strings.Contains(body.Error, wantErr) {
		t.Fatalf("expected error to contain %q, got %q", wantErr, body.Error)
	}
}

func createOrgViaAPI(t *testing.T, h http.Handler, name, mission string) (string, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req(http.MethodPost, "/organizations", jsonBody(map[string]string{"name": name, "mission": mission})))
	assertStatus(t, rec, http.StatusCreated)
	var resp struct {
		ID       string `json:"id"`
		APIToken string `json:"api_token"`
	}
	decodeBody(t, rec, &resp)
	return resp.ID, resp.APIToken
}

func createCampaignViaAPI(t *testing.T, h http.Handler, orgID, token string) string {
	t.Helper()
	endTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
	body := map[string]any{
		"name":        "Test Campaign",
		"description": "A test campaign",
		"end_time":    endTime,
		"beneficiary": "0x1111111111111111111111111111111111111111",
		"token":       "0x2222222222222222222222222222222222222222",
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req(http.MethodPost, "/organizations/"+orgID+"/campaigns", jsonBody(body), token))
	assertStatus(t, rec, http.StatusCreated)
	var resp struct {
		ID string `json:"id"`
	}
	decodeBody(t, rec, &resp)
	return resp.ID
}

func TestOrgSignupAndAuth(t *testing.T) {
	svc := newMockService()
	h := newHandler(t, svc)

	t.Run("signup returns 201 with org and plaintext api_token once", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations", jsonBody(map[string]string{"name": "Clean Water", "mission": "Safe water"})))
		assertStatus(t, rec, http.StatusCreated)
		var body struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			Mission       string `json:"mission"`
			WalletAddress string `json:"wallet_address"`
			APIToken      string `json:"api_token"`
			CreatedAt     string `json:"created_at"`
		}
		decodeBody(t, rec, &body)
		if body.ID == "" || body.Name != "Clean Water" || body.Mission != "Safe water" {
			t.Fatalf("unexpected org response: %+v", body)
		}
		if body.WalletAddress == "" {
			t.Fatal("expected wallet_address")
		}
		if body.APIToken == "" {
			t.Fatal("expected plaintext api_token")
		}
		if body.CreatedAt == "" {
			t.Fatal("expected created_at")
		}
		// Secrets must not leak
		if strings.Contains(rec.Body.String(), "private_key") || strings.Contains(rec.Body.String(), "api_token_hash") {
			t.Fatal("organization response leaked secret fields")
		}
	})

	t.Run("signup missing name returns 400", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations", jsonBody(map[string]string{"mission": "x"})))
		assertStatus(t, rec, http.StatusBadRequest)
		assertErrorBody(t, rec, "name is required")
	})

	t.Run("signup unknown JSON field rejected 400", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations", strings.NewReader(`{"name":"x","mission":"y","extra":1}`)))
		assertStatus(t, rec, http.StatusBadRequest)
		assertErrorBody(t, rec, "unknown field")
	})

	t.Run("401 on missing bearer token", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/some-org-id/campaigns", nil))
		assertStatus(t, rec, http.StatusUnauthorized)
		assertErrorBody(t, rec, "unauthorized")
	})

	t.Run("401 on bad bearer token", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/some-org-id/campaigns", nil, "not-a-real-token"))
		assertStatus(t, rec, http.StatusUnauthorized)
		assertErrorBody(t, rec, "unauthorized")
	})

	t.Run("403 when token belongs to different org than path orgID", func(t *testing.T) {
		_, token := createOrgViaAPI(t, h, "Org A", "mission A")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/different-org-id/campaigns", nil, token))
		assertStatus(t, rec, http.StatusForbidden)
		assertErrorBody(t, rec, "forbidden")
	})

	t.Run("org nil from service returns 401", func(t *testing.T) {
		svc.authNilOrg = true
		_, token := createOrgViaAPI(t, h, "Org", "mission")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/some-org-id/campaigns", nil, token))
		assertStatus(t, rec, http.StatusUnauthorized)
	})
}

func TestCampaignCreation(t *testing.T) {
	svc := newMockService()
	h := newHandler(t, svc)

	t.Run("create campaign returns 201 with full campaign object", func(t *testing.T) {
		orgID, token := createOrgViaAPI(t, h, "Org A", "mission A")
		endTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
		body := map[string]any{
			"name":        "Clean Water Wells",
			"description": "Drilling wells for clean water",
			"end_time":    endTime,
			"beneficiary": "0x1111111111111111111111111111111111111111",
			"token":       "0x2222222222222222222222222222222222222222",
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/"+orgID+"/campaigns", jsonBody(body), token))
		assertStatus(t, rec, http.StatusCreated)
		var resp struct {
			ID                 string `json:"id"`
			OrgID              string `json:"org_id"`
			Name               string `json:"name"`
			Description        string `json:"description"`
			TokenAddress       string `json:"token_address"`
			BeneficiaryAddress string `json:"beneficiary_address"`
			ContractAddress    string `json:"contract_address"`
			NFTContractAddress string `json:"nft_contract_address"`
			EndTime            string `json:"end_time"`
			Status             string `json:"status"`
			SeedBlock          uint64 `json:"seed_block"`
		}
		decodeBody(t, rec, &resp)
		if resp.ID == "" || resp.OrgID != orgID {
			t.Fatalf("unexpected campaign response: %+v", resp)
		}
		if resp.ContractAddress == "" || resp.NFTContractAddress == "" {
			t.Fatal("expected contract addresses")
		}
		if resp.Status != "in_progress" {
			t.Fatalf("expected in_progress status, got %q", resp.Status)
		}
		if resp.SeedBlock == 0 {
			t.Fatal("expected seed_block")
		}
	})

	t.Run("create campaign missing required field returns 400", func(t *testing.T) {
		orgID, token := createOrgViaAPI(t, h, "Org A", "mission A")
		endTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
		complete := map[string]any{
			"name":        "X",
			"description": "Y",
			"end_time":    endTime,
			"beneficiary": "0x1111111111111111111111111111111111111111",
			"token":       "0x2222222222222222222222222222222222222222",
		}
		for field := range complete {
			bad := map[string]any{}
			for k, v := range complete {
				if k != field {
					bad[k] = v
				}
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req(http.MethodPost, "/organizations/"+orgID+"/campaigns", jsonBody(bad), token))
			assertStatus(t, rec, http.StatusBadRequest)
			assertErrorBody(t, rec, field+" is required")
		}
	})

	t.Run("create campaign unknown end_time rejected 400", func(t *testing.T) {
		orgID, token := createOrgViaAPI(t, h, "Org A", "mission A")
		body := map[string]any{
			"name":        "X",
			"description": "Y",
			"end_time":    "not-a-time",
			"beneficiary": "0x1111111111111111111111111111111111111111",
			"token":       "0x2222222222222222222222222222222222222222",
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/"+orgID+"/campaigns", jsonBody(body), token))
		assertStatus(t, rec, http.StatusBadRequest)
		assertErrorBody(t, rec, "end_time")
	})

	t.Run("create campaign unknown JSON field rejected 400", func(t *testing.T) {
		orgID, token := createOrgViaAPI(t, h, "Org A", "mission A")
		endTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
		body := map[string]any{
			"name":        "X",
			"description": "Y",
			"end_time":    endTime,
			"beneficiary": "0x1111111111111111111111111111111111111111",
			"token":       "0x2222222222222222222222222222222222222222",
			"bogus":       1,
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/"+orgID+"/campaigns", jsonBody(body), token))
		assertStatus(t, rec, http.StatusBadRequest)
		assertErrorBody(t, rec, "unknown field")
	})

	t.Run("create campaign 401 without bearer token", func(t *testing.T) {
		orgID := uuid.NewString()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/"+orgID+"/campaigns", nil))
		assertStatus(t, rec, http.StatusUnauthorized)
	})

	t.Run("create campaign 403 wrong org token", func(t *testing.T) {
		_, token := createOrgViaAPI(t, h, "Org A", "mission A")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/different-org-id/campaigns", nil, token))
		assertStatus(t, rec, http.StatusForbidden)
	})

	t.Run("create campaign service error maps to correct status", func(t *testing.T) {
		orgID, token := createOrgViaAPI(t, h, "Org A", "mission A")
		svc.createCampaignErr = domain.ErrValidation
		endTime := time.Now().Add(24 * time.Hour).UTC().Format(time.RFC3339)
		body := map[string]any{
			"name":        "X",
			"description": "Y",
			"end_time":    endTime,
			"beneficiary": "0x1111111111111111111111111111111111111111",
			"token":       "0x2222222222222222222222222222222222222222",
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/"+orgID+"/campaigns", jsonBody(body), token))
		assertStatus(t, rec, http.StatusBadRequest)
		assertErrorBody(t, rec, "validation failed")
		svc.createCampaignErr = nil
	})
}

func TestNFTPartialAndBurn(t *testing.T) {
	svc := newMockService()
	h := newHandler(t, svc)

	t.Run("burn NFT returns 200 updated record", func(t *testing.T) {
		orgID, token := createOrgViaAPI(t, h, "Org A", "mission A")
		campaignID := createCampaignViaAPI(t, h, orgID, token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/"+orgID+"/campaigns/"+campaignID+"/nfts/7/burn", nil, token))
		assertStatus(t, rec, http.StatusOK)
		var resp struct {
			TokenID      string `json:"token_id"`
			ImpactAmount string `json:"impact_amount"`
			Burned       bool   `json:"burned"`
			TxHash       string `json:"tx_hash"`
			DonorAddress string `json:"donor_address"`
		}
		decodeBody(t, rec, &resp)
		if resp.TokenID != "7" || !resp.Burned || resp.ImpactAmount != "50" {
			t.Fatalf("unexpected burn response: %+v", resp)
		}
	})

	t.Run("burn NFT validates tokenID is positive uint256", func(t *testing.T) {
		orgID, token := createOrgViaAPI(t, h, "Org A", "mission A")
		campaignID := createCampaignViaAPI(t, h, orgID, token)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/"+orgID+"/campaigns/"+campaignID+"/nfts/0/burn", nil, token))
		assertStatus(t, rec, http.StatusBadRequest)
		assertErrorBody(t, rec, "tokenID")
	})

	t.Run("burn NFT 401 without bearer token", func(t *testing.T) {
		orgID := uuid.NewString()
		campaignID := uuid.NewString()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/"+orgID+"/campaigns/"+campaignID+"/nfts/1/burn", nil))
		assertStatus(t, rec, http.StatusUnauthorized)
	})

	t.Run("burn NFT service error maps to correct status", func(t *testing.T) {
		orgID, token := createOrgViaAPI(t, h, "Org A", "mission A")
		campaignID := createCampaignViaAPI(t, h, orgID, token)
		svc.burnErr = domain.ErrNotFound
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations/"+orgID+"/campaigns/"+campaignID+"/nfts/99/burn", nil, token))
		assertStatus(t, rec, http.StatusNotFound)
		assertErrorBody(t, rec, "not found")
		svc.burnErr = nil
	})
}

func TestDiscoveryEndpoints(t *testing.T) {
	svc := newMockService()
	h := newHandler(t, svc)

	orgID, token := createOrgViaAPI(t, h, "Clean Water Fund", "Safe drinking water access")
	campaignID := createCampaignViaAPI(t, h, orgID, token)

	t.Run("GET /organizations lists orgs and supports ?q=", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodGet, "/organizations?q=Clean", nil))
		assertStatus(t, rec, http.StatusOK)
		var resp struct {
			Organizations []struct {
				ID   string `json:"id"`
				Name string `json:"name"`
			} `json:"organizations"`
		}
		decodeBody(t, rec, &resp)
		if len(resp.Organizations) == 0 {
			t.Fatal("expected at least one organization")
		}
		// Secrets must not leak in list
		body := rec.Body.String()
		if strings.Contains(body, "private_key") || strings.Contains(body, "api_token_hash") {
			t.Fatal("organization list leaked secret fields")
		}
	})

	t.Run("GET /organizations/{orgID} omits secrets", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodGet, "/organizations/"+orgID, nil))
		assertStatus(t, rec, http.StatusOK)
		var resp struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			WalletAddress string `json:"wallet_address"`
		}
		decodeBody(t, rec, &resp)
		if resp.ID != orgID {
			t.Fatalf("unexpected org: %+v", resp)
		}
		body := rec.Body.String()
		if strings.Contains(body, "private_key") || strings.Contains(body, "api_token_hash") {
			t.Fatal("organization get leaked secret fields")
		}
	})

	t.Run("GET /organizations/{orgID} 404 when missing", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodGet, "/organizations/"+uuid.NewString(), nil))
		assertStatus(t, rec, http.StatusNotFound)
	})

	t.Run("GET /campaigns supports ?status= and ?org_id=", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodGet, "/campaigns?status=in_progress&org_id="+orgID, nil))
		assertStatus(t, rec, http.StatusOK)
		var resp struct {
			Campaigns []struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"campaigns"`
		}
		decodeBody(t, rec, &resp)
		if len(resp.Campaigns) == 0 {
			t.Fatal("expected at least one campaign")
		}
		for _, c := range resp.Campaigns {
			if c.Status != "in_progress" {
				t.Fatalf("unexpected status %q", c.Status)
			}
		}
	})

	t.Run("GET /campaigns/{campaignID} returns campaign", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodGet, "/campaigns/"+campaignID, nil))
		assertStatus(t, rec, http.StatusOK)
		var resp struct {
			ID        string `json:"id"`
			Status    string `json:"status"`
			SeedBlock uint64 `json:"seed_block"`
		}
		decodeBody(t, rec, &resp)
		if resp.ID != campaignID {
			t.Fatalf("unexpected campaign: %+v", resp)
		}
	})

	t.Run("GET /campaigns/{campaignID} 404 when missing", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodGet, "/campaigns/"+uuid.NewString(), nil))
		assertStatus(t, rec, http.StatusNotFound)
	})

	t.Run("GET /campaigns/{campaignID}/matching-donors returns base-10 string amounts", func(t *testing.T) {
		bigVal, _ := new(big.Int).SetString("123456789012345678901234567890", 10)
		svc.matchingDonors[campaignID] = []*domain.MatchingDonor{
			{
				ID:              uuid.NewString(),
				DonorAddress:    common.HexToAddress("0x1111111111111111111111111111111111111111"),
				Status:          domain.MatchingStatusInProgress,
				CommittedAmount: bigVal,
				MatchedAmount:   big.NewInt(100),
				RefundedAmount:  big.NewInt(0),
			},
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodGet, "/campaigns/"+campaignID+"/matching-donors", nil))
		assertStatus(t, rec, http.StatusOK)
		var resp struct {
			MatchingDonors []struct {
				CommittedAmount string `json:"committed_amount"`
				MatchedAmount   string `json:"matched_amount"`
				RefundedAmount  string `json:"refunded_amount"`
				Status          string `json:"status"`
			} `json:"matching_donors"`
		}
		decodeBody(t, rec, &resp)
		if len(resp.MatchingDonors) != 1 {
			t.Fatalf("expected 1 matching donor, got %d", len(resp.MatchingDonors))
		}
		if resp.MatchingDonors[0].CommittedAmount != bigVal.String() {
			t.Fatalf("committed_amount not base-10 string: %q", resp.MatchingDonors[0].CommittedAmount)
		}
		if resp.MatchingDonors[0].Status != "in_progress" {
			t.Fatalf("unexpected status %q", resp.MatchingDonors[0].Status)
		}
	})

	t.Run("GET /campaigns/{campaignID}/donors serializes large uint256 overall_impact", func(t *testing.T) {
		huge, _ := new(big.Int).SetString("99999999999999999999999999999999999999999999999999999", 10)
		svc.donorsResult = &domain.CampaignDonorsResult{
			Donations: []domain.Donation{
				{
					ID:           uuid.NewString(),
					CampaignID:   campaignID,
					DonorAddress: common.HexToAddress("0x1111111111111111111111111111111111111111"),
					Amount:       big.NewInt(60),
					BlockNumber:  42,
					TxHash:       common.HexToHash("0xdeadbeef"),
					LogIndex:     0,
				},
			},
			Donors: []domain.DonorImpactSummary{
				{
					DonorAddress:         common.HexToAddress("0x1111111111111111111111111111111111111111"),
					TotalDonated:         big.NewInt(60),
					TotalMatchedUnlocked: big.NewInt(40),
					OverallImpact:        huge,
				},
			},
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodGet, "/campaigns/"+campaignID+"/donors", nil))
		assertStatus(t, rec, http.StatusOK)
		var resp struct {
			Donations []struct {
				Amount string `json:"amount"`
			} `json:"donations"`
			Donors []struct {
				TotalDonated         string `json:"total_donated"`
				TotalMatchedUnlocked string `json:"total_matched_unlocked"`
				OverallImpact        string `json:"overall_impact"`
			} `json:"donors"`
		}
		decodeBody(t, rec, &resp)
		if len(resp.Donors) != 1 {
			t.Fatalf("expected 1 donor, got %d", len(resp.Donors))
		}
		if resp.Donors[0].OverallImpact != huge.String() {
			t.Fatalf("overall_impact not base-10 string: %q", resp.Donors[0].OverallImpact)
		}
		if resp.Donors[0].TotalDonated != "60" {
			t.Fatalf("total_donated wrong: %q", resp.Donors[0].TotalDonated)
		}
	})

	t.Run("GET /campaigns/{campaignID}/nfts returns minted NFTs", func(t *testing.T) {
		svc.impactNFTs[campaignID] = []*domain.ImpactNFT{
			{
				ID:                   uuid.NewString(),
				CampaignID:           campaignID,
				TokenID:              big.NewInt(1),
				DonorAddress:         common.HexToAddress("0x1111111111111111111111111111111111111111"),
				MatchingDonorAddress: common.HexToAddress("0x2222222222222222222222222222222222222222"),
				ImpactAmount:         big.NewInt(50),
				TxHash:               common.HexToHash("0xabc"),
				Burned:               false,
			},
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodGet, "/campaigns/"+campaignID+"/nfts", nil))
		assertStatus(t, rec, http.StatusOK)
		var resp struct {
			NFTs []struct {
				TokenID              string `json:"token_id"`
				ImpactAmount         string `json:"impact_amount"`
				Burned               bool   `json:"burned"`
				DonorAddress         string `json:"donor_address"`
				MatchingDonorAddress string `json:"matching_donor_address"`
				TxHash               string `json:"tx_hash"`
			} `json:"nfts"`
		}
		decodeBody(t, rec, &resp)
		if len(resp.NFTs) != 1 {
			t.Fatalf("expected 1 NFT, got %d", len(resp.NFTs))
		}
		if resp.NFTs[0].TokenID != "1" || resp.NFTs[0].ImpactAmount != "50" || resp.NFTs[0].Burned {
			t.Fatalf("unexpected NFT: %+v", resp.NFTs[0])
		}
	})
}

func TestUnsignedTxEndpoints(t *testing.T) {
	svc := newMockService()
	h := newHandler(t, svc)

	from := common.HexToAddress("0x3333333333333333333333333333333333333333")
	campaignID := uuid.NewString()

	svc.matchingTxs = []domain.UnsignedTx{
		{
			From:        from,
			To:          common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
			Nonce:       5,
			GasLimit:    120000,
			GasPrice:    big.NewInt(0),
			Value:       big.NewInt(1000),
			Data:        []byte{0x01, 0x02},
			ChainID:     big.NewInt(1337),
			Description: "ERC20.approve",
		},
		{
			From:        from,
			To:          common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
			Nonce:       6,
			GasLimit:    200000,
			GasPrice:    big.NewInt(0),
			Value:       big.NewInt(1000),
			Data:        []byte{0x03},
			ChainID:     big.NewInt(1337),
			Description: "Campaign.registerMatchingDonor",
		},
	}
	svc.donateTxs = []domain.UnsignedTx{
		{
			From:        from,
			To:          common.HexToAddress("0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"),
			Nonce:       7,
			GasLimit:    100000,
			GasPrice:    big.NewInt(0),
			Value:       big.NewInt(600),
			Data:        []byte{0x04},
			ChainID:     big.NewInt(1337),
			Description: "Campaign.donate",
		},
	}

	t.Run("matching-tx returns ordered unsigned transactions", func(t *testing.T) {
		body := map[string]string{"from": from.Hex(), "amount": "1000"}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/campaigns/"+campaignID+"/matching-tx", jsonBody(body)))
		assertStatus(t, rec, http.StatusOK)
		var resp struct {
			Transactions []struct {
				From        string `json:"from"`
				To          string `json:"to"`
				Nonce       uint64 `json:"nonce"`
				GasLimit    uint64 `json:"gas_limit"`
				GasPrice    string `json:"gas_price"`
				Value       string `json:"value"`
				Data        string `json:"data"`
				ChainID     string `json:"chain_id"`
				Description string `json:"description"`
			} `json:"transactions"`
		}
		decodeBody(t, rec, &resp)
		if len(resp.Transactions) != 2 {
			t.Fatalf("expected 2 transactions, got %d", len(resp.Transactions))
		}
		if resp.Transactions[0].Description != "ERC20.approve" || resp.Transactions[1].Description != "Campaign.registerMatchingDonor" {
			t.Fatalf("unexpected transaction order: %+v", resp.Transactions)
		}
		if resp.Transactions[0].GasPrice != "0" || resp.Transactions[0].ChainID != "1337" {
			t.Fatalf("gas_price/chain_id not base-10 strings: %+v", resp.Transactions[0])
		}
		if resp.Transactions[0].Nonce != 5 || resp.Transactions[1].Nonce != 6 {
			t.Fatalf("nonces not sequential: %+v", resp.Transactions)
		}
	})

	t.Run("donate-tx returns unsigned transactions", func(t *testing.T) {
		body := map[string]string{"from": from.Hex(), "amount": "600"}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/campaigns/"+campaignID+"/donate-tx", jsonBody(body)))
		assertStatus(t, rec, http.StatusOK)
		var resp struct {
			Transactions []struct {
				Description string `json:"description"`
				Value       string `json:"value"`
			} `json:"transactions"`
		}
		decodeBody(t, rec, &resp)
		if len(resp.Transactions) != 1 || resp.Transactions[0].Value != "600" {
			t.Fatalf("unexpected donate tx: %+v", resp.Transactions)
		}
	})

	t.Run("matching-tx missing from/amount returns 400", func(t *testing.T) {
		for _, bad := range []map[string]string{
			{"amount": "1000"},
			{"from": from.Hex()},
			{},
		} {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req(http.MethodPost, "/campaigns/"+campaignID+"/matching-tx", jsonBody(bad)))
			assertStatus(t, rec, http.StatusBadRequest)
		}
	})

	t.Run("matching-tx amount must be positive", func(t *testing.T) {
		body := map[string]string{"from": from.Hex(), "amount": "0"}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/campaigns/"+campaignID+"/matching-tx", jsonBody(body)))
		assertStatus(t, rec, http.StatusBadRequest)
		assertErrorBody(t, rec, "amount")
	})

	t.Run("matching-tx invalid from address returns 400", func(t *testing.T) {
		body := map[string]string{"from": "not-an-address", "amount": "1000"}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/campaigns/"+campaignID+"/matching-tx", jsonBody(body)))
		assertStatus(t, rec, http.StatusBadRequest)
	})

	t.Run("unsigned-tx service error maps to correct status", func(t *testing.T) {
		svc.matchingTxErr = domain.ErrNotFound
		body := map[string]string{"from": from.Hex(), "amount": "1000"}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/campaigns/"+campaignID+"/matching-tx", jsonBody(body)))
		assertStatus(t, rec, http.StatusNotFound)
		assertErrorBody(t, rec, "not found")
		svc.matchingTxErr = nil
	})
}

func TestSentinelErrorStatusMapping(t *testing.T) {
	svc := newMockService()
	h := newHandler(t, svc)

	mapping := []struct {
		name string
		err  error
		want int
	}{
		{"ErrValidation", domain.ErrValidation, http.StatusBadRequest},
		{"ErrUnauthorized", domain.ErrUnauthorized, http.StatusUnauthorized},
		{"ErrForbidden", domain.ErrForbidden, http.StatusForbidden},
		{"ErrNotFound", domain.ErrNotFound, http.StatusNotFound},
		{"ErrContractNotFound", domain.ErrContractNotFound, http.StatusNotFound},
		{"ErrConflict", domain.ErrConflict, http.StatusConflict},
		{"ErrCampaignEnded", domain.ErrCampaignEnded, http.StatusUnprocessableEntity},
		{"ErrExecutionReverted", domain.ErrExecutionReverted, http.StatusUnprocessableEntity},
	}

	for _, tc := range mapping {
		t.Run(tc.name, func(t *testing.T) {
			svc.getOrgErr = tc.err
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req(http.MethodGet, "/organizations/"+uuid.NewString(), nil))
			assertStatus(t, rec, tc.want)
			svc.getOrgErr = nil
		})
	}

	t.Run("nil service returns 503", func(t *testing.T) {
		rec := httptest.NewRecorder()
		server.NewHandler(nil).ServeHTTP(rec, req(http.MethodGet, "/organizations/"+uuid.NewString(), nil))
		assertStatus(t, rec, http.StatusServiceUnavailable)
	})
}

func TestStrictJSONEdgeCases(t *testing.T) {
	svc := newMockService()
	h := newHandler(t, svc)

	t.Run("oversized body rejected 400", func(t *testing.T) {
		// Body larger than 64 KiB
		payload := strings.Repeat("a", 64*1024+1)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations", strings.NewReader(payload)))
		assertStatus(t, rec, http.StatusBadRequest)
	})

	t.Run("non-object body rejected 400", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations", strings.NewReader(`[1,2,3]`)))
		assertStatus(t, rec, http.StatusBadRequest)
		assertErrorBody(t, rec, "single JSON object")
	})

	t.Run("empty body rejected 400", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations", nil))
		assertStatus(t, rec, http.StatusBadRequest)
	})

	t.Run("trailing content after object rejected 400", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations", strings.NewReader(`{"name":"x"}{}`)))
		assertStatus(t, rec, http.StatusBadRequest)
		assertErrorBody(t, rec, "single JSON object")
	})

	t.Run("malformed JSON rejected 400", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodPost, "/organizations", strings.NewReader(`{not json`)))
		assertStatus(t, rec, http.StatusBadRequest)
	})

	t.Run("orgID path must be canonical UUID", func(t *testing.T) {
		_, token := createOrgViaAPI(t, h, "Org A", "mission A")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodGet, "/organizations/not-a-uuid/campaigns", nil, token))
		assertStatus(t, rec, http.StatusBadRequest)
	})

	t.Run("unknown route returns 404", func(t *testing.T) {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req(http.MethodGet, "/no-such-route", nil))
		assertStatus(t, rec, http.StatusNotFound)
	})
}
