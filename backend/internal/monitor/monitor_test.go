package monitor_test

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	gethcrypto "github.com/ethereum/go-ethereum/crypto"
	"crypto/ecdsa"
	"log/slog"

	"github.com/troycurtisjr/cascade-give/internal/domain"
	"github.com/troycurtisjr/cascade-give/internal/monitor"
)

// ---------------- mocks ----------------

type mockStore struct {
	mu               sync.Mutex
	campaigns        map[string]*domain.Campaign
	donations        map[string][]domain.Donation
	matchingDonors   map[string][]domain.MatchingDonor
	unsettled        map[string][]domain.MatchingDonor
	impactNFTs       map[string][]domain.ImpactNFT
	scanCursor       map[string]uint64
	ended            map[string]bool
	recordedSettle   map[string][]domain.MatchingDonor
	organizations    map[string]*domain.Organization
	settleFail       bool
	endFail          bool
	mintFail         bool
	mintFailAfter    int // fail after N successful mints, then succeed (for retry test)
	mintCallCount    int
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
	m.mu.Lock(); defer m.mu.Unlock()
	m.organizations[org.ID] = org
	return nil
}
func (m *mockStore) GetOrganization(ctx context.Context, id string) (*domain.Organization, error) {
	m.mu.Lock(); defer m.mu.Unlock()
	org, ok := m.organizations[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return org, nil
}
func (m *mockStore) GetOrganizationByTokenHash(ctx context.Context, tokenHash string) (*domain.Organization, error) { return nil, domain.ErrNotFound }
func (m *mockStore) ListOrganizations(ctx context.Context, query string) ([]domain.Organization, error) { return nil, nil }
func (m *mockStore) CreateCampaign(ctx context.Context, campaign *domain.Campaign) error {
	m.mu.Lock(); defer m.mu.Unlock()
	m.campaigns[campaign.ID] = campaign
	m.scanCursor[campaign.ID] = campaign.SeedBlock
	return nil
}
func (m *mockStore) GetCampaign(ctx context.Context, id string) (*domain.Campaign, error) {
	m.mu.Lock(); defer m.mu.Unlock()
	c, ok := m.campaigns[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return c, nil
}
func (m *mockStore) ListCampaigns(ctx context.Context, filter domain.CampaignFilter) ([]domain.Campaign, error) { return nil, nil }
func (m *mockStore) ListActiveOrScanPendingCampaigns(ctx context.Context) ([]domain.Campaign, error) {
	m.mu.Lock(); defer m.mu.Unlock()
	out := make([]domain.Campaign, 0, len(m.campaigns))
	for _, c := range m.campaigns {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}
func (m *mockStore) UpdateCampaignScanCursor(ctx context.Context, campaignID string, lastScannedBlock uint64) error {
	m.mu.Lock(); defer m.mu.Unlock()
	m.scanCursor[campaignID] = lastScannedBlock
	if c, ok := m.campaigns[campaignID]; ok {
		c.LastScannedBlock = lastScannedBlock
	}
	return nil
}
func (m *mockStore) MarkCampaignEnded(ctx context.Context, campaignID string) error {
	m.mu.Lock(); defer m.mu.Unlock()
	m.ended[campaignID] = true
	return nil
}
func (m *mockStore) RecordDonation(ctx context.Context, donation domain.Donation) error {
	m.mu.Lock(); defer m.mu.Unlock()
	m.donations[donation.CampaignID] = append(m.donations[donation.CampaignID], donation)
	return nil
}
func (m *mockStore) RecordNewMatchingDonor(ctx context.Context, matchingDonor domain.MatchingDonor) error {
	m.mu.Lock(); defer m.mu.Unlock()
	m.matchingDonors[matchingDonor.CampaignID] = append(m.matchingDonors[matchingDonor.CampaignID], matchingDonor)
	m.unsettled[matchingDonor.CampaignID] = append(m.unsettled[matchingDonor.CampaignID], matchingDonor)
	return nil
}
func (m *mockStore) RecordMatchingSettlement(ctx context.Context, campaignID string, donorAddress common.Address, matchedAmount, refundedAmount *big.Int) error {
	m.mu.Lock(); defer m.mu.Unlock()
	if m.settleFail {
		return errors.New("simulated settlement DB failure")
	}
	m.recordedSettle[campaignID] = append(m.recordedSettle[campaignID], domain.MatchingDonor{DonorAddress: donorAddress})
	// Mark this matching donor settled (remove from unsettled).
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
	m.mu.Lock(); defer m.mu.Unlock()
	return append([]domain.Donation{}, m.donations[campaignID]...), nil
}
func (m *mockStore) ListMatchingDonorsByCampaign(ctx context.Context, campaignID string) ([]domain.MatchingDonor, error) { return nil, nil }
func (m *mockStore) ListUnsettledMatchingDonors(ctx context.Context, campaignID string) ([]domain.MatchingDonor, error) {
	m.mu.Lock(); defer m.mu.Unlock()
	return append([]domain.MatchingDonor{}, m.unsettled[campaignID]...), nil
}
func (m *mockStore) ListDonorImpactSummaries(ctx context.Context, campaignID string) ([]domain.DonorImpactSummary, error) { return nil, nil }
func (m *mockStore) RecordImpactNFT(ctx context.Context, nft domain.ImpactNFT) error {
	m.mu.Lock(); defer m.mu.Unlock()
	if m.mintFail && m.mintCallCount >= m.mintFailAfter {
		m.mintCallCount++
		return errors.New("simulated mint DB failure")
	}
	m.mintCallCount++
	m.impactNFTs[nft.CampaignID] = append(m.impactNFTs[nft.CampaignID], nft)
	return nil
}
func (m *mockStore) ListImpactNFTsByCampaign(ctx context.Context, campaignID string) ([]domain.ImpactNFT, error) {
	m.mu.Lock(); defer m.mu.Unlock()
	return append([]domain.ImpactNFT{}, m.impactNFTs[campaignID]...), nil
}
func (m *mockStore) MarkImpactNFTBurned(ctx context.Context, campaignID string, tokenID *big.Int) error { return nil }

type mockChain struct {
	mu            sync.Mutex
	head          monitor.BlockHeader
	logsByAddr    map[common.Address][]types.Log
	codec         domain.ContractCodec
	nonceByAddr   map[common.Address]uint64
	codeByAddr    map[common.Address][]byte
	settleCalls   []common.Address
	endCalls      []common.Address
	mintCalls     []mintCall
	settleFail    bool
	endFail       bool
	mintFail      bool
	mintFailAfter int
	mintCallCount int
	mintFailDonor common.Address // if set, mints for this donor fail
	mintResult    map[string]struct{ tokenID *big.Int; txHash common.Hash }
}

type mintCall struct {
	nft           common.Address
	donor         common.Address
	matchingDonor common.Address
	impactAmount  *big.Int
}

func newMockChain(head monitor.BlockHeader, codec domain.ContractCodec) *mockChain {
	return &mockChain{
		head:        head,
		logsByAddr:  make(map[common.Address][]types.Log),
		codec:       codec,
		nonceByAddr: make(map[common.Address]uint64),
		codeByAddr:  make(map[common.Address][]byte),
		mintResult:  make(map[string]struct{ tokenID *big.Int; txHash common.Hash }),
	}
}
func (c *mockChain) LatestBlockHeader(ctx context.Context) (monitor.BlockHeader, error) { return c.head, nil }
func (c *mockChain) FilterLogs(ctx context.Context, addresses []common.Address, fromBlock, toBlock uint64, topics [][]common.Hash) ([]types.Log, error) {
	c.mu.Lock(); defer c.mu.Unlock()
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
			if log.BlockNumber < fromBlock || log.BlockNumber > toBlock {
				continue
			}
			out = append(out, log)
		}
	}
	return out, nil
}
func (c *mockChain) EnsureContractDeployed(ctx context.Context, addr common.Address) error {
	c.mu.Lock(); defer c.mu.Unlock()
	code, ok := c.codeByAddr[addr]
	if !ok || len(code) == 0 {
		return domain.ErrContractNotFound
	}
	_ = code
	return nil
}
func (c *mockChain) SettleMatchingDonation(ctx context.Context, campaign, matchingDonor, from common.Address, key *ecdsa.PrivateKey) (common.Hash, error) {
	c.mu.Lock(); defer c.mu.Unlock()
	if c.settleFail {
		return common.Hash{}, errors.New("simulated settle RPC failure")
	}
	c.settleCalls = append(c.settleCalls, matchingDonor)
	return common.HexToHash("0xsettle"), nil
}
func (c *mockChain) EndCampaign(ctx context.Context, campaign, from common.Address, key *ecdsa.PrivateKey) (common.Hash, error) {
	c.mu.Lock(); defer c.mu.Unlock()
	if c.endFail {
		return common.Hash{}, errors.New("simulated endCampaign RPC failure")
	}
	c.endCalls = append(c.endCalls, campaign)
	return common.HexToHash("0xend"), nil
}
func (c *mockChain) MintImpactNFT(ctx context.Context, nft, donor, matchingDonor, from common.Address, key *ecdsa.PrivateKey, impactAmount *big.Int) (*big.Int, common.Hash, error) {
	c.mu.Lock(); defer c.mu.Unlock()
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
	parsedLogs  map[string]*domain.CampaignEvent // key = log block:index
	impactLogs  map[string]*domain.ImpactMintedEvent
	impactParse map[string]error
}

func (m *mockCodec) PackDeployCampaign(token common.Address, endTime uint64, beneficiary common.Address) ([]byte, error) { return nil, nil }
func (m *mockCodec) PackRegisterMatchingDonor(amount *big.Int) ([]byte, error) { return nil, nil }
func (m *mockCodec) PackDonate(amount *big.Int) ([]byte, error) { return nil, nil }
func (m *mockCodec) PackEndCampaign() ([]byte, error) { return []byte("end"), nil }
func (m *mockCodec) PackSettleMatchingDonation(matchingDonor common.Address) ([]byte, error) { return []byte("settle"), nil }
func (m *mockCodec) PackImpactNFT() ([]byte, error) { return nil, nil }
func (m *mockCodec) UnpackImpactNFT(output []byte) (common.Address, error) { return common.Address{}, nil }
func (m *mockCodec) PackMintImpactNFT(donor, matchingDonor common.Address, impactAmount *big.Int) ([]byte, error) { return []byte("mint"), nil }
func (m *mockCodec) PackBurnImpactNFT(tokenID *big.Int) ([]byte, error) { return nil, nil }
func (m *mockCodec) DecodeRevert(data []byte) error { return domain.ErrExecutionReverted }
func (m *mockCodec) CampaignEventTopics() []common.Hash { return m.topics }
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
	key := log.TxHash.Hex()
	if ev, ok := m.impactLogs[key]; ok {
		return ev, nil
	}
	return nil, domain.ErrNotFound
}

var _ domain.ContractCodec = (*mockCodec)(nil)

// ---------------- test helpers ----------------

func addr(h string) common.Address      { return common.HexToAddress(h) }
func hash(h string) common.Hash         { return common.HexToHash(h) }
func bigI(v int64) *big.Int             { return big.NewInt(v) }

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

func genKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := gethcrypto.GenerateKey()
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	return key
}

func donationEvent(campaign *domain.Campaign, donor common.Address, amount int64, block uint64, index uint) types.Log {
	return types.Log{
		Address:     campaign.ContractAddress,
		Topics:      []common.Hash{common.HexToHash("0xdonation")},
		Data:        []byte{},
		BlockNumber: block,
		TxHash:      hash("0xtx"),
		Index:       index,
		Removed:     false,
	}
}

func settledEvent(campaign *domain.Campaign, matchingDonor common.Address, matched, refunded int64, block uint64, index uint) types.Log {
	return types.Log{
		Address:     campaign.ContractAddress,
		Topics:      []common.Hash{common.HexToHash("0xsettled")},
		Data:        []byte{},
		BlockNumber: block,
		TxHash:      hash("0xtxsettle"),
		Index:       index,
		Removed:     false,
	}
}

func mintedEvent(campaign *domain.Campaign, txHash common.Hash, donor, matchingDonor common.Address, impact *big.Int, block uint64, index uint) types.Log {
	return types.Log{
		Address:     campaign.NFTContractAddress,
		Topics:      []common.Hash{common.HexToHash("0xminted")},
		Data:        []byte{},
		BlockNumber: block,
		TxHash:      txHash,
		Index:       index,
		Removed:     false,
	}
}

// ---------------- attribution (design example) ----------------

func TestDesignExampleCascadeAttribution(t *testing.T) {
	d1 := addr("0x00000000000000000000000000000000000000d1")
	d2 := addr("0x00000000000000000000000000000000000000d2")
	donations := []domain.Donation{
		{DonorAddress: d1, Amount: bigI(60), BlockNumber: 10, LogIndex: 0},
		{DonorAddress: d2, Amount: bigI(60), BlockNumber: 11, LogIndex: 0},
	}

	// Matching Donor A: 100 matched -> (D1, 60), (D2, 40)
	got := monitor.ComputeCascadeAttributions(donations, bigI(100))
	if len(got) != 2 || got[0].Donor != d1 || got[0].ImpactAmount.Cmp(bigI(60)) != 0 ||
		got[1].Donor != d2 || got[1].ImpactAmount.Cmp(bigI(40)) != 0 {
		t.Fatalf("A: got %+v, want (D1,60),(D2,40)", got)
	}

	// Matching Donor B: 50 matched -> (D1, 50) only
	got = monitor.ComputeCascadeAttributions(donations, bigI(50))
	if len(got) != 1 || got[0].Donor != d1 || got[0].ImpactAmount.Cmp(bigI(50)) != 0 {
		t.Fatalf("B: got %+v, want (D1,50)", got)
	}
}

func TestRepeatDonationsAggregateIntoSingleNFT(t *testing.T) {
	d1 := addr("0x00000000000000000000000000000000000000d1")
	d2 := addr("0x00000000000000000000000000000000000000d2")
	donations := []domain.Donation{
		{DonorAddress: d1, Amount: bigI(30), BlockNumber: 5, LogIndex: 0},
		{DonorAddress: d2, Amount: bigI(50), BlockNumber: 5, LogIndex: 1},
		{DonorAddress: d1, Amount: bigI(40), BlockNumber: 6, LogIndex: 0},
		{DonorAddress: addr("0x00000000000000000000000000000000000000d3"), Amount: bigI(10), BlockNumber: 7, LogIndex: 0},
	}
	// Walk matched=100: D1 30 (rem70), D2 50 (rem20), D1 20 (rem0) => D1=50, D2=50
	got := monitor.ComputeCascadeAttributions(donations, bigI(100))
	if len(got) != 2 {
		t.Fatalf("got %d attributions, want 2: %+v", len(got), got)
	}
	byDonor := map[common.Address]*big.Int{}
	for _, a := range got {
		byDonor[a.Donor] = a.ImpactAmount
	}
	if byDonor[d1].Cmp(bigI(50)) != 0 || byDonor[d2].Cmp(bigI(50)) != 0 {
		t.Fatalf("repeat donor aggregation wrong: %+v", got)
	}
}

// ---------------- scanner: multi-batch cursor progression ----------------

func TestScannerMultiBatchCursorProgression(t *testing.T) {
	store := newMockStore()
	codec := &mockCodec{topics: []common.Hash{common.HexToHash("0xany")}}
	head := monitor.BlockHeader{Number: 150, Timestamp: 1000}
	chain := newMockChain(head, codec)

	campaign := testCampaign("c1", "org1", time.Unix(2000, 0).UTC(), 100)
	if err := store.CreateCampaign(context.Background(), campaign); err != nil {
		t.Fatal(err)
	}

	// Build logs spread across batches: blocks 101-120 (batch1), 121-140 (batch2), 141-150 (batch3)
	codec.parsedLogs = make(map[string]*domain.CampaignEvent)
	var logs []types.Log
	d1 := addr("0x00000000000000000000000000000000000000d1")
	for b := uint64(101); b <= 150; b++ {
		ev := &domain.CampaignEvent{Type: domain.CampaignEventDonation, Donor: d1, Amount: bigI(1), BlockNumber: b, LogIndex: 0}
		codec.parsedLogs[fmt.Sprintf("%d:%d", b, 0)] = ev
		logs = append(logs, donationEvent(campaign, d1, 1, b, 0))
	}
	chain.logsByAddr[campaign.ContractAddress] = logs

	scanner := monitor.NewScanner(chain, codec, store, 20) // batch of 20 blocks
	if err := scanner.ScanCampaign(context.Background(), campaign); err != nil {
		t.Fatalf("scan: %v", err)
	}

	// Cursor should advance to head (150).
	cur, err := store.GetCampaign(context.Background(), "c1")
	if err != nil {
		t.Fatal(err)
	}
	if cur.LastScannedBlock != 150 {
		t.Fatalf("cursor = %d, want 150", cur.LastScannedBlock)
	}
	// All 50 donations recorded.
	if got := len(store.donations["c1"]); got != 50 {
		t.Fatalf("donations recorded = %d, want 50", got)
	}
}

// ---------------- settlement with matching donors ----------------

func TestSettlementWithMatchingDonors(t *testing.T) {
	store := newMockStore()
	codec := &mockCodec{topics: []common.Hash{common.HexToHash("0xany")}}
	head := monitor.BlockHeader{Number: 10, Timestamp: 2000}
	chain := newMockChain(head, codec)

	campaign := testCampaign("c2", "org1", time.Unix(1000, 0).UTC(), 1) // end time passed
	campaign.LastScannedBlock = head.Number // caught up to head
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

// ---------------- endCampaign fallback when zero matching donors ----------------

func TestEndCampaignFallbackWhenNoMatchingDonors(t *testing.T) {
	store := newMockStore()
	codec := &mockCodec{topics: []common.Hash{common.HexToHash("0xany")}}
	head := monitor.BlockHeader{Number: 10, Timestamp: 2000}
	chain := newMockChain(head, codec)

	campaign := testCampaign("c3", "org1", time.Unix(1000, 0).UTC(), 1) // end time passed, no matching donors
	campaign.LastScannedBlock = head.Number // caught up to head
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

// ---------------- not due: end time not reached or cursor not caught up ----------------

func TestSettlementNotDue(t *testing.T) {
	store := newMockStore()
	codec := &mockCodec{topics: []common.Hash{common.HexToHash("0xany")}}
	chain := newMockChain(monitor.BlockHeader{Number: 10}, codec)
	// end time in the future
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

	// Cursor not caught up to head even though end time passed.
	head2 := monitor.BlockHeader{Number: 20, Timestamp: 2000}
	campaign2 := testCampaign("c5", "org1", time.Unix(1000, 0).UTC(), 1)
	campaign2.LastScannedBlock = 5 // not caught up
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

// ---------------- minting: idempotency on retry after RPC error ----------------

func TestMintingIdempotentRetryAfterRPCError(t *testing.T) {
	store := newMockStore()
	codec := &mockCodec{topics: []common.Hash{common.HexToHash("0xany")}}
	chain := newMockChain(monitor.BlockHeader{Number: 10}, codec)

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

	// Record donations so the attribution calculator has something to walk.
	if err := store.RecordDonation(context.Background(), domain.Donation{CampaignID: "c6", DonorAddress: d1, Amount: bigI(30), BlockNumber: 1, LogIndex: 0}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordDonation(context.Background(), domain.Donation{CampaignID: "c6", DonorAddress: d2, Amount: bigI(30), BlockNumber: 2, LogIndex: 0}); err != nil {
		t.Fatal(err)
	}

	// Fail mints for d2 on the first attempt.
	chain.mintFail = true
	chain.mintFailDonor = d2

	minter := monitor.NewMinter(chain, store, codec)

	// First attempt: d1 mints OK (recorded), d2 fails -> error.
	if _, err := minter.MintForSettlement(context.Background(), campaign, md, bigI(60)); err == nil {
		t.Fatal("expected first mint attempt to fail for d2")
	}
	// d1 should be recorded even though d2 failed (partial success persists).
	nfts, err := store.ListImpactNFTsByCampaign(context.Background(), "c6")
	if err != nil {
		t.Fatal(err)
	}
	if len(nfts) != 1 || nfts[0].DonorAddress != d1 {
		t.Fatalf("expected only d1 recorded after partial failure, got %+v", nfts)
	}

	// Retry: d1 skipped (already present, not burned), d2 succeeds.
	chain.mintFail = false
	got, err := minter.MintForSettlement(context.Background(), campaign, md, bigI(60))
	if err != nil {
		t.Fatalf("retry mint: %v", err)
	}
	// Only one new NFT (d2) should be minted on retry.
	if len(got) != 1 || got[0].DonorAddress != d2 {
		t.Fatalf("expected only d2 minted on retry, got %+v", got)
	}
	// Total: 2 NFTs, no duplicates.
	nfts, err = store.ListImpactNFTsByCampaign(context.Background(), "c6")
	if err != nil {
		t.Fatal(err)
	}
	if len(nfts) != 2 {
		t.Fatalf("expected 2 NFTs total, got %d: %+v", len(nfts), nfts)
	}
}

// ---------------- minting: DB failure propagates ----------------

func TestMintingDBFailurePropagates(t *testing.T) {
	store := newMockStore()
	store.mintFail = true
	store.mintFailAfter = 0 // fail immediately
	codec := &mockCodec{topics: []common.Hash{common.HexToHash("0xany")}}
	chain := newMockChain(monitor.BlockHeader{Number: 10}, codec)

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

// ---------------- Monitor.Run context cancellation ----------------

func TestMonitorRunCancelsOnContext(t *testing.T) {
	store := newMockStore()
	codec := &mockCodec{topics: []common.Hash{common.HexToHash("0xany")}}
	chain := newMockChain(monitor.BlockHeader{Number: 10}, codec)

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


