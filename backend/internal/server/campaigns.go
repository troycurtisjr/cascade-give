package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"

	"github.com/ethereum/go-ethereum/common"
	"github.com/go-chi/chi/v5"
	"github.com/troycurtisjr/cascade-give/internal/eth"
)

type createCampaignRequest struct {
	From            string `json:"from"`
	Destination     string `json:"destination"`
	DurationSeconds uint64 `json:"durationSeconds"`
}

type deployCampaignResponse struct {
	ContractAddress string `json:"contractAddress"`
	TransactionHash string `json:"transactionHash"`
	Creator         string `json:"creator"`
	Destination     string `json:"destination"`
	DurationSeconds uint64 `json:"durationSeconds"`
	BlockNumber     uint64 `json:"blockNumber"`
	GasUsed         uint64 `json:"gasUsed"`
}

type campaignStatusResponse struct {
	ContractAddress string `json:"contractAddress"`
	Creator         string `json:"creator"`
	Destination     string `json:"destination"`
	Deadline        uint64 `json:"deadline"`
	Balance         string `json:"balance"`
	Ended           bool   `json:"ended"`
}

type donateCampaignRequest struct {
	From  string `json:"from"`
	Value string `json:"value"`
}

type donateCampaignResponse struct {
	TransactionHash string `json:"transactionHash"`
	CampaignAddress string `json:"campaignAddress"`
	From            string `json:"from"`
	Value           string `json:"value"`
	BlockNumber     uint64 `json:"blockNumber"`
	GasUsed         uint64 `json:"gasUsed"`
}

type endCampaignRequest struct {
	From string `json:"from"`
}

type endCampaignResponse struct {
	TransactionHash   string `json:"transactionHash"`
	CampaignAddress   string `json:"campaignAddress"`
	From              string `json:"from"`
	Destination       string `json:"destination"`
	AmountTransferred string `json:"amountTransferred"`
	BlockNumber       uint64 `json:"blockNumber"`
	GasUsed           uint64 `json:"gasUsed"`
}

func (s *Server) handleCreateCampaign(w http.ResponseWriter, r *http.Request) {
	if s.campaigns == nil {
		s.writeJSON(r.Context(), w, http.StatusServiceUnavailable, errorResponse{
			Error: "campaign service unavailable",
		})
		return
	}

	var body createCampaignRequest
	if !s.decodeStrictJSON(w, r, &body) {
		return
	}

	if !common.IsHexAddress(body.From) {
		s.writeJSON(r.Context(), w, http.StatusBadRequest, errorResponse{
			Error: "from must be a valid hex Ethereum address",
		})
		return
	}
	if !common.IsHexAddress(body.Destination) || common.HexToAddress(body.Destination) == (common.Address{}) {
		s.writeJSON(r.Context(), w, http.StatusBadRequest, errorResponse{
			Error: "destination must be a valid non-zero hex Ethereum address",
		})
		return
	}
	if body.DurationSeconds == 0 {
		s.writeJSON(r.Context(), w, http.StatusBadRequest, errorResponse{
			Error: "durationSeconds must be a positive integer",
		})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), transferTimeout)
	defer cancel()

	res, err := s.campaigns.DeployCampaign(ctx, eth.DeployCampaignRequest{
		From:            common.HexToAddress(body.From),
		Destination:     common.HexToAddress(body.Destination),
		DurationSeconds: body.DurationSeconds,
	})
	if err != nil {
		s.writeCampaignError(r.Context(), w, "campaign deployment", err)
		return
	}

	s.writeJSON(r.Context(), w, http.StatusCreated, deployCampaignResponse{
		ContractAddress: res.ContractAddress.Hex(),
		TransactionHash: res.TransactionHash.Hex(),
		Creator:         res.Creator.Hex(),
		Destination:     res.Destination.Hex(),
		DurationSeconds: res.DurationSeconds,
		BlockNumber:     res.BlockNumber,
		GasUsed:         res.GasUsed,
	})
}

func (s *Server) handleGetCampaign(w http.ResponseWriter, r *http.Request) {
	if s.campaigns == nil {
		s.writeJSON(r.Context(), w, http.StatusServiceUnavailable, errorResponse{
			Error: "campaign service unavailable",
		})
		return
	}

	campaignAddr, ok := s.parseCampaignAddressParam(w, r)
	if !ok {
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), transferTimeout)
	defer cancel()

	status, err := s.campaigns.GetCampaign(ctx, campaignAddr)
	if err != nil {
		s.writeCampaignError(r.Context(), w, "campaign status query", err)
		return
	}

	balance := "0"
	if status.Balance != nil {
		balance = status.Balance.String()
	}

	s.writeJSON(r.Context(), w, http.StatusOK, campaignStatusResponse{
		ContractAddress: status.ContractAddress.Hex(),
		Creator:         status.Creator.Hex(),
		Destination:     status.Destination.Hex(),
		Deadline:        status.Deadline,
		Balance:         balance,
		Ended:           status.Ended,
	})
}

func (s *Server) handleDonateCampaign(w http.ResponseWriter, r *http.Request) {
	if s.campaigns == nil {
		s.writeJSON(r.Context(), w, http.StatusServiceUnavailable, errorResponse{
			Error: "campaign service unavailable",
		})
		return
	}

	campaignAddr, ok := s.parseCampaignAddressParam(w, r)
	if !ok {
		return
	}

	var body donateCampaignRequest
	if !s.decodeStrictJSON(w, r, &body) {
		return
	}

	if !common.IsHexAddress(body.From) {
		s.writeJSON(r.Context(), w, http.StatusBadRequest, errorResponse{
			Error: "from must be a valid hex Ethereum address",
		})
		return
	}

	value, ok := parsePositiveDecimalWei(body.Value)
	if !ok {
		s.writeJSON(r.Context(), w, http.StatusBadRequest, errorResponse{
			Error: "value must be a positive base-10 integer string in wei",
		})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), transferTimeout)
	defer cancel()

	res, err := s.campaigns.DonateToCampaign(ctx, eth.DonateCampaignRequest{
		From:     common.HexToAddress(body.From),
		Campaign: campaignAddr,
		Value:    value,
	})
	if err != nil {
		s.writeCampaignError(r.Context(), w, "campaign donation", err)
		return
	}

	s.writeJSON(r.Context(), w, http.StatusOK, donateCampaignResponse{
		TransactionHash: res.TransactionHash.Hex(),
		CampaignAddress: res.Campaign.Hex(),
		From:            res.From.Hex(),
		Value:           res.Value.String(),
		BlockNumber:     res.BlockNumber,
		GasUsed:         res.GasUsed,
	})
}

func (s *Server) handleEndCampaign(w http.ResponseWriter, r *http.Request) {
	if s.campaigns == nil {
		s.writeJSON(r.Context(), w, http.StatusServiceUnavailable, errorResponse{
			Error: "campaign service unavailable",
		})
		return
	}

	campaignAddr, ok := s.parseCampaignAddressParam(w, r)
	if !ok {
		return
	}

	var body endCampaignRequest
	if !s.decodeStrictJSON(w, r, &body) {
		return
	}

	if !common.IsHexAddress(body.From) {
		s.writeJSON(r.Context(), w, http.StatusBadRequest, errorResponse{
			Error: "from must be a valid hex Ethereum address",
		})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), transferTimeout)
	defer cancel()

	res, err := s.campaigns.EndCampaign(ctx, eth.EndCampaignRequest{
		From:     common.HexToAddress(body.From),
		Campaign: campaignAddr,
	})
	if err != nil {
		s.writeCampaignError(r.Context(), w, "campaign finalization", err)
		return
	}

	amount := big.NewInt(0)
	if res.AmountTransferred != nil {
		amount = res.AmountTransferred
	}

	s.writeJSON(r.Context(), w, http.StatusOK, endCampaignResponse{
		TransactionHash:   res.TransactionHash.Hex(),
		CampaignAddress:   res.Campaign.Hex(),
		From:              res.From.Hex(),
		Destination:       res.Destination.Hex(),
		AmountTransferred: amount.String(),
		BlockNumber:       res.BlockNumber,
		GasUsed:           res.GasUsed,
	})
}

func (s *Server) parseCampaignAddressParam(w http.ResponseWriter, r *http.Request) (common.Address, bool) {
	raw := chi.URLParam(r, "address")
	if !common.IsHexAddress(raw) || common.HexToAddress(raw) == (common.Address{}) {
		s.writeJSON(r.Context(), w, http.StatusBadRequest, errorResponse{
			Error: "campaign address must be a valid non-zero hex Ethereum address",
		})
		return common.Address{}, false
	}
	return common.HexToAddress(raw), true
}

func (s *Server) decodeStrictJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		s.writeJSON(r.Context(), w, http.StatusBadRequest, errorResponse{
			Error: "invalid JSON request body: " + err.Error(),
		})
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		s.writeJSON(r.Context(), w, http.StatusBadRequest, errorResponse{
			Error: "request body must contain a single JSON object",
		})
		return false
	}
	return true
}

func (s *Server) writeCampaignError(ctx context.Context, w http.ResponseWriter, op string, err error) {
	switch {
	case errors.Is(err, eth.ErrContractNotFound):
		s.writeJSON(ctx, w, http.StatusNotFound, errorResponse{
			Error: err.Error(),
		})
	case errors.Is(err, eth.ErrUnknownAccount), errors.Is(err, eth.ErrExecutionReverted):
		s.writeJSON(ctx, w, http.StatusUnprocessableEntity, errorResponse{
			Error: err.Error(),
		})
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		s.logger.WarnContext(ctx, op+" timed out", "error", err)
		s.writeJSON(ctx, w, http.StatusGatewayTimeout, errorResponse{
			Error: "timed out waiting for blockchain confirmation",
		})
	default:
		s.logger.ErrorContext(ctx, op+" failed", "error", err)
		s.writeJSON(ctx, w, http.StatusBadGateway, errorResponse{
			Error: "blockchain RPC error: " + err.Error(),
		})
	}
}
