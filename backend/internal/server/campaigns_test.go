package server_test

import (
	"context"
	"encoding/json"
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

type mockCampaignManager struct {
	deployFn func(ctx context.Context, req eth.DeployCampaignRequest) (*eth.DeployCampaignResult, error)
	donateFn func(ctx context.Context, req eth.DonateCampaignRequest) (*eth.DonateCampaignResult, error)
	endFn    func(ctx context.Context, req eth.EndCampaignRequest) (*eth.EndCampaignResult, error)
	getFn    func(ctx context.Context, campaign common.Address) (*eth.CampaignStatus, error)
}

func (m *mockCampaignManager) DeployCampaign(ctx context.Context, req eth.DeployCampaignRequest) (*eth.DeployCampaignResult, error) {
	return m.deployFn(ctx, req)
}

func (m *mockCampaignManager) DonateToCampaign(ctx context.Context, req eth.DonateCampaignRequest) (*eth.DonateCampaignResult, error) {
	return m.donateFn(ctx, req)
}

func (m *mockCampaignManager) EndCampaign(ctx context.Context, req eth.EndCampaignRequest) (*eth.EndCampaignResult, error) {
	return m.endFn(ctx, req)
}

func (m *mockCampaignManager) GetCampaign(ctx context.Context, campaign common.Address) (*eth.CampaignStatus, error) {
	return m.getFn(ctx, campaign)
}

func TestCampaignEndpoints(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	const (
		creatorAddr  = "0xf39Fd6e51aad88F6F4ce6aB8827279cffFb92266"
		destAddr     = "0x70997970C51812dc3A010C7d01b50e0d17dc79C8"
		donorAddr    = "0x3C44CdDdB6a900fa2b585dd299e03d12FA4293BC"
		campaignAddr = "0x5FbDB2315678afecb367f032d93F642f64180aa3"
	)

	txHash := common.HexToHash("0x1111111111111111111111111111111111111111111111111111111111111111")

	t.Run("POST /campaigns returns 201 Created", func(t *testing.T) {
		srv := server.New(logger, nil, server.WithCampaignManager(&mockCampaignManager{
			deployFn: func(ctx context.Context, req eth.DeployCampaignRequest) (*eth.DeployCampaignResult, error) {
				if req.From != common.HexToAddress(creatorAddr) || req.Destination != common.HexToAddress(destAddr) || req.DurationSeconds != 3600 {
					t.Fatalf("unexpected DeployCampaignRequest: %+v", req)
				}
				return &eth.DeployCampaignResult{
					ContractAddress: common.HexToAddress(campaignAddr),
					TransactionHash: txHash,
					Creator:         req.From,
					Destination:     req.Destination,
					DurationSeconds: req.DurationSeconds,
					BlockNumber:     5,
					GasUsed:         300_000,
				}, nil
			},
		}))

		body := fmt.Sprintf(`{"from":%q,"destination":%q,"durationSeconds":3600}`, creatorAddr, destAddr)
		req := httptest.NewRequest(http.MethodPost, "/campaigns", strings.NewReader(body))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)

		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201 Created, got %d: %s", rec.Code, rec.Body.String())
		}

		var got struct {
			ContractAddress string `json:"contractAddress"`
			DurationSeconds uint64 `json:"durationSeconds"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if got.ContractAddress != campaignAddr || got.DurationSeconds != 3600 {
			t.Errorf("unexpected response: %+v", got)
		}
	})

	t.Run("POST /campaigns returns 400 on invalid inputs", func(t *testing.T) {
		srv := server.New(logger, nil, server.WithCampaignManager(&mockCampaignManager{}))

		cases := []struct {
			name string
			body string
		}{
			{"zero destination", fmt.Sprintf(`{"from":%q,"destination":"0x0000000000000000000000000000000000000000","durationSeconds":60}`, creatorAddr)},
			{"zero duration", fmt.Sprintf(`{"from":%q,"destination":%q,"durationSeconds":0}`, creatorAddr, destAddr)},
			{"invalid from", fmt.Sprintf(`{"from":"bad","destination":%q,"durationSeconds":60}`, destAddr)},
			{"unknown field", fmt.Sprintf(`{"from":%q,"destination":%q,"durationSeconds":60,"extra":true}`, creatorAddr, destAddr)},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				req := httptest.NewRequest(http.MethodPost, "/campaigns", strings.NewReader(tc.body))
				rec := httptest.NewRecorder()
				srv.Handler().ServeHTTP(rec, req)
				if rec.Code != http.StatusBadRequest {
					t.Errorf("expected 400, got %d (%s)", rec.Code, rec.Body.String())
				}
			})
		}
	})

	t.Run("GET /campaigns/{address} returns 200 OK and 404 when contract missing", func(t *testing.T) {
		srv := server.New(logger, nil, server.WithCampaignManager(&mockCampaignManager{
			getFn: func(ctx context.Context, campaign common.Address) (*eth.CampaignStatus, error) {
				if campaign == common.HexToAddress(campaignAddr) {
					return &eth.CampaignStatus{
						ContractAddress: campaign,
						Creator:         common.HexToAddress(creatorAddr),
						Destination:     common.HexToAddress(destAddr),
						Deadline:        1_700_003_600,
						Balance:         big.NewInt(5_000),
						Ended:           false,
					}, nil
				}
				return nil, fmt.Errorf("%w: %s", eth.ErrContractNotFound, campaign.Hex())
			},
		}))

		req := httptest.NewRequest(http.MethodGet, "/campaigns/"+campaignAddr, nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
		}

		missingReq := httptest.NewRequest(http.MethodGet, "/campaigns/"+destAddr, nil)
		missingRec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(missingRec, missingReq)
		if missingRec.Code != http.StatusNotFound {
			t.Fatalf("expected 404 Not Found, got %d: %s", missingRec.Code, missingRec.Body.String())
		}
	})

	t.Run("POST /campaigns/{address}/donate handles success and expired revert", func(t *testing.T) {
		revertMode := false
		srv := server.New(logger, nil, server.WithCampaignManager(&mockCampaignManager{
			donateFn: func(ctx context.Context, req eth.DonateCampaignRequest) (*eth.DonateCampaignResult, error) {
				if revertMode {
					return nil, fmt.Errorf("%w: CampaignExpired", eth.ErrExecutionReverted)
				}
				return &eth.DonateCampaignResult{
					TransactionHash: txHash,
					Campaign:        req.Campaign,
					From:            req.From,
					Value:           req.Value,
					BlockNumber:     8,
					GasUsed:         45_000,
				}, nil
			},
		}))

		body := fmt.Sprintf(`{"from":%q,"value":"1000000000000000000"}`, donorAddr)
		req := httptest.NewRequest(http.MethodPost, "/campaigns/"+campaignAddr+"/donate", strings.NewReader(body))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
		}

		revertMode = true
		req2 := httptest.NewRequest(http.MethodPost, "/campaigns/"+campaignAddr+"/donate", strings.NewReader(body))
		rec2 := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec2, req2)
		if rec2.Code != http.StatusUnprocessableEntity {
			t.Fatalf("expected 422 Unprocessable Entity on revert, got %d: %s", rec2.Code, rec2.Body.String())
		}
	})

	t.Run("POST /campaigns/{address}/end returns 200 OK with transferred payout", func(t *testing.T) {
		srv := server.New(logger, nil, server.WithCampaignManager(&mockCampaignManager{
			endFn: func(ctx context.Context, req eth.EndCampaignRequest) (*eth.EndCampaignResult, error) {
				return &eth.EndCampaignResult{
					TransactionHash:   txHash,
					Campaign:          req.Campaign,
					From:              req.From,
					Destination:       common.HexToAddress(destAddr),
					AmountTransferred: big.NewInt(2_500_000_000_000_000_000),
					BlockNumber:       12,
					GasUsed:           38_000,
				}, nil
			},
		}))

		body := fmt.Sprintf(`{"from":%q}`, creatorAddr)
		req := httptest.NewRequest(http.MethodPost, "/campaigns/"+campaignAddr+"/end", strings.NewReader(body))
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK, got %d: %s", rec.Code, rec.Body.String())
		}

		var got struct {
			Destination       string `json:"destination"`
			AmountTransferred string `json:"amountTransferred"`
		}
		if err := json.NewDecoder(rec.Body).Decode(&got); err != nil {
			t.Fatalf("decode: %v", err)
		}
		if got.Destination != destAddr || got.AmountTransferred != "2500000000000000000" {
			t.Errorf("unexpected end response: %+v", got)
		}
	})

	t.Run("returns 503 when campaign manager is unavailable", func(t *testing.T) {
		srv := server.New(logger, nil)
		req := httptest.NewRequest(http.MethodGet, "/campaigns/"+campaignAddr, nil)
		rec := httptest.NewRecorder()
		srv.Handler().ServeHTTP(rec, req)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("expected 503, got %d", rec.Code)
		}
	})
}
