package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/troycurtisjr/cascade-give/internal/eth"
	"github.com/troycurtisjr/cascade-give/internal/server"
)

type mockTransferer struct {
	fn func(ctx context.Context, req eth.TransferRequest) (*eth.TransferResult, error)
}

func (m *mockTransferer) Transfer(ctx context.Context, req eth.TransferRequest) (*eth.TransferResult, error) {
	return m.fn(ctx, req)
}

func TestCreateTransfer(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	const (
		validFrom = "0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266"
		validTo   = "0x70997970C51812dc3A010C7d01b50e0d17dc79C8"
	)

	t.Run("200 OK on valid transfer", func(t *testing.T) {
		txHash := common.HexToHash("0xabcdef0123456789abcdef0123456789abcdef0123456789abcdef0123456789")
		srv := server.New(logger, &mockTransferer{
			fn: func(ctx context.Context, req eth.TransferRequest) (*eth.TransferResult, error) {
				if req.From != common.HexToAddress(validFrom) {
					t.Errorf("unexpected From: %s", req.From.Hex())
				}
				if req.To != common.HexToAddress(validTo) {
					t.Errorf("unexpected To: %s", req.To.Hex())
				}
				if req.Value.String() != "1000000000000000000" {
					t.Errorf("unexpected Value: %s", req.Value.String())
				}
				return &eth.TransferResult{
					TransactionHash: txHash,
					From:            req.From,
					To:              req.To,
					Value:           new(big.Int).Set(req.Value),
					BlockNumber:     15,
					GasUsed:         21000,
				}, nil
			},
		})

		payload := fmt.Sprintf(`{"from":%q,"to":%q,"value":"1000000000000000000"}`, validFrom, validTo)
		req := httptest.NewRequest(http.MethodPost, "/transfers", strings.NewReader(payload))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
		}

		var got struct {
			TransactionHash string `json:"transactionHash"`
			From            string `json:"from"`
			To              string `json:"to"`
			Value           string `json:"value"`
			BlockNumber     uint64 `json:"blockNumber"`
			GasUsed         uint64 `json:"gasUsed"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		if got.TransactionHash != txHash.Hex() {
			t.Errorf("expected txHash %s, got %s", txHash.Hex(), got.TransactionHash)
		}
		if got.From != validFrom || got.To != validTo {
			t.Errorf("unexpected addresses in response: %+v", got)
		}
		if got.Value != "1000000000000000000" || got.BlockNumber != 15 || got.GasUsed != 21000 {
			t.Errorf("unexpected transfer metadata: %+v", got)
		}
	})

	t.Run("400 Bad Request validation errors", func(t *testing.T) {
		srv := server.New(logger, &mockTransferer{
			fn: func(ctx context.Context, req eth.TransferRequest) (*eth.TransferResult, error) {
				t.Fatal("Transfer should not be called on invalid input")
				return nil, nil
			},
		})

		cases := []struct {
			name string
			body string
		}{
			{"malformed JSON", `{"from":`},
			{"unknown field", fmt.Sprintf(`{"from":%q,"to":%q,"value":"100","extra":1}`, validFrom, validTo)},
			{"trailing JSON", fmt.Sprintf(`{"from":%q,"to":%q,"value":"100"}{}`, validFrom, validTo)},
			{"invalid from address", fmt.Sprintf(`{"from":"not-an-addr","to":%q,"value":"100"}`, validTo)},
			{"invalid to address", fmt.Sprintf(`{"from":%q,"to":"0x1234","value":"100"}`, validFrom)},
			{"zero value", fmt.Sprintf(`{"from":%q,"to":%q,"value":"0"}`, validFrom, validTo)},
			{"negative value", fmt.Sprintf(`{"from":%q,"to":%q,"value":"-50"}`, validFrom, validTo)},
			{"hex value rejected", fmt.Sprintf(`{"from":%q,"to":%q,"value":"0x10"}`, validFrom, validTo)},
			{"decimal value rejected", fmt.Sprintf(`{"from":%q,"to":%q,"value":"1.5"}`, validFrom, validTo)},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "/transfers", bytes.NewBufferString(tc.body))
				rec := httptest.NewRecorder()
				srv.Handler().ServeHTTP(rec, req)
				if rec.Code != http.StatusBadRequest {
					t.Errorf("expected 400 Bad Request, got %d (%s)", rec.Code, rec.Body.String())
				}
			})
		}
	})

	t.Run("422 Unprocessable Entity on unknown source account", func(t *testing.T) {
		srv := server.New(logger, &mockTransferer{
			fn: func(ctx context.Context, req eth.TransferRequest) (*eth.TransferResult, error) {
				return nil, fmt.Errorf("%w: %s", eth.ErrUnknownAccount, req.From.Hex())
			},
		})

		payload := fmt.Sprintf(`{"from":%q,"to":%q,"value":"100"}`, "0x000000000000000000000000000000000000dEaD", validTo)
		req := httptest.NewRequest(http.MethodPost, "/transfers", strings.NewReader(payload))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("504 Gateway Timeout on context deadline exceeded", func(t *testing.T) {
		srv := server.New(logger, &mockTransferer{
			fn: func(ctx context.Context, req eth.TransferRequest) (*eth.TransferResult, error) {
				return nil, context.DeadlineExceeded
			},
		})

		payload := fmt.Sprintf(`{"from":%q,"to":%q,"value":"100"}`, validFrom, validTo)
		req := httptest.NewRequest(http.MethodPost, "/transfers", strings.NewReader(payload))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusGatewayTimeout {
			t.Fatalf("expected 504, got %d: %s", rec.Code, rec.Body.String())
		}
	})

	t.Run("502 Bad Gateway on upstream RPC error", func(t *testing.T) {
		srv := server.New(logger, &mockTransferer{
			fn: func(ctx context.Context, req eth.TransferRequest) (*eth.TransferResult, error) {
				return nil, errors.New("connection refused")
			},
		})

		payload := fmt.Sprintf(`{"from":%q,"to":%q,"value":"100"}`, validFrom, validTo)
		req := httptest.NewRequest(http.MethodPost, "/transfers", strings.NewReader(payload))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusBadGateway {
			t.Fatalf("expected 502, got %d: %s", rec.Code, rec.Body.String())
		}
	})
}
