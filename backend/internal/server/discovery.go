package server

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

type matchingDonorResponse struct {
	ID              string `json:"id"`
	DonorAddress    string `json:"donor_address"`
	Status          string `json:"status"`
	CommittedAmount string `json:"committed_amount"`
	MatchedAmount   string `json:"matched_amount"`
	RefundedAmount  string `json:"refunded_amount"`
}

type matchingDonorsListResponse struct {
	MatchingDonors []matchingDonorResponse `json:"matching_donors"`
}

type donationResponse struct {
	ID         string `json:"id"`
	DonorAddress string `json:"donor_address"`
	Amount     string `json:"amount"`
	BlockNumber uint64 `json:"block_number"`
	TxHash     string `json:"tx_hash"`
	LogIndex   uint   `json:"log_index"`
}

type donorSummaryResponse struct {
	DonorAddress         string `json:"donor_address"`
	TotalDonated         string `json:"total_donated"`
	TotalMatchedUnlocked string `json:"total_matched_unlocked"`
	OverallImpact        string `json:"overall_impact"`
}

type campaignDonorsResponse struct {
	Donations []donationResponse     `json:"donations"`
	Donors    []donorSummaryResponse `json:"donors"`
}

type organizationListResponse struct {
	Organizations []organizationResponse `json:"organizations"`
}

type impactNFTsListResponse struct {
	NFTs []impactNFTResponse `json:"nfts"`
}

// handleListOrganizations handles GET /organizations (public, supports ?q= search).
func (s *Server) handleListOrganizations(w http.ResponseWriter, r *http.Request) {
	if !s.requireService(w) {
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	orgs, err := s.svc.ListOrganizations(r.Context(), query)
	if err != nil {
		writeError(w, err)
		return
	}
	resp := organizationListResponse{
		Organizations: make([]organizationResponse, 0, len(orgs)),
	}
	for _, org := range orgs {
		resp.Organizations = append(resp.Organizations, toOrganizationResponse(org))
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleGetOrganization handles GET /organizations/{orgID} (public, omits secrets).
func (s *Server) handleGetOrganization(w http.ResponseWriter, r *http.Request) {
	if !s.requireService(w) {
		return
	}
	orgID, err := parseUUID("orgID", chi.URLParam(r, "orgID"))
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

// handleListCampaigns handles GET /campaigns (public, supports ?q=, ?status=, ?org_id=).
func (s *Server) handleListCampaigns(w http.ResponseWriter, r *http.Request) {
	if !s.requireService(w) {
		return
	}
	filter, err := parseCampaignFilter(r, true)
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

// handleGetCampaign handles GET /campaigns/{campaignID} (public).
func (s *Server) handleGetCampaign(w http.ResponseWriter, r *http.Request) {
	if !s.requireService(w) {
		return
	}
	campaignID, err := parseUUID("campaignID", chi.URLParam(r, "campaignID"))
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

// handleListCampaignMatchingDonors handles GET /campaigns/{campaignID}/matching-donors (public).
func (s *Server) handleListCampaignMatchingDonors(w http.ResponseWriter, r *http.Request) {
	if !s.requireService(w) {
		return
	}
	campaignID, err := parseUUID("campaignID", chi.URLParam(r, "campaignID"))
	if err != nil {
		writeError(w, err)
		return
	}
	donors, err := s.svc.ListCampaignMatchingDonors(r.Context(), campaignID)
	if err != nil {
		writeError(w, err)
		return
	}
	resp := matchingDonorsListResponse{
		MatchingDonors: make([]matchingDonorResponse, 0, len(donors)),
	}
	for _, d := range donors {
		resp.MatchingDonors = append(resp.MatchingDonors, matchingDonorResponse{
			ID:              d.ID,
			DonorAddress:    d.DonorAddress.Hex(),
			Status:          string(d.Status),
			CommittedAmount: bigIntString(d.CommittedAmount),
			MatchedAmount:   bigIntString(d.MatchedAmount),
			RefundedAmount:  bigIntString(d.RefundedAmount),
		})
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleGetCampaignDonors handles GET /campaigns/{campaignID}/donors (public).
func (s *Server) handleGetCampaignDonors(w http.ResponseWriter, r *http.Request) {
	if !s.requireService(w) {
		return
	}
	campaignID, err := parseUUID("campaignID", chi.URLParam(r, "campaignID"))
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
	resp := campaignDonorsResponse{
		Donations: make([]donationResponse, 0, len(result.Donations)),
		Donors:    make([]donorSummaryResponse, 0, len(result.Donors)),
	}
	for _, d := range result.Donations {
		resp.Donations = append(resp.Donations, donationResponse{
			ID:         d.ID,
			DonorAddress: d.DonorAddress.Hex(),
			Amount:     bigIntString(d.Amount),
			BlockNumber: d.BlockNumber,
			TxHash:     d.TxHash.Hex(),
			LogIndex:   d.LogIndex,
		})
	}
	for _, d := range result.Donors {
		resp.Donors = append(resp.Donors, donorSummaryResponse{
			DonorAddress:        d.DonorAddress.Hex(),
			TotalDonated:        bigIntString(d.TotalDonated),
			TotalMatchedUnlocked: bigIntString(d.TotalMatchedUnlocked),
			OverallImpact:       bigIntString(d.OverallImpact),
		})
	}
	writeJSON(w, http.StatusOK, resp)
}

// handleListCampaignImpactNFTs handles GET /campaigns/{campaignID}/nfts (public).
func (s *Server) handleListCampaignImpactNFTs(w http.ResponseWriter, r *http.Request) {
	if !s.requireService(w) {
		return
	}
	campaignID, err := parseUUID("campaignID", chi.URLParam(r, "campaignID"))
	if err != nil {
		writeError(w, err)
		return
	}
	nfts, err := s.svc.ListCampaignImpactNFTs(r.Context(), campaignID)
	if err != nil {
		writeError(w, err)
		return
	}
	resp := impactNFTsListResponse{
		NFTs: make([]impactNFTResponse, 0, len(nfts)),
	}
	for _, n := range nfts {
		resp.NFTs = append(resp.NFTs, toImpactNFTResponse(n))
	}
	writeJSON(w, http.StatusOK, resp)
}
