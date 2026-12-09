package server

import (
	"net/http"
	"strings"

	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// ListOrganizations handles GET /organizations (public, supports ?q= search).
func (s *Server) ListOrganizations(w http.ResponseWriter, r *http.Request, params ListOrganizationsParams) {
	if !s.requireService(w) {
		return
	}
	var query string
	if params.Q != nil {
		query = strings.TrimSpace(*params.Q)
	}
	orgs, err := s.svc.ListOrganizations(r.Context(), query)
	if err != nil {
		writeError(w, err)
		return
	}
	resp := OrganizationListResponse{
		Organizations: make([]Organization, 0, len(orgs)),
	}
	for _, org := range orgs {
		resp.Organizations = append(resp.Organizations, toOrganizationResponse(org))
	}
	writeJSON(w, http.StatusOK, resp)
}

// GetOrganization handles GET /organizations/{orgID} (public, omits secrets).
func (s *Server) GetOrganization(w http.ResponseWriter, r *http.Request, rawOrgID OrgIDPath) {
	if !s.requireService(w) {
		return
	}
	orgID, err := parseUUID("orgID", rawOrgID)
	if err != nil {
		writeError(w, err)
		return
	}
	org, err := s.svc.GetOrganization(r.Context(), orgID)
	if err != nil {
		writeError(w, err)
		return
	}
	if org == nil {
		writeError(w, domain.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, toOrganizationResponse(*org))
}

// ListCampaigns handles GET /campaigns (public, supports ?q=, ?status=, ?org_id=).
func (s *Server) ListCampaigns(w http.ResponseWriter, r *http.Request, params ListCampaignsParams) {
	if !s.requireService(w) {
		return
	}
	filter, err := buildCampaignFilter(params.Q, params.Status, params.OrgId)
	if err != nil {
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

// GetCampaign handles GET /campaigns/{campaignID} (public).
func (s *Server) GetCampaign(w http.ResponseWriter, r *http.Request, rawCampaignID CampaignIDPath) {
	if !s.requireService(w) {
		return
	}
	campaignID, err := parseUUID("campaignID", rawCampaignID)
	if err != nil {
		writeError(w, err)
		return
	}
	campaign, err := s.svc.GetCampaign(r.Context(), campaignID)
	if err != nil {
		writeError(w, err)
		return
	}
	if campaign == nil {
		writeError(w, domain.ErrNotFound)
		return
	}
	writeJSON(w, http.StatusOK, toCampaignResponse(*campaign))
}

// ListCampaignMatchingDonors handles GET /campaigns/{campaignID}/matching-donors (public).
func (s *Server) ListCampaignMatchingDonors(w http.ResponseWriter, r *http.Request, rawCampaignID CampaignIDPath) {
	if !s.requireService(w) {
		return
	}
	campaignID, err := parseUUID("campaignID", rawCampaignID)
	if err != nil {
		writeError(w, err)
		return
	}
	donors, err := s.svc.ListCampaignMatchingDonors(r.Context(), campaignID)
	if err != nil {
		writeError(w, err)
		return
	}
	resp := MatchingDonorsListResponse{
		MatchingDonors: make([]MatchingDonor, 0, len(donors)),
	}
	for _, d := range donors {
		resp.MatchingDonors = append(resp.MatchingDonors, MatchingDonor{
			Id:              d.ID,
			DonorAddress:    d.DonorAddress.Hex(),
			Status:          string(d.Status),
			CommittedAmount: bigIntString(d.CommittedAmount),
			MatchedAmount:   bigIntString(d.MatchedAmount),
			RefundedAmount:  bigIntString(d.RefundedAmount),
		})
	}
	writeJSON(w, http.StatusOK, resp)
}

// GetCampaignDonors handles GET /campaigns/{campaignID}/donors (public).
func (s *Server) GetCampaignDonors(w http.ResponseWriter, r *http.Request, rawCampaignID CampaignIDPath) {
	if !s.requireService(w) {
		return
	}
	campaignID, err := parseUUID("campaignID", rawCampaignID)
	if err != nil {
		writeError(w, err)
		return
	}
	result, err := s.svc.GetCampaignDonors(r.Context(), campaignID)
	if err != nil {
		writeError(w, err)
		return
	}
	if result == nil {
		writeError(w, errEmptyResult)
		return
	}
	resp := CampaignDonorsResponse{
		Donations: make([]Donation, 0, len(result.Donations)),
		Donors:    make([]DonorSummary, 0, len(result.Donors)),
	}
	for _, d := range result.Donations {
		resp.Donations = append(resp.Donations, Donation{
			Id:           d.ID,
			DonorAddress: d.DonorAddress.Hex(),
			Amount:       bigIntString(d.Amount),
			BlockNumber:  d.BlockNumber,
			TxHash:       d.TxHash.Hex(),
			LogIndex:     d.LogIndex,
		})
	}
	for _, d := range result.Donors {
		resp.Donors = append(resp.Donors, DonorSummary{
			DonorAddress:         d.DonorAddress.Hex(),
			TotalDonated:         bigIntString(d.TotalDonated),
			TotalMatchedUnlocked: bigIntString(d.TotalMatchedUnlocked),
			OverallImpact:        bigIntString(d.OverallImpact),
		})
	}
	writeJSON(w, http.StatusOK, resp)
}

// ListCampaignImpactNFTs handles GET /campaigns/{campaignID}/nfts (public).
func (s *Server) ListCampaignImpactNFTs(w http.ResponseWriter, r *http.Request, rawCampaignID CampaignIDPath) {
	if !s.requireService(w) {
		return
	}
	campaignID, err := parseUUID("campaignID", rawCampaignID)
	if err != nil {
		writeError(w, err)
		return
	}
	nfts, err := s.svc.ListCampaignImpactNFTs(r.Context(), campaignID)
	if err != nil {
		writeError(w, err)
		return
	}
	resp := ImpactNFTsListResponse{
		Nfts: make([]ImpactNFT, 0, len(nfts)),
	}
	for _, n := range nfts {
		resp.Nfts = append(resp.Nfts, toImpactNFTResponse(n))
	}
	writeJSON(w, http.StatusOK, resp)
}
