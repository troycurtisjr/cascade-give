package server

import (
	"fmt"
	"math/big"
	"net/http"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

func toOrganizationResponse(org domain.Organization) Organization {
	return Organization{
		Id:            org.ID,
		Name:          org.Name,
		Mission:       org.Mission,
		WalletAddress: org.WalletAddress.Hex(),
		CreatedAt:     org.CreatedAt.UTC(),
	}
}

func toCampaignResponse(c domain.Campaign) Campaign {
	return Campaign{
		Id:                 c.ID,
		OrgId:              c.OrgID,
		Name:               c.Name,
		Description:        c.Description,
		TokenAddress:       c.TokenAddress.Hex(),
		BeneficiaryAddress: c.BeneficiaryAddress.Hex(),
		ContractAddress:    c.ContractAddress.Hex(),
		NftContractAddress: c.NFTContractAddress.Hex(),
		EndTime:            c.EndTime.UTC(),
		Status:             string(c.Status),
		SeedBlock:          c.SeedBlock,
		LastScannedBlock:   c.LastScannedBlock,
		CreatedAt:          c.CreatedAt.UTC(),
	}
}

func toCampaignListResponse(campaigns []domain.Campaign) CampaignListResponse {
	out := CampaignListResponse{Campaigns: make([]Campaign, 0, len(campaigns))}
	for _, c := range campaigns {
		out.Campaigns = append(out.Campaigns, toCampaignResponse(c))
	}
	return out
}

func toImpactNFTResponse(nft domain.ImpactNFT) ImpactNFT {
	return ImpactNFT{
		Id:                   nft.ID,
		CampaignId:           nft.CampaignID,
		TokenId:              bigIntString(nft.TokenID),
		DonorAddress:         nft.DonorAddress.Hex(),
		MatchingDonorAddress: nft.MatchingDonorAddress.Hex(),
		ImpactAmount:         bigIntString(nft.ImpactAmount),
		TxHash:               nft.TxHash.Hex(),
		Burned:               nft.Burned,
	}
}

// CreateOrganization handles POST /organizations (public signup).
func (s *Server) CreateOrganization(w http.ResponseWriter, r *http.Request) {
	if !s.requireService(w) {
		return
	}

	var req CreateOrganizationJSONRequestBody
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

	org := res.Organization
	writeJSON(w, http.StatusCreated, CreateOrganizationResponse{
		Id:            org.ID,
		Name:          org.Name,
		Mission:       org.Mission,
		WalletAddress: org.WalletAddress.Hex(),
		CreatedAt:     org.CreatedAt.UTC(),
		ApiToken:      res.APIToken,
	})
}

// ListOrganizationCampaigns handles GET /organizations/{orgID}/campaigns.
func (s *Server) ListOrganizationCampaigns(w http.ResponseWriter, r *http.Request, rawOrgID OrgIDPath, params ListOrganizationCampaignsParams) {
	if !s.requireService(w) {
		return
	}

	orgID, err := parseUUID("orgID", rawOrgID)
	if err != nil {
		writeError(w, err)
		return
	}
	filter, err := buildCampaignFilter(params.Q, params.Status, nil)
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

// CreateCampaign handles POST /organizations/{orgID}/campaigns (requires {orgID} bearer token).
func (s *Server) CreateCampaign(w http.ResponseWriter, r *http.Request, _ OrgIDPath) {
	org, ok := orgFromContext(r.Context())
	if !ok {
		writeError(w, domain.ErrUnauthorized)
		return
	}

	var req CreateCampaignJSONRequestBody
	if !decodeStrictJSON(w, r, &req) {
		return
	}
	input, err := campaignRequestToInput(org.ID, req)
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

func campaignRequestToInput(orgID string, req CreateCampaignRequest) (domain.CreateCampaignInput, error) {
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

// BurnImpactNFT handles POST /organizations/{orgID}/campaigns/{campaignID}/nfts/{tokenID}/burn
// (requires {orgID} bearer token). The request body must be empty or an empty JSON object.
func (s *Server) BurnImpactNFT(w http.ResponseWriter, r *http.Request, _ OrgIDPath, rawCampaignID CampaignIDPath, rawTokenID TokenIDPath) {
	org, ok := orgFromContext(r.Context())
	if !ok {
		writeError(w, domain.ErrUnauthorized)
		return
	}

	campaignID, err := parseUUID("campaignID", rawCampaignID)
	if err != nil {
		writeError(w, err)
		return
	}
	tokenID, err := parsePositiveUint256("tokenID", rawTokenID)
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

func buildCampaignFilter(rawQuery *SearchQuery, rawStatus *CampaignStatusQuery, rawOrgID *OrgIDQuery) (domain.CampaignFilter, error) {
	var filter domain.CampaignFilter
	if rawQuery != nil {
		filter.Query = strings.TrimSpace(*rawQuery)
	}
	if rawStatus != nil {
		if s := strings.TrimSpace(*rawStatus); s != "" {
			status := domain.CampaignStatus(s)
			if !status.Valid() {
				return domain.CampaignFilter{}, fmt.Errorf("%w: status must be %q or %q",
					domain.ErrValidation, domain.CampaignStatusInProgress, domain.CampaignStatusEnded)
			}
			filter.Status = status
		}
	}
	if rawOrgID != nil {
		if id := strings.TrimSpace(*rawOrgID); id != "" {
			orgID, err := parseUUID("org_id", id)
			if err != nil {
				return domain.CampaignFilter{}, err
			}
			filter.OrgID = orgID
		}
	}
	return filter, nil
}
