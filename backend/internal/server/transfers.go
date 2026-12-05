package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/troycurtisjr/cascade-give/internal/eth"
)

const (
	maxRequestBodyBytes = 64 << 10 // 64 KiB
	transferTimeout     = 20 * time.Second
)

type createTransferRequest struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Value string `json:"value"`
}

type transferResponse struct {
	TransactionHash string `json:"transactionHash"`
	From            string `json:"from"`
	To              string `json:"to"`
	Value           string `json:"value"`
	BlockNumber     uint64 `json:"blockNumber"`
	GasUsed         uint64 `json:"gasUsed"`
}

type errorResponse struct {
	Error string `json:"error"`
}

func (s *Server) handleCreateTransfer(w http.ResponseWriter, r *http.Request) {
	if s.transferer == nil {
		s.writeJSON(r.Context(), w, http.StatusServiceUnavailable, errorResponse{
			Error: "transfer service unavailable",
		})
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()

	var body createTransferRequest
	if err := dec.Decode(&body); err != nil {
		s.writeJSON(r.Context(), w, http.StatusBadRequest, errorResponse{
			Error: "invalid JSON request body: " + err.Error(),
		})
		return
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		s.writeJSON(r.Context(), w, http.StatusBadRequest, errorResponse{
			Error: "request body must contain a single JSON object",
		})
		return
	}

	if !common.IsHexAddress(body.From) {
		s.writeJSON(r.Context(), w, http.StatusBadRequest, errorResponse{
			Error: "from must be a valid hex Ethereum address",
		})
		return
	}
	if !common.IsHexAddress(body.To) {
		s.writeJSON(r.Context(), w, http.StatusBadRequest, errorResponse{
			Error: "to must be a valid hex Ethereum address",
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

	res, err := s.transferer.Transfer(ctx, eth.TransferRequest{
		From:  common.HexToAddress(body.From),
		To:    common.HexToAddress(body.To),
		Value: value,
	})
	if err != nil {
		switch {
		case errors.Is(err, eth.ErrUnknownAccount), errors.Is(err, eth.ErrTransactionReverted):
			s.writeJSON(r.Context(), w, http.StatusUnprocessableEntity, errorResponse{
				Error: err.Error(),
			})
		case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
			s.logger.WarnContext(r.Context(), "transfer timed out", "error", err)
			s.writeJSON(r.Context(), w, http.StatusGatewayTimeout, errorResponse{
				Error: "timed out waiting for transaction confirmation",
			})
		default:
			s.logger.ErrorContext(r.Context(), "transfer failed", "error", err)
			s.writeJSON(r.Context(), w, http.StatusBadGateway, errorResponse{
				Error: "blockchain RPC error: " + err.Error(),
			})
		}
		return
	}

	s.writeJSON(r.Context(), w, http.StatusOK, transferResponse{
		TransactionHash: res.TransactionHash.Hex(),
		From:            res.From.Hex(),
		To:              res.To.Hex(),
		Value:           res.Value.String(),
		BlockNumber:     res.BlockNumber,
		GasUsed:         res.GasUsed,
	})
}

func parsePositiveDecimalWei(raw string) (*big.Int, bool) {
	if raw == "" || strings.HasPrefix(raw, "+") || strings.HasPrefix(raw, "-") {
		return nil, false
	}
	for i := range len(raw) {
		if raw[i] < '0' || raw[i] > '9' {
			return nil, false
		}
	}
	val, ok := new(big.Int).SetString(raw, 10)
	if !ok || val.Sign() <= 0 {
		return nil, false
	}
	return val, true
}

func (s *Server) writeJSON(ctx context.Context, w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(payload); err != nil {
		s.logger.ErrorContext(ctx, "failed to encode JSON response", "error", err)
	}
}
