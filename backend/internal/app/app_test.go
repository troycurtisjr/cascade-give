package app_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/troycurtisjr/cascade-give/internal/app"
	"github.com/troycurtisjr/cascade-give/internal/contracts"
	"github.com/troycurtisjr/cascade-give/internal/domain"
	"github.com/troycurtisjr/cascade-give/internal/eth"
)

var (
	big100 = big.NewInt(100)
	big50  = big.NewInt(50)

	orgAddr   = common.HexToAddress("0x3333333333333333333333333333333333333333")
	tokenAddr = common.HexToAddress("0x4444444444444444444444444444444444444444")
	campAddr  = common.HexToAddress("0x5555555555555555555555555555555555555555")
	nftAddr   = common.HexToAddress("0x6666666666666666666666666666666666666666")
	fromAddr  = common.HexToAddress("0x7777777777777777777777777777777777777777")
)

// mockStore is an in-memory domain.Store implementation for unit tests.
type mockStore struct {
	mu          sync.Mutex
	orgs        map[string]*domain.Organization
	byTokenHash map[string]*domain.Organization
	campaigns   map[string]*domain.Campaign
	nfts        map[string][]domain.ImpactNFT
}

func newMockStore() *mockStore {
	return &mockStore{
		orgs:        make(map[string]*domain.Organization),
		byTokenHash: make(map[string]*domain.Organization),
		campaigns:   make(map[string]*domain.Campaign),
		nfts:        make(map[string][]domain.ImpactNFT),
	}
}

func (m *mockStore) CreateOrganization(ctx context.Context, org *domain.Organization) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if org.ID == "" {
		org.ID = "org-1"
	}
	if org.CreatedAt.IsZero() {
		org.CreatedAt = time.Now().UTC()
	}
	m.orgs[org.ID] = org
	m.byTokenHash[org.APITokenHash] = org
	return nil
}

func (m *mockStore) GetOrganization(ctx context.Context, id string) (*domain.Organization, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	org, ok := m.orgs[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return org, nil
}

func (m *mockStore) GetOrganizationByTokenHash(ctx context.Context, tokenHash string) (*domain.Organization, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	org, ok := m.byTokenHash[tokenHash]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return org, nil
}

func (m *mockStore) ListOrganizations(ctx context.Context, query string) ([]domain.Organization, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.Organization, 0, len(m.orgs))
	for _, org := range m.orgs {
		out = append(out, *org)
	}
	return out, nil
}

func (m *mockStore) CreateCampaign(ctx context.Context, campaign *domain.Campaign) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if campaign.ID == "" {
		campaign.ID = "campaign-1"
	}
	if campaign.Status == "" {
		campaign.Status = domain.CampaignStatusInProgress
	}
	if campaign.CreatedAt.IsZero() {
		campaign.CreatedAt = time.Now().UTC()
	}
	m.campaigns[campaign.ID] = campaign
	return nil
}

func (m *mockStore) GetCampaign(ctx context.Context, id string) (*domain.Campaign, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.campaigns[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return c, nil
}

func (m *mockStore) ListCampaigns(ctx context.Context, filter domain.CampaignFilter) ([]domain.Campaign, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.Campaign, 0, len(m.campaigns))
	for _, c := range m.campaigns {
		if filter.OrgID != "" && c.OrgID != filter.OrgID {
			continue
		}
		if filter.Status != "" && c.Status != filter.Status {
			continue
		}
		out = append(out, *c)
	}
	return out, nil
}

func (m *mockStore) ListActiveOrScanPendingCampaigns(ctx context.Context) ([]domain.Campaign, error) {
	return m.ListCampaigns(ctx, domain.CampaignFilter{})
}

func (m *mockStore) UpdateCampaignScanCursor(ctx context.Context, campaignID string, lastScannedBlock uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.campaigns[campaignID]
	if !ok {
		return domain.ErrNotFound
	}
	c.LastScannedBlock = lastScannedBlock
	return nil
}

func (m *mockStore) MarkCampaignEnded(ctx context.Context, campaignID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.campaigns[campaignID]
	if !ok {
		return domain.ErrNotFound
	}
	c.Status = domain.CampaignStatusEnded
	return nil
}

func (m *mockStore) RecordDonation(ctx context.Context, donation domain.Donation) error { return nil }
func (m *mockStore) RecordNewMatchingDonor(ctx context.Context, matchingDonor domain.MatchingDonor) error {
	return nil
}
func (m *mockStore) RecordMatchingSettlement(ctx context.Context, campaignID string, donorAddress common.Address, matchedAmount, refundedAmount *big.Int) error {
	return nil
}
func (m *mockStore) ListDonationsByCampaign(ctx context.Context, campaignID string) ([]domain.Donation, error) {
	return nil, nil
}
func (m *mockStore) ListMatchingDonorsByCampaign(ctx context.Context, campaignID string) ([]domain.MatchingDonor, error) {
	return nil, nil
}
func (m *mockStore) ListUnsettledMatchingDonors(ctx context.Context, campaignID string) ([]domain.MatchingDonor, error) {
	return nil, nil
}
func (m *mockStore) ListDonorImpactSummaries(ctx context.Context, campaignID string) ([]domain.DonorImpactSummary, error) {
	return nil, nil
}
func (m *mockStore) RecordImpactNFT(ctx context.Context, nft domain.ImpactNFT) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.nfts[nft.CampaignID] = append(m.nfts[nft.CampaignID], nft)
	return nil
}
func (m *mockStore) ListImpactNFTsByCampaign(ctx context.Context, campaignID string) ([]domain.ImpactNFT, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.ImpactNFT, 0, len(m.nfts[campaignID]))
	out = append(out, m.nfts[campaignID]...)
	return out, nil
}
func (m *mockStore) MarkImpactNFTBurned(ctx context.Context, campaignID string, tokenID *big.Int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.nfts[campaignID] {
		if m.nfts[campaignID][i].TokenID.Cmp(tokenID) == 0 {
			m.nfts[campaignID][i].Burned = true
			return nil
		}
	}
	return domain.ErrNotFound
}

// mockRPCCaller simulates an Ethereum JSON-RPC endpoint for testing.
type mockRPCCaller struct {
	mu      sync.Mutex
	calls   []recordedCall
	handler func(ctx context.Context, method string, args []any) (any, error)
}

type recordedCall struct {
	Method string
	Args   []any
}

func newMockRPCCaller(handler func(ctx context.Context, method string, args []any) (any, error)) *mockRPCCaller {
	return &mockRPCCaller{handler: handler}
}

func (m *mockRPCCaller) CallContext(ctx context.Context, result any, method string, args ...any) error {
	m.mu.Lock()
	m.calls = append(m.calls, recordedCall{Method: method, Args: args})
	m.mu.Unlock()

	if err := ctx.Err(); err != nil {
		return err
	}

	resp, err := m.handler(ctx, method, args)
	if err != nil {
		return err
	}
	if result == nil {
		return nil
	}

	raw, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("marshal mock response for %s: %w", method, err)
	}
	if err := json.Unmarshal(raw, result); err != nil {
		return fmt.Errorf("unmarshal mock response for %s (%s): %w", method, string(raw), err)
	}
	return nil
}

func (m *mockRPCCaller) Calls() []recordedCall {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]recordedCall, len(m.calls))
	copy(out, m.calls)
	return out
}

func newService(t *testing.T, store domain.Store, rpc eth.RPCCaller) *app.Service {
	t.Helper()
	return app.New(store, contracts.NewCodec(), rpc)
}

func mustOrg(t *testing.T) *domain.Organization {
	t.Helper()
	addr, key, err := eth.GenerateAccount()
	if err != nil {
		t.Fatalf("generate account: %v", err)
	}
	return &domain.Organization{
		ID:            "org-1",
		Name:          "Test Org",
		Mission:       "Testing",
		WalletAddress: addr,
		PrivateKeyHex: key,
	}
}

func mustCampaign(t *testing.T, store *mockStore, status domain.CampaignStatus, endTime time.Time) *domain.Campaign {
	t.Helper()
	c := &domain.Campaign{
		ID:                 "campaign-1",
		OrgID:              "org-1",
		Name:               "Test Campaign",
		Description:        "A test campaign",
		TokenAddress:       tokenAddr,
		BeneficiaryAddress: fromAddr,
		ContractAddress:    campAddr,
		NFTContractAddress: nftAddr,
		EndTime:            endTime,
		Status:             status,
		SeedBlock:          42,
		LastScannedBlock:   41,
	}
	if err := store.CreateCampaign(context.Background(), c); err != nil {
		t.Fatalf("create campaign: %v", err)
	}
	return c
}

func TestCreateOrganization(t *testing.T) {
	ctx := context.Background()
	store := newMockStore()
	svc := newService(t, store, nil)

	input := domain.CreateOrganizationInput{Name: "Acme", Mission: "Help people"}
	res, err := svc.CreateOrganization(ctx, input)
	if err != nil {
		t.Fatalf("CreateOrganization: %v", err)
	}
	if res == nil || res.APIToken == "" {
		t.Fatal("expected plaintext API token")
	}
	if res.Organization.ID == "" {
		t.Fatal("expected organization ID to be set")
	}
	if res.Organization.WalletAddress == (common.Address{}) {
		t.Fatal("expected wallet address to be set")
	}
	if res.Organization.PrivateKeyHex == "" {
		t.Fatal("expected private key to be set")
	}
	if res.Organization.APITokenHash == "" {
		t.Fatal("expected token hash to be set")
	}

	// Verify token hash matches SHA-256 of the returned token.
	sum := sha256.Sum256([]byte(res.APIToken))
	if hex.EncodeToString(sum[:]) != res.Organization.APITokenHash {
		t.Fatal("token hash does not match SHA-256 of returned token")
	}

	// Verify lookup by token hash works.
	org, err := svc.AuthenticateOrganization(ctx, res.APIToken)
	if err != nil {
		t.Fatalf("AuthenticateOrganization: %v", err)
	}
	if org.ID != res.Organization.ID {
		t.Fatal("authenticated org ID mismatch")
	}

	// Unknown token must not authenticate.
	if _, err := svc.AuthenticateOrganization(ctx, "deadbeef"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for unknown token, got %v", err)
	}
}

func TestCreateOrganizationValidation(t *testing.T) {
	ctx := context.Background()
	store := newMockStore()
	svc := newService(t, store, nil)

	if _, err := svc.CreateOrganization(ctx, domain.CreateOrganizationInput{}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("expected ErrValidation for empty input, got %v", err)
	}
	if _, err := svc.CreateOrganization(ctx, domain.CreateOrganizationInput{Name: "Acme"}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("expected ErrValidation for missing mission, got %v", err)
	}
}

func TestGetSetCampaigns(t *testing.T) {
	ctx := context.Background()
	store := newMockStore()
	svc := newService(t, store, nil)

	org := mustOrg(t)
	if err := store.CreateOrganization(ctx, org); err != nil {
		t.Fatalf("create org: %v", err)
	}

	endTime := time.Now().Add(24 * time.Hour)
	camp := mustCampaign(t, store, domain.CampaignStatusInProgress, endTime)

	got, err := svc.GetCampaign(ctx, camp.ID)
	if err != nil {
		t.Fatalf("GetCampaign: %v", err)
	}
	if got.ID != camp.ID || got.ContractAddress != campAddr {
		t.Fatal("campaign mismatch")
	}

	list, err := svc.ListCampaigns(ctx, domain.CampaignFilter{OrgID: org.ID})
	if err != nil {
		t.Fatalf("ListCampaigns: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("expected 1 campaign, got %d", len(list))
	}
}

func TestBuildMatchingTxValidation(t *testing.T) {
	ctx := context.Background()
	store := newMockStore()
	svc := newService(t, store, nil)

	// Unknown campaign.
	if _, err := svc.BuildMatchingTx(ctx, "nope", fromAddr, big100); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for unknown campaign, got %v", err)
	}

	endTime := time.Now().Add(24 * time.Hour)
	mustCampaign(t, store, domain.CampaignStatusInProgress, endTime)

	// Zero amount.
	if _, err := svc.BuildMatchingTx(ctx, "campaign-1", fromAddr, big.NewInt(0)); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("expected ErrValidation for zero amount, got %v", err)
	}

	// Zero address.
	if _, err := svc.BuildMatchingTx(ctx, "campaign-1", common.Address{}, big100); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("expected ErrValidation for zero from address, got %v", err)
	}
}

func TestBuildDonateTxValidation(t *testing.T) {
	ctx := context.Background()
	store := newMockStore()
	svc := newService(t, store, nil)

	if _, err := svc.BuildDonateTx(ctx, "nope", fromAddr, big100); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound for unknown campaign, got %v", err)
	}

	endTime := time.Now().Add(24 * time.Hour)
	mustCampaign(t, store, domain.CampaignStatusInProgress, endTime)

	if _, err := svc.BuildDonateTx(ctx, "campaign-1", fromAddr, big.NewInt(0)); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("expected ErrValidation for zero amount, got %v", err)
	}
}

func TestBuildTxCampaignEnded(t *testing.T) {
	ctx := context.Background()
	store := newMockStore()
	svc := newService(t, store, nil)

	past := time.Now().Add(-24 * time.Hour)
	mustCampaign(t, store, domain.CampaignStatusEnded, past)

	if _, err := svc.BuildMatchingTx(ctx, "campaign-1", fromAddr, big100); !errors.Is(err, domain.ErrCampaignEnded) {
		t.Fatalf("expected ErrCampaignEnded for ended campaign, got %v", err)
	}
	if _, err := svc.BuildDonateTx(ctx, "campaign-1", fromAddr, big100); !errors.Is(err, domain.ErrCampaignEnded) {
		t.Fatalf("expected ErrCampaignEnded for ended campaign, got %v", err)
	}

	// In-progress but past endTime.
	endTime := time.Now().Add(-time.Hour)
	mustCampaign(t, store, domain.CampaignStatusInProgress, endTime)

	if _, err := svc.BuildMatchingTx(ctx, "campaign-1", fromAddr, big100); !errors.Is(err, domain.ErrCampaignEnded) {
		t.Fatalf("expected ErrCampaignEnded for past endTime campaign, got %v", err)
	}
}

func TestBuildMatchingTxHappyPath(t *testing.T) {
	ctx := context.Background()
	store := newMockStore()
	endTime := time.Now().Add(24 * time.Hour)
	camp := mustCampaign(t, store, domain.CampaignStatusInProgress, endTime)

	rpc := newMockRPCCaller(func(_ context.Context, method string, args []any) (any, error) {
		switch method {
		case "eth_chainId":
			return "0x539", nil // 1337
		case "eth_getCode":
			addr := args[0].(common.Address)
			if addr == tokenAddr || addr == campAddr {
				return "0x6080604052", nil
			}
			return "0x", nil
		case "eth_getTransactionCount":
			return hexutil.Uint64(7), nil
		case "eth_call":
			callArg := args[0].(map[string]any)
			dataRaw := callArg["data"]
			var data string
			switch d := dataRaw.(type) {
			case string:
				data = d
			case hexutil.Bytes:
				data = hex.EncodeToString(d)
			default:
				return nil, fmt.Errorf("unexpected data type %T", dataRaw)
			}
			// allowance(from, camp) selector dd62ed3e
			if strings.HasPrefix(data, "dd62ed3e") {
				return "0x0000000000000000000000000000000000000000000000000000000000000064", nil // 100
			}
			return "0x", nil
		case "eth_estimateGas":
			return hexutil.Uint64(150000), nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	})
	svc := newService(t, store, rpc)

	txs, err := svc.BuildMatchingTx(ctx, camp.ID, fromAddr, big100)
	if err != nil {
		t.Fatalf("BuildMatchingTx: %v", err)
	}
	if len(txs) != 1 {
		t.Fatalf("expected 1 tx (sufficient allowance), got %d", len(txs))
	}
	if txs[0].To != campAddr {
		t.Fatalf("expected call to campaign, got %s", txs[0].To.Hex())
	}
	if txs[0].Nonce != 7 {
		t.Fatalf("expected nonce 7, got %d", txs[0].Nonce)
	}
}

func TestBuildMatchingTxInsufficientAllowance(t *testing.T) {
	ctx := context.Background()
	store := newMockStore()
	endTime := time.Now().Add(24 * time.Hour)
	camp := mustCampaign(t, store, domain.CampaignStatusInProgress, endTime)

	rpc := newMockRPCCaller(func(_ context.Context, method string, args []any) (any, error) {
		switch method {
		case "eth_chainId":
			return "0x539", nil
		case "eth_getCode":
			return "0x6080604052", nil
		case "eth_getTransactionCount":
			return hexutil.Uint64(3), nil
		case "eth_call":
			callArg := args[0].(map[string]any)
			dataRaw := callArg["data"]
			var data string
			switch d := dataRaw.(type) {
			case string:
				data = d
			case hexutil.Bytes:
				data = hex.EncodeToString(d)
			default:
				return nil, fmt.Errorf("unexpected data type %T", dataRaw)
			}
			if strings.HasPrefix(data, "dd62ed3e") {
				return "0x0000000000000000000000000000000000000000000000000000000000000014", nil // 20 < 100
			}
			return "0x", nil
		case "eth_estimateGas":
			return hexutil.Uint64(100000), nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	})
	svc := newService(t, store, rpc)

	txs, err := svc.BuildMatchingTx(ctx, camp.ID, fromAddr, big100)
	if err != nil {
		t.Fatalf("BuildMatchingTx: %v", err)
	}
	if len(txs) != 2 {
		t.Fatalf("expected 2 txs (approve + call) for insufficient allowance, got %d", len(txs))
	}
	if txs[0].To != tokenAddr {
		t.Fatalf("expected approve to token, got %s", txs[0].To.Hex())
	}
	if txs[1].To != campAddr {
		t.Fatalf("expected call to campaign, got %s", txs[1].To.Hex())
	}
	if txs[0].Nonce != 3 || txs[1].Nonce != 4 {
		t.Fatalf("expected sequential nonces 3,4, got %d,%d", txs[0].Nonce, txs[1].Nonce)
	}
}

func TestBuildDonateTxHappyPath(t *testing.T) {
	ctx := context.Background()
	store := newMockStore()
	endTime := time.Now().Add(24 * time.Hour)
	camp := mustCampaign(t, store, domain.CampaignStatusInProgress, endTime)

	rpc := newMockRPCCaller(func(_ context.Context, method string, args []any) (any, error) {
		switch method {
		case "eth_chainId":
			return "0x539", nil
		case "eth_getCode":
			return "0x6080604052", nil
		case "eth_getTransactionCount":
			return hexutil.Uint64(1), nil
		case "eth_call":
			return "0x0000000000000000000000000000000000000000000000000000000000000064", nil // sufficient allowance
		case "eth_estimateGas":
			return hexutil.Uint64(200000), nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	})
	svc := newService(t, store, rpc)

	txs, err := svc.BuildDonateTx(ctx, camp.ID, fromAddr, big100)
	if err != nil {
		t.Fatalf("BuildDonateTx: %v", err)
	}
	if len(txs) != 1 {
		t.Fatalf("expected 1 tx, got %d", len(txs))
	}
	if txs[0].Data == nil || len(txs[0].Data) == 0 {
		t.Fatal("expected non-empty call data")
	}
}
