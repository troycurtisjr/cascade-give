package server

import (
	"net/http"

	"github.com/ethereum/go-ethereum/common"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// BuildMatchingTx handles POST /campaigns/{campaignID}/matching-tx (public).
func (s *Server) BuildMatchingTx(w http.ResponseWriter, r *http.Request, rawCampaignID CampaignIDPath) {
	if !s.requireService(w) {
		return
	}
	campaignID, err := parseUUID("campaignID", rawCampaignID)
	if err != nil {
		writeError(w, err)
		return
	}
	var req BuildMatchingTxJSONRequestBody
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

// BuildDonateTx handles POST /campaigns/{campaignID}/donate-tx (public).
func (s *Server) BuildDonateTx(w http.ResponseWriter, r *http.Request, rawCampaignID CampaignIDPath) {
	if !s.requireService(w) {
		return
	}
	campaignID, err := parseUUID("campaignID", rawCampaignID)
	if err != nil {
		writeError(w, err)
		return
	}
	var req BuildDonateTxJSONRequestBody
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

func toBuildTxResponse(txs []domain.UnsignedTx) BuildTxResponse {
	resp := BuildTxResponse{
		Transactions: make([]UnsignedTx, 0, len(txs)),
	}
	for _, tx := range txs {
		resp.Transactions = append(resp.Transactions, UnsignedTx{
			From:        tx.From.Hex(),
			To:          tx.To.Hex(),
			Nonce:       tx.Nonce,
			GasLimit:    tx.GasLimit,
			GasPrice:    bigIntString(tx.GasPrice),
			Value:       bigIntString(tx.Value),
			Data:        common.Bytes2Hex(tx.Data),
			ChainId:     bigIntString(tx.ChainID),
			Description: tx.Description,
		})
	}
	return resp
}
