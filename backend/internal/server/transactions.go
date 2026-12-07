package server

import (
	"net/http"

	"github.com/ethereum/go-ethereum/common"
	"github.com/go-chi/chi/v5"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

type buildTxRequest struct {
	From   string `json:"from"`
	Amount string `json:"amount"`
}

type unsignedTxResponse struct {
	From        string `json:"from"`
	To          string `json:"to"`
	Nonce       uint64 `json:"nonce"`
	GasLimit    uint64 `json:"gas_limit"`
	GasPrice    string `json:"gas_price"`
	Value       string `json:"value"`
	Data        string `json:"data"`
	ChainID     string `json:"chain_id"`
	Description string `json:"description"`
}

type buildTxResponse struct {
	Transactions []unsignedTxResponse `json:"transactions"`
}

// handleBuildMatchingTx handles POST /campaigns/{campaignID}/matching-tx (public).
func (s *Server) handleBuildMatchingTx(w http.ResponseWriter, r *http.Request) {
	if !s.requireService(w) {
		return
	}
	campaignID, err := parseUUID("campaignID", chi.URLParam(r, "campaignID"))
	if err != nil {
		writeError(w, err)
		return
	}
	var req buildTxRequest
	if !decodeStrictJSON(w, r, &req) {
		return
	}
	from, err := parseRequiredAddress("from", req.From)
	if err != nil {
		writeError(w, err)
		return
	}
	amount, err := parsePositiveUint256("amount", req.Amount)
	if err != nil {
		writeError(w, err)
		return
	}
	txs, err := s.svc.BuildMatchingTx(r.Context(), campaignID, from, amount)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toBuildTxResponse(txs))
}

// handleBuildDonateTx handles POST /campaigns/{campaignID}/donate-tx (public).
func (s *Server) handleBuildDonateTx(w http.ResponseWriter, r *http.Request) {
	if !s.requireService(w) {
		return
	}
	campaignID, err := parseUUID("campaignID", chi.URLParam(r, "campaignID"))
	if err != nil {
		writeError(w, err)
		return
	}
	var req buildTxRequest
	if !decodeStrictJSON(w, r, &req) {
		return
	}
	from, err := parseRequiredAddress("from", req.From)
	if err != nil {
		writeError(w, err)
		return
	}
	amount, err := parsePositiveUint256("amount", req.Amount)
	if err != nil {
		writeError(w, err)
		return
	}
	txs, err := s.svc.BuildDonateTx(r.Context(), campaignID, from, amount)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toBuildTxResponse(txs))
}

func toBuildTxResponse(txs []domain.UnsignedTx) buildTxResponse {
	resp := buildTxResponse{
		Transactions: make([]unsignedTxResponse, 0, len(txs)),
	}
	for _, tx := range txs {
		resp.Transactions = append(resp.Transactions, unsignedTxResponse{
			From:        tx.From.Hex(),
			To:          tx.To.Hex(),
			Nonce:       tx.Nonce,
			GasLimit:    tx.GasLimit,
			GasPrice:    bigIntString(tx.GasPrice),
			Value:       bigIntString(tx.Value),
			Data:        common.Bytes2Hex(tx.Data),
			ChainID:     bigIntString(tx.ChainID),
			Description: tx.Description,
		})
	}
	return resp
}
