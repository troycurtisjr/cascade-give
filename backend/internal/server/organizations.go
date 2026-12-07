package server

import (
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/go-chi/chi/v5"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

type createOrganizationRequest struct {
	Name    string `json:"name"`
	Mission string `json:"mission"`
}

type organizationResponse struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Mission       string    `json:"mission"`
	WalletAddress string    `json:"wallet_address"`
	CreatedAt     time.Time `json:"created_at"`
}

type createOrganizationResponse struct {
	organizationResponse
	APIToken string `json:"api_token"`
}

type createCampaignRequest struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	EndTime     json.RawMessage `json:"end_time"`
	Beneficiary string          `json:"beneficiary"`
	Token       string          `json:"token"`
}

type campaignResponse struct {
	ID                 string    `json:"id"`
	OrgID              string    `json:"org_id"`
	Name               string    `json:"name"`
	Description        string    `json:"description"`
	TokenAddress       string    `json:"token_address"`
	BeneficiaryAddress string    `json:"beneficiary_address"`
	ContractAddress    string    `json:"contract_address"`
	NFTContractAddress string    `json:"nft_contract_address"`
	EndTime            time.Time `json:"end_time"`
	Status             string    `json:"status"`
	SeedBlock          uint64    `json:"seed_block"`
	LastScannedBlock   uint64    `json:"last_scanned_block"`
	CreatedAt          time.Time `json:"created_at"`
}

type campaignListResponse struct {
	Campaigns []campaignResponse `json:"campaigns"`
}

type impactNFTResponse struct {
	ID                   string `json:"id"`
	CampaignID           string `json:"campaign_id"`
	TokenID              string `json:"token_id"`
	DonorAddress         string `json:"donor_address"`
	MatchingDonorAddress string `json:"matching_donor_address"`
	ImpactAmount         string `json:"impact_amount"`
	TxHash               string `json:"tx_hash"`
	Burned               bool   `json:"burned"`
}

func toOrganizationResponse(org domain.Organization) organizationResponse {
	return organizationResponse{
		ID:            org.ID,
		Name:          org.Name,
		Mission:       org.Mission,
		WalletAddress: org.WalletAddress.Hex(),
		CreatedAt:     org.CreatedAt.UTC(),
	}
}

func toCampaignResponse(c domain.Campaign) campaignResponse {
	return campaignResponse{
		ID:                 c.ID,
		OrgID:              c.OrgID,
		Name:               c.Name,
		Description:        c.Description,
		TokenAddress:       c.TokenAddress.Hex(),
		BeneficiaryAddress: c.BeneficiaryAddress.Hex(),
		ContractAddress:    c.ContractAddress.Hex(),
		NFTContractAddress: c.NFTContractAddress.Hex(),
		EndTime:            c.EndTime.UTC(),
		Status:             string(c.Status),
		SeedBlock:          c.SeedBlock,
		LastScannedBlock:   c.LastScannedBlock,
		CreatedAt:          c.CreatedAt.UTC(),
	}
}

func toCampaignListResponse(campaigns []domain.Campaign) campaignListResponse {
	out := campaignListResponse{Campaigns: make([]campaignResponse, 0, len(campaigns))}
	for _, c := range campaigns {
		out.Campaigns = append(out.Campaigns, toCampaignResponse(c))
	}
	return out
}

func toImpactNFTResponse(nft domain.ImpactNFT) impactNFTResponse {
	return impactNFTResponse{
		ID:                   nft.ID,
		CampaignID:           nft.CampaignID,
		TokenID:              bigIntString(nft.TokenID),
		DonorAddress:         nft.DonorAddress.Hex(),
		MatchingDonorAddress: nft.MatchingDonorAddress.Hex(),
		ImpactAmount:         bigIntString(nft.ImpactAmount),
		TxHash:               nft.TxHash.Hex(),
		Burned:               nft.Burned,
	}
}

// handleCreateOrganization handles POST /organizations (public signup).
func (s *Server) handleCreateOrganization(w http.ResponseWriter, r *http.Request) {
	if !s.requireService(w) {
		return
	}

	var req createOrganizationRequest
	if !decodeStrictJSON(w, r, &req) {
		return
	}
	name, err := requireNonBlank("name", req.Name)
	if err != nil {
		writeError(w, err)
		return
	}
	mission, err := requireNonBlank("mission", req.Mission)
	if err != nil {
		writeError(w, err)
		return
	}

	res, err := s.svc.CreateOrganization(r.Context(), domain.CreateOrganizationInput{
		Name:    name,
		Mission: mission,
	})
	if err != nil {
		writeError(w, err)
		return
	}
	if res == nil || res.APIToken == "" {
		writeError(w, errEmptyResult)
		return
	}

	writeJSON(w, http.StatusCreated, createOrganizationResponse{
		organizationResponse: toOrganizationResponse(res.Organization),
		APIToken:             res.APIToken,
	})
}

// handleListOrganizationCampaigns handles GET /organizations/{orgID}/campaigns.
func (s *Server) handleListOrganizationCampaigns(w http.ResponseWriter, r *http.Request) {
	if !s.requireService(w) {
		return
	}

	orgID, err := parseUUID("orgID", chi.URLParam(r, "orgID"))
	if err != nil {
		writeError(w, err)
		return
	}
	filter, err := parseCampaignFilter(r, false)
	if err != nil {
		writeError(w, err)
		return
	}
	filter.OrgID = orgID

	if _, err := s.svc.GetOrganization(r.Context(), orgID); err != nil {
		writeError(w, err)
		return
	}

	campaigns, err := s.svc.ListCampaigns(r.Context(), filter)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toCampaignListResponse(campaigns))
}

// handleCreateCampaign handles POST /organizations/{orgID}/campaigns (requires {orgID} bearer token).
func (s *Server) handleCreateCampaign(w http.ResponseWriter, r *http.Request) {
	org, ok := orgFromContext(r.Context())
	if !ok {
		writeError(w, domain.ErrUnauthorized)
		return
	}

	var req createCampaignRequest
	if !decodeStrictJSON(w, r, &req) {
		return
	}
	input, err := req.toInput(org.ID)
	if err != nil {
		writeError(w, err)
		return
	}

	campaign, err := s.svc.CreateCampaign(r.Context(), input)
	if err != nil {
		writeError(w, err)
		return
	}
	if campaign == nil {
		writeError(w, errEmptyResult)
		return
	}
	writeJSON(w, http.StatusCreated, toCampaignResponse(*campaign))
}

func (req createCampaignRequest) toInput(orgID string) (domain.CreateCampaignInput, error) {
	name, err := requireNonBlank("name", req.Name)
	if err != nil {
		return domain.CreateCampaignInput{}, err
	}
	description, err := requireNonBlank("description", req.Description)
	if err != nil {
		return domain.CreateCampaignInput{}, err
	}
	endTime, err := parseEndTime(req.EndTime)
	if err != nil {
		return domain.CreateCampaignInput{}, err
	}
	beneficiary, err := parseRequiredAddress("beneficiary", req.Beneficiary)
	if err != nil {
		return domain.CreateCampaignInput{}, err
	}
	token, err := parseRequiredAddress("token", req.Token)
	if err != nil {
		return domain.CreateCampaignInput{}, err
	}
	return domain.CreateCampaignInput{
		OrgID:              orgID,
		Name:               name,
		Description:        description,
		EndTime:            endTime,
		BeneficiaryAddress: beneficiary,
		TokenAddress:       token,
	}, nil
}

// handleBurnImpactNFT handles POST /organizations/{orgID}/campaigns/{campaignID}/nfts/{tokenID}/burn
// (requires {orgID} bearer token). The request body must be empty or an empty JSON object.
func (s *Server) handleBurnImpactNFT(w http.ResponseWriter, r *http.Request) {
	org, ok := orgFromContext(r.Context())
	if !ok {
		writeError(w, domain.ErrUnauthorized)
		return
	}

	campaignID, err := parseUUID("campaignID", chi.URLParam(r, "campaignID"))
	if err != nil {
		writeError(w, err)
		return
	}
	tokenID, err := parsePositiveUint256("tokenID", chi.URLParam(r, "tokenID"))
	if err != nil {
		writeError(w, err)
		return
	}
	if !decodeOptionalEmptyJSON(w, r) {
		return
	}

	nft, err := s.svc.BurnImpactNFT(r.Context(), org.ID, campaignID, new(big.Int).Set(tokenID))
	if err != nil {
		writeError(w, err)
		return
	}
	if nft == nil {
		writeError(w, errEmptyResult)
		return
	}
	writeJSON(w, http.StatusOK, toImpactNFTResponse(*nft))
}

func requireNonBlank(field, raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if v == "" {
		return "", fmt.Errorf("%w: %s is required", domain.ErrValidation, field)
	}
	return v, nil
}

func parseRequiredAddress(field, raw string) (common.Address, error) {
	if strings.TrimSpace(raw) == "" {
		return common.Address{}, fmt.Errorf("%w: %s is required", domain.ErrValidation, field)
	}
	return parseHexAddress(field, raw)
}

// parseCampaignFilter parses ?q= and ?status= (and ?org_id= when allowOrgID is true).
func parseCampaignFilter(r *http.Request, allowOrgID bool) (domain.CampaignFilter, error) {
	q := r.URL.Query()
	filter := domain.CampaignFilter{Query: strings.TrimSpace(q.Get("q"))}

	if raw := strings.TrimSpace(q.Get("status")); raw != "" {
		status := domain.CampaignStatus(raw)
		if !status.Valid() {
			return domain.CampaignFilter{}, fmt.Errorf("%w: status must be %q or %q",
				domain.ErrValidation, domain.CampaignStatusInProgress, domain.CampaignStatusEnded)
		}
		filter.Status = status
	}

	if allowOrgID {
		if raw := strings.TrimSpace(q.Get("org_id")); raw != "" {
			orgID, err := parseUUID("org_id", raw)
			if err != nil {
				return domain.CampaignFilter{}, err
			}
			filter.OrgID = orgID
		}
	}
	return filter, nil
}
