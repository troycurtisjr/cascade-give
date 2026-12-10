package monitor_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"

	"github.com/troycurtisjr/cascade-give/internal/domain"
	"github.com/troycurtisjr/cascade-give/internal/eth"
	"github.com/troycurtisjr/cascade-give/internal/monitor"
)

// ---------------- mocks ----------------

type mockStore struct {
	mu             sync.Mutex
	campaigns      map[string]*domain.Campaign
	donations      map[string][]domain.Donation
	matchingDonors map[string][]domain.MatchingDonor
	unsettled      map[string][]domain.MatchingDonor
	impactNFTs     map[string][]domain.ImpactNFT
	scanCursor     map[string]uint64
	ended          map[string]bool
	recordedSettle map[string][]domain.MatchingDonor
	organizations  map[string]*domain.Organization
	settleFail     bool
	mintFail       bool
	mintFailAfter  int
	mintCallCount  int
}

func newMockStore() *mockStore {
	return &mockStore{
		campaigns:      make(map[string]*domain.Campaign),
		donations:      make(map[string][]domain.Donation),
		matchingDonors: make(map[string][]domain.MatchingDonor),
		unsettled:      make(map[string][]domain.MatchingDonor),
		impactNFTs:     make(map[string][]domain.ImpactNFT),
		scanCursor:     make(map[string]uint64),
		ended:          make(map[string]bool),
		recordedSettle: make(map[string][]domain.MatchingDonor),
		organizations:  make(map[string]*domain.Organization),
	}
}

func (m *mockStore) CreateOrganization(ctx context.Context, org *domain.Organization) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.organizations[org.ID] = org
	return nil
}
func (m *mockStore) GetOrganization(ctx context.Context, id string) (*domain.Organization, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	org, ok := m.organizations[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return org, nil
}
func (m *mockStore) GetOrganizationByTokenHash(ctx context.Context, tokenHash string) (*domain.Organization, error) {
	return nil, domain.ErrNotFound
}
func (m *mockStore) ListOrganizations(ctx context.Context, query string) ([]domain.Organization, error) {
	return nil, nil
}
func (m *mockStore) CreateCampaign(ctx context.Context, campaign *domain.Campaign) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.campaigns[campaign.ID] = campaign
	m.scanCursor[campaign.ID] = campaign.SeedBlock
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
	return nil, nil
}
func (m *mockStore) ListActiveOrScanPendingCampaigns(ctx context.Context) ([]domain.Campaign, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]domain.Campaign, 0, len(m.campaigns))
	for _, c := range m.campaigns {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
func (m *mockStore) UpdateCampaignScanCursor(ctx context.Context, campaignID string, lastScannedBlock uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.scanCursor[campaignID] = lastScannedBlock
	if c, ok := m.campaigns[campaignID]; ok {
		c.LastScannedBlock = lastScannedBlock
	}
	return nil
}
func (m *mockStore) MarkCampaignEnded(ctx context.Context, campaignID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ended[campaignID] = true
	return nil
}
func (m *mockStore) RecordDonation(ctx context.Context, donation domain.Donation) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.donations[donation.CampaignID] = append(m.donations[donation.CampaignID], donation)
	return nil
}
func (m *mockStore) RecordNewMatchingDonor(ctx context.Context, matchingDonor domain.MatchingDonor) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.matchingDonors[matchingDonor.CampaignID] = append(m.matchingDonors[matchingDonor.CampaignID], matchingDonor)
	m.unsettled[matchingDonor.CampaignID] = append(m.unsettled[matchingDonor.CampaignID], matchingDonor)
	return nil
}
func (m *mockStore) RecordMatchingSettlement(ctx context.Context, campaignID string, donorAddress common.Address, matchedAmount, refundedAmount *big.Int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.settleFail {
		return errors.New("simulated settlement DB failure")
	}
	m.recordedSettle[campaignID] = append(m.recordedSettle[campaignID], domain.MatchingDonor{DonorAddress: donorAddress})
	remaining := m.unsettled[campaignID][:0]
	for _, md := range m.unsettled[campaignID] {
		if md.DonorAddress != donorAddress {
			remaining = append(remaining, md)
		}
	}
	m.unsettled[campaignID] = remaining
	return nil
}
func (m *mockStore) ListDonationsByCampaign(ctx context.Context, campaignID string) ([]domain.Donation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]domain.Donation{}, m.donations[campaignID]...), nil
}
func (m *mockStore) ListMatchingDonorsByCampaign(ctx context.Context, campaignID string) ([]domain.MatchingDonor, error) {
	return nil, nil
}
func (m *mockStore) ListUnsettledMatchingDonors(ctx context.Context, campaignID string) ([]domain.MatchingDonor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]domain.MatchingDonor{}, m.unsettled[campaignID]...), nil
}
func (m *mockStore) ListDonorImpactSummaries(ctx context.Context, campaignID string) ([]domain.DonorImpactSummary, error) {
	return nil, nil
}
func (m *mockStore) RecordImpactNFT(ctx context.Context, nft domain.ImpactNFT) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.mintFail && m.mintCallCount >= m.mintFailAfter {
		m.mintCallCount++
		return errors.New("simulated mint DB failure")
	}
	m.mintCallCount++
	m.impactNFTs[nft.CampaignID] = append(m.impactNFTs[nft.CampaignID], nft)
	return nil
}
func (m *mockStore) ListImpactNFTsByCampaign(ctx context.Context, campaignID string) ([]domain.ImpactNFT, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]domain.ImpactNFT{}, m.impactNFTs[campaignID]...), nil
}
func (m *mockStore) MarkImpactNFTBurned(ctx context.Context, campaignID string, tokenID *big.Int) error {
	return nil
}

type mockChain struct {
	mu            sync.Mutex
	head          monitor.BlockHeader
	logsByAddr    map[common.Address][]types.Log
	settleCalls   []common.Address
	endCalls      []common.Address
	mintCalls     []mintCall
	settleFail    bool
	endFail       bool
	mintFail      bool
	mintCallCount int
	mintFailDonor common.Address
	mintResult    map[string]struct {
		tokenID *big.Int
		txHash  common.Hash
	}
}

type mintCall struct {
	nft           common.Address
	donor         common.Address
	matchingDonor common.Address
	impactAmount  *big.Int
}

func newMockChain(head monitor.BlockHeader) *mockChain {
	return &mockChain{
		head:       head,
		logsByAddr: make(map[common.Address][]types.Log),
		mintResult: make(map[string]struct {
			tokenID *big.Int
			txHash  common.Hash
		}),
	}
}
func (c *mockChain) LatestBlockHeader(ctx context.Context) (monitor.BlockHeader, error) {
	return c.head, nil
}
func (c *mockChain) FilterLogs(ctx context.Context, addresses []common.Address, fromBlock, toBlock uint64, topics [][]common.Hash) ([]types.Log, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	addrSet := make(map[common.Address]bool, len(addresses))
	for _, addr := range addresses {
		addrSet[addr] = true
	}
	var out []types.Log
	for addr, logs := range c.logsByAddr {
		if !addrSet[addr] {
			continue
		}
		for _, log := range logs {
			if log.BlockNumber >= fromBlock && log.BlockNumber <= toBlock {
				out = append(out, log)
			}
		}
	}
	return out, nil
}
func (c *mockChain) SettleMatchingDonation(ctx context.Context, campaign, matchingDonor common.Address, privateKeyHex string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.settleFail {
		return errors.New("simulated settle RPC failure")
	}
	c.settleCalls = append(c.settleCalls, matchingDonor)
	return nil
}
func (c *mockChain) EndCampaign(ctx context.Context, campaign common.Address, privateKeyHex string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.endFail {
		return errors.New("simulated endCampaign RPC failure")
	}
	c.endCalls = append(c.endCalls, campaign)
	return nil
}
func (c *mockChain) MintImpactNFT(ctx context.Context, nft, donor, matchingDonor common.Address, privateKeyHex string, impactAmount *big.Int) (*big.Int, common.Hash, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.mintFail && donor == c.mintFailDonor {
		c.mintCallCount++
		return nil, common.Hash{}, errors.New("simulated mint RPC failure")
	}
	c.mintCallCount++
	c.mintCalls = append(c.mintCalls, mintCall{nft: nft, donor: donor, matchingDonor: matchingDonor, impactAmount: new(big.Int).Set(impactAmount)})
	keyStr := fmt.Sprintf("%s-%s-%s", nft.Hex(), donor.Hex(), matchingDonor.Hex())
	if res, ok := c.mintResult[keyStr]; ok {
		return res.tokenID, res.txHash, nil
	}
	return big.NewInt(1), common.HexToHash("0xmint"), nil
}

type mockCodec struct {
	topics      []common.Hash
	parseErr    error
	parsedLogs  map[string]*domain.CampaignEvent
	impactLogs  map[string]*domain.ImpactMintedEvent
	impactParse map[string]error
}

func (m *mockCodec) PackDeployCampaign(token common.Address, endTime uint64, beneficiary common.Address) ([]byte, error) {
	return nil, nil
}
func (m *mockCodec) PackRegisterMatchingDonor(amount *big.Int) ([]byte, error) { return nil, nil }
func (m *mockCodec) PackDonate(amount *big.Int) ([]byte, error)                { return nil, nil }
func (m *mockCodec) PackEndCampaign() ([]byte, error)                          { return []byte("end"), nil }
func (m *mockCodec) PackSettleMatchingDonation(matchingDonor common.Address) ([]byte, error) {
	return []byte("settle"), nil
}
func (m *mockCodec) PackImpactNFT() ([]byte, error) { return nil, nil }
func (m *mockCodec) UnpackImpactNFT(output []byte) (common.Address, error) {
	return common.Address{}, nil
}
func (m *mockCodec) PackMintImpactNFT(donor, matchingDonor common.Address, impactAmount *big.Int) ([]byte, error) {
	return []byte("mint"), nil
}
func (m *mockCodec) PackBurnImpactNFT(tokenID *big.Int) ([]byte, error) { return nil, nil }
func (m *mockCodec) DecodeRevert(data []byte) error                     { return domain.ErrExecutionReverted }
func (m *mockCodec) CampaignEventTopics() []common.Hash                 { return m.topics }
func (m *mockCodec) ParseCampaignLog(log types.Log) (*domain.CampaignEvent, error) {
	if m.parseErr != nil {
		return nil, m.parseErr
	}
	key := fmt.Sprintf("%d:%d", log.BlockNumber, log.Index)
	if ev, ok := m.parsedLogs[key]; ok {
		return ev, nil
	}
	return nil, domain.ErrNotFound
}
func (m *mockCodec) ParseImpactMinted(log types.Log) (*domain.ImpactMintedEvent, error) {
	if err, ok := m.impactParse[log.TxHash.Hex()]; ok && err != nil {
		return nil, err
	}
	if ev, ok := m.impactLogs[log.TxHash.Hex()]; ok {
		return ev, nil
	}
	return nil, domain.ErrNotFound
}

var _ domain.ContractCodec = (*mockCodec)(nil)

// ---------------- test helpers ----------------

func addr(h string) common.Address { return common.HexToAddress(h) }
func hash(h string) common.Hash    { return common.HexToHash(h) }
func bigI(v int64) *big.Int        { return big.NewInt(v) }

func testOrg(id, keyHex string) *domain.Organization {
	return &domain.Organization{ID: id, Name: "Org " + id, WalletAddress: addr("0x0000000000000000000000000000000000000001"), PrivateKeyHex: keyHex}
}

func testCampaign(id, orgID string, endTime time.Time, seedBlock uint64) *domain.Campaign {
	return &domain.Campaign{
		ID:                 id,
		OrgID:              orgID,
		Name:               "Campaign " + id,
		TokenAddress:       addr("0x0000000000000000000000000000000000000001"),
		BeneficiaryAddress: addr("0x0000000000000000000000000000000000000002"),
		ContractAddress:    addr("0x0000000000000000000000000000000000000003"),
		NFTContractAddress: addr("0x0000000000000000000000000000000000000004"),
		EndTime:            endTime,
		Status:             domain.CampaignStatusInProgress,
		SeedBlock:          seedBlock,
		LastScannedBlock:   seedBlock,
	}
}

func donationEvent(campaign *domain.Campaign, block uint64, index uint) types.Log {
	return types.Log{
		Address:     campaign.ContractAddress,
		Topics:      []common.Hash{common.HexToHash("0xdonation")},
		Data:        []byte{},
		BlockNumber: block,
		TxHash:      hash("0xtx"),
		Index:       index,
	}
}

func TestScannerMultiBatchCursorProgression(t *testing.T) {
	store := newMockStore()
	codec := &mockCodec{topics: []common.Hash{common.HexToHash("0xany")}}
	head := monitor.BlockHeader{Number: 150, Timestamp: 1000}
	chain := newMockChain(head)

	campaign := testCampaign("c1", "org1", time.Unix(2000, 0).UTC(), 100)
	if err := store.CreateCampaign(context.Background(), campaign); err != nil {
		t.Fatal(err)
	}

	codec.parsedLogs = make(map[string]*domain.CampaignEvent)
	var logs []types.Log
	d1 := addr("0x00000000000000000000000000000000000000d1")
	for b := uint64(101); b <= 150; b++ {
		ev := &domain.CampaignEvent{Type: domain.CampaignEventDonation, Donor: d1, Amount: bigI(1), BlockNumber: b, LogIndex: 0}
		codec.parsedLogs[fmt.Sprintf("%d:%d", b, 0)] = ev
		logs = append(logs, donationEvent(campaign, b, 0))
	}
	chain.logsByAddr[campaign.ContractAddress] = logs

	scanner := monitor.NewScanner(chain, codec, store, 20)
	if err := scanner.ScanCampaign(context.Background(), campaign); err != nil {
		t.Fatalf("scan: %v", err)
	}

	cur, err := store.GetCampaign(context.Background(), "c1")
	if err != nil {
		t.Fatal(err)
	}
	if cur.LastScannedBlock != 150 {
		t.Fatalf("cursor = %d, want 150", cur.LastScannedBlock)
	}
	if got := len(store.donations["c1"]); got != 50 {
		t.Fatalf("donations recorded = %d, want 50", got)
	}
}

func TestSettlementWithMatchingDonors(t *testing.T) {
	store := newMockStore()
	head := monitor.BlockHeader{Number: 10, Timestamp: 2000}
	chain := newMockChain(head)

	campaign := testCampaign("c2", "org1", time.Unix(1000, 0).UTC(), 1)
	campaign.LastScannedBlock = head.Number
	if err := store.CreateCampaign(context.Background(), campaign); err != nil {
		t.Fatal(err)
	}
	md := domain.MatchingDonor{CampaignID: "c2", DonorAddress: addr("0x00000000000000000000000000000000000000e1"), CommittedAmount: bigI(100), Status: domain.MatchingStatusInProgress}
	if err := store.RecordNewMatchingDonor(context.Background(), md); err != nil {
		t.Fatal(err)
	}
	org := testOrg("org1", "0xdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef")
	if err := store.CreateOrganization(context.Background(), org); err != nil {
		t.Fatal(err)
	}

	settler := monitor.NewSettler(chain, store)
	res, err := settler.SettleIfDue(context.Background(), campaign, head)
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if len(res.SettledMatchingDonors) != 1 || res.SettledMatchingDonors[0] != md.DonorAddress {
		t.Fatalf("settled donors = %v, want [%s]", res.SettledMatchingDonors, md.DonorAddress.Hex())
	}
	if len(chain.settleCalls) != 1 {
		t.Fatalf("settle calls = %d, want 1", len(chain.settleCalls))
	}
	if res.EndedCampaign {
		t.Fatal("should not end campaign when matching donors exist")
	}
}

func TestEndCampaignFallbackWhenNoMatchingDonors(t *testing.T) {
	store := newMockStore()
	head := monitor.BlockHeader{Number: 10, Timestamp: 2000}
	chain := newMockChain(head)

	campaign := testCampaign("c3", "org1", time.Unix(1000, 0).UTC(), 1)
	campaign.LastScannedBlock = head.Number
	if err := store.CreateCampaign(context.Background(), campaign); err != nil {
		t.Fatal(err)
	}
	org := testOrg("org1", "0xdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef")
	if err := store.CreateOrganization(context.Background(), org); err != nil {
		t.Fatal(err)
	}

	settler := monitor.NewSettler(chain, store)
	res, err := settler.SettleIfDue(context.Background(), campaign, head)
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if !res.EndedCampaign {
		t.Fatal("expected endCampaign to be invoked when zero matching donors")
	}
	if len(chain.endCalls) != 1 || chain.endCalls[0] != campaign.ContractAddress {
		t.Fatalf("end calls = %v, want [%s]", chain.endCalls, campaign.ContractAddress.Hex())
	}
}

func TestSettlementNotDue(t *testing.T) {
	store := newMockStore()
	chain := newMockChain(monitor.BlockHeader{Number: 10})
	head := monitor.BlockHeader{Number: 10, Timestamp: 500}
	campaign := testCampaign("c4", "org1", time.Unix(2000, 0).UTC(), 1)
	if err := store.CreateCampaign(context.Background(), campaign); err != nil {
		t.Fatal(err)
	}
	org := testOrg("org1", "0xdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef")
	if err := store.CreateOrganization(context.Background(), org); err != nil {
		t.Fatal(err)
	}

	settler := monitor.NewSettler(chain, store)
	res, err := settler.SettleIfDue(context.Background(), campaign, head)
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if res.EndedCampaign || len(res.SettledMatchingDonors) > 0 {
		t.Fatal("expected no settlement when end time not reached")
	}

	head2 := monitor.BlockHeader{Number: 20, Timestamp: 2000}
	campaign2 := testCampaign("c5", "org1", time.Unix(1000, 0).UTC(), 1)
	campaign2.LastScannedBlock = 5
	if err := store.CreateCampaign(context.Background(), campaign2); err != nil {
		t.Fatal(err)
	}
	res2, err := settler.SettleIfDue(context.Background(), campaign2, head2)
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if res2.EndedCampaign || len(res2.SettledMatchingDonors) > 0 {
		t.Fatal("expected no settlement when cursor not caught up")
	}
}

func TestMintingIdempotentRetryAfterRPCError(t *testing.T) {
	store := newMockStore()
	codec := &mockCodec{topics: []common.Hash{common.HexToHash("0xany")}}
	chain := newMockChain(monitor.BlockHeader{Number: 10})

	campaign := testCampaign("c6", "org1", time.Unix(1000, 0).UTC(), 1)
	if err := store.CreateCampaign(context.Background(), campaign); err != nil {
		t.Fatal(err)
	}
	org := testOrg("org1", "0xdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef")
	if err := store.CreateOrganization(context.Background(), org); err != nil {
		t.Fatal(err)
	}

	d1 := addr("0x00000000000000000000000000000000000000d1")
	d2 := addr("0x00000000000000000000000000000000000000d2")
	md := addr("0x00000000000000000000000000000000000000e1")

	if err := store.RecordDonation(context.Background(), domain.Donation{CampaignID: "c6", DonorAddress: d1, Amount: bigI(30), BlockNumber: 1, LogIndex: 0}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDonation(context.Background(), domain.Donation{CampaignID: "c6", DonorAddress: d2, Amount: bigI(30), BlockNumber: 2, LogIndex: 0}); err != nil {
		t.Fatal(err)
	}

	chain.mintFail = true
	chain.mintFailDonor = d2

	minter := monitor.NewMinter(chain, store, codec)

	if _, err := minter.MintForSettlement(context.Background(), campaign, md, bigI(60)); err == nil {
		t.Fatal("expected first mint attempt to fail for d2")
	}
	nfts, err := store.ListImpactNFTsByCampaign(context.Background(), "c6")
	if err != nil {
		t.Fatal(err)
	}
	if len(nfts) != 1 || nfts[0].DonorAddress != d1 {
		t.Fatalf("expected only d1 recorded after partial failure, got %+v", nfts)
	}

	chain.mintFail = false
	got, err := minter.MintForSettlement(context.Background(), campaign, md, bigI(60))
	if err != nil {
		t.Fatalf("retry mint: %v", err)
	}
	if len(got) != 1 || got[0].DonorAddress != d2 {
		t.Fatalf("expected only d2 minted on retry, got %+v", got)
	}
	nfts, err = store.ListImpactNFTsByCampaign(context.Background(), "c6")
	if err != nil {
		t.Fatal(err)
	}
	if len(nfts) != 2 {
		t.Fatalf("expected 2 NFTs total, got %d: %+v", len(nfts), nfts)
	}
}

func TestMintingDBFailurePropagates(t *testing.T) {
	store := newMockStore()
	store.mintFail = true
	store.mintFailAfter = 0
	codec := &mockCodec{topics: []common.Hash{common.HexToHash("0xany")}}
	chain := newMockChain(monitor.BlockHeader{Number: 10})

	campaign := testCampaign("c7", "org1", time.Unix(1000, 0).UTC(), 1)
	if err := store.CreateCampaign(context.Background(), campaign); err != nil {
		t.Fatal(err)
	}
	org := testOrg("org1", "0xdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef")
	if err := store.CreateOrganization(context.Background(), org); err != nil {
		t.Fatal(err)
	}

	minter := monitor.NewMinter(chain, store, codec)
	if err := store.RecordDonation(context.Background(), domain.Donation{CampaignID: "c7", DonorAddress: addr("0x00000000000000000000000000000000000000d1"), Amount: bigI(10), BlockNumber: 1, LogIndex: 0}); err != nil {
		t.Fatal(err)
	}
	if _, err := minter.MintForSettlement(context.Background(), campaign, addr("0x00000000000000000000000000000000000000e1"), bigI(10)); err == nil {
		t.Fatal("expected error from mint DB failure")
	}
}

func TestMonitorRunCancelsOnContext(t *testing.T) {
	store := newMockStore()
	codec := &mockCodec{topics: []common.Hash{common.HexToHash("0xany")}}
	chain := newMockChain(monitor.BlockHeader{Number: 10})

	mon := monitor.NewMonitor(store, codec, chain, 10*time.Millisecond, slog.Default())
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() { done <- mon.Run(ctx) }()

	time.Sleep(50 * time.Millisecond)
	cancel()
	err := <-done
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

type rpcFunc func(ctx context.Context, method string, args []any) (any, error)

func (f rpcFunc) CallContext(ctx context.Context, result any, method string, args ...any) error {
	resp, err := f(ctx, method, args)
	if err != nil || result == nil {
		return err
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, result)
}

func TestClient_DelegatesToSharedEthClient(t *testing.T) {
	ctx := context.Background()
	_, keyHex, err := eth.GenerateAccount()
	if err != nil {
		t.Fatal(err)
	}
	nft := addr("0x0000000000000000000000000000000000000004")
	donor := addr("0x00000000000000000000000000000000000000d1")
	matching := addr("0x00000000000000000000000000000000000000e1")

	var sentTxHash common.Hash
	codec := &mockCodec{impactLogs: make(map[string]*domain.ImpactMintedEvent)}

	rpc := rpcFunc(func(_ context.Context, method string, args []any) (any, error) {
		switch method {
		case "eth_getCode":
			return "0x6000", nil
		case "eth_chainId":
			return "0x539", nil
		case "eth_getTransactionCount":
			return "0x0", nil
		case "eth_sendRawTransaction":
			b, err := hexutil.Decode(args[0].(string))
			if err != nil {
				return nil, err
			}
			tx := new(types.Transaction)
			if err := tx.UnmarshalBinary(b); err != nil {
				return nil, err
			}
			sentTxHash = tx.Hash()
			codec.impactLogs[sentTxHash.Hex()] = &domain.ImpactMintedEvent{
				TokenID:       big.NewInt(7),
				Donor:         donor,
				MatchingDonor: matching,
				ImpactAmount:  big.NewInt(25),
			}
			return sentTxHash.Hex(), nil
		case "eth_getTransactionReceipt":
			return map[string]any{
				"transactionHash": sentTxHash.Hex(),
				"blockNumber":     "0x5",
				"status":          "0x1",
				"logs": []map[string]any{{
					"address":         nft.Hex(),
					"transactionHash": sentTxHash.Hex(),
				}},
			}, nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	})

	client := monitor.NewClient(eth.NewClient(rpc, nil), codec)
	tokenID, txHash, err := client.MintImpactNFT(ctx, nft, donor, matching, keyHex, big.NewInt(25))
	if err != nil {
		t.Fatalf("MintImpactNFT: %v", err)
	}
	if tokenID.Cmp(big.NewInt(7)) != 0 || txHash != sentTxHash {
		t.Fatalf("got tokenID=%s txHash=%s, want 7 / %s", tokenID, txHash.Hex(), sentTxHash.Hex())
	}
}
