package monitor_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"slices"
	"sort"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/ethereum/go-ethereum/rlp"

	"github.com/troycurtisjr/cascade-give/internal/domain"
	"github.com/troycurtisjr/cascade-give/internal/eth"
	"github.com/troycurtisjr/cascade-give/internal/monitor"
)

// ---------------- mocks ----------------

type mockStore struct {
	domain.Store
	campaigns     map[string]*domain.Campaign
	donations     map[string][]domain.Donation
	unsettled     map[string][]domain.MatchingDonor
	impactNFTs    map[string][]domain.ImpactNFT
	organizations map[string]*domain.Organization
}

func newMockStore() *mockStore {
	return &mockStore{
		campaigns:     make(map[string]*domain.Campaign),
		donations:     make(map[string][]domain.Donation),
		unsettled:     make(map[string][]domain.MatchingDonor),
		impactNFTs:    make(map[string][]domain.ImpactNFT),
		organizations: make(map[string]*domain.Organization),
	}
}

func (m *mockStore) CreateOrganization(_ context.Context, org *domain.Organization) error {
	m.organizations[org.ID] = org
	return nil
}

func (m *mockStore) GetOrganization(_ context.Context, id string) (*domain.Organization, error) {
	org, ok := m.organizations[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return org, nil
}

func (m *mockStore) CreateCampaign(_ context.Context, campaign *domain.Campaign) error {
	cp := *campaign
	m.campaigns[campaign.ID] = &cp
	return nil
}

func (m *mockStore) GetCampaign(_ context.Context, id string) (*domain.Campaign, error) {
	c, ok := m.campaigns[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	cp := *c
	return &cp, nil
}

func (m *mockStore) ListActiveOrScanPendingCampaigns(context.Context) ([]domain.Campaign, error) {
	out := make([]domain.Campaign, 0, len(m.campaigns))
	for _, c := range m.campaigns {
		out = append(out, *c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (m *mockStore) UpdateCampaignScanCursor(_ context.Context, campaignID string, lastScannedBlock uint64) error {
	if c, ok := m.campaigns[campaignID]; ok {
		c.LastScannedBlock = lastScannedBlock
	}
	return nil
}

func (m *mockStore) MarkCampaignEnded(_ context.Context, campaignID string) error {
	if c, ok := m.campaigns[campaignID]; ok {
		c.Status = domain.CampaignStatusEnded
	}
	return nil
}

func (m *mockStore) RecordDonation(_ context.Context, donation domain.Donation) error {
	m.donations[donation.CampaignID] = append(m.donations[donation.CampaignID], donation)
	return nil
}

func (m *mockStore) RecordNewMatchingDonor(_ context.Context, md domain.MatchingDonor) error {
	m.unsettled[md.CampaignID] = append(m.unsettled[md.CampaignID], md)
	return nil
}

func (m *mockStore) RecordMatchingSettlement(_ context.Context, campaignID string, donorAddress common.Address, _, _ *big.Int) error {
	m.unsettled[campaignID] = slices.DeleteFunc(m.unsettled[campaignID], func(md domain.MatchingDonor) bool {
		return md.DonorAddress == donorAddress
	})
	return nil
}

func (m *mockStore) ListDonationsByCampaign(_ context.Context, campaignID string) ([]domain.Donation, error) {
	return m.donations[campaignID], nil
}

func (m *mockStore) ListUnsettledMatchingDonors(_ context.Context, campaignID string) ([]domain.MatchingDonor, error) {
	return m.unsettled[campaignID], nil
}

func (m *mockStore) RecordImpactNFT(_ context.Context, nft domain.ImpactNFT) error {
	m.impactNFTs[nft.CampaignID] = append(m.impactNFTs[nft.CampaignID], nft)
	return nil
}

func (m *mockStore) ListImpactNFTsByCampaign(_ context.Context, campaignID string) ([]domain.ImpactNFT, error) {
	return m.impactNFTs[campaignID], nil
}

type blockRange struct{ from, to uint64 }

type mintCall struct {
	nft           common.Address
	donor         common.Address
	matchingDonor common.Address
	impactAmount  *big.Int
}

type mockChain struct {
	head         monitor.BlockHeader
	logsByAddr   map[common.Address][]types.Log
	filterRanges []blockRange
	settleCalls  []common.Address
	settleEvents map[common.Address]*domain.CampaignEvent
	endCalls     []common.Address
	mintCalls    []mintCall
}

func newMockChain(head monitor.BlockHeader) *mockChain {
	return &mockChain{
		head:         head,
		logsByAddr:   make(map[common.Address][]types.Log),
		settleEvents: make(map[common.Address]*domain.CampaignEvent),
	}
}

func (c *mockChain) LatestBlockHeader(context.Context) (monitor.BlockHeader, error) {
	return c.head, nil
}

func (c *mockChain) FilterLogs(_ context.Context, addresses []common.Address, fromBlock, toBlock uint64, _ [][]common.Hash) ([]types.Log, error) {
	c.filterRanges = append(c.filterRanges, blockRange{from: fromBlock, to: toBlock})
	var out []types.Log
	for _, addr := range addresses {
		for _, log := range c.logsByAddr[addr] {
			if log.BlockNumber >= fromBlock && log.BlockNumber <= toBlock {
				out = append(out, log)
			}
		}
	}
	return out, nil
}

func (c *mockChain) SettleMatchingDonation(_ context.Context, _, matchingDonor common.Address, _ string) (*domain.CampaignEvent, error) {
	c.settleCalls = append(c.settleCalls, matchingDonor)
	if ev, ok := c.settleEvents[matchingDonor]; ok {
		return ev, nil
	}
	return &domain.CampaignEvent{
		Type:          domain.CampaignEventMatchingSettled,
		MatchingDonor: matchingDonor,
		Matched:       big.NewInt(0),
		Refunded:      big.NewInt(0),
	}, nil
}

func (c *mockChain) EndCampaign(_ context.Context, campaign common.Address, _ string) error {
	c.endCalls = append(c.endCalls, campaign)
	return nil
}

func (c *mockChain) MintImpactNFT(_ context.Context, nft, donor, matchingDonor common.Address, _ string, impactAmount *big.Int) (*big.Int, common.Hash, error) {
	c.mintCalls = append(c.mintCalls, mintCall{
		nft:           nft,
		donor:         donor,
		matchingDonor: matchingDonor,
		impactAmount:  new(big.Int).Set(impactAmount),
	})
	return big.NewInt(int64(len(c.mintCalls))), common.HexToHash("0xmint"), nil
}

type mockCodec struct {
	domain.ContractCodec
	topics     []common.Hash
	parseErr   error
	parsedLogs map[string]*domain.CampaignEvent // key = block:index
	impactLogs map[string]*domain.ImpactMintedEvent
}

func (m *mockCodec) PackEndCampaign() ([]byte, error) { return []byte("end"), nil }
func (m *mockCodec) PackSettleMatchingDonation(common.Address) ([]byte, error) {
	return []byte("settle"), nil
}
func (m *mockCodec) PackMintImpactNFT(common.Address, common.Address, *big.Int) ([]byte, error) {
	return []byte("mint"), nil
}
func (m *mockCodec) CampaignEventTopics() []common.Hash { return m.topics }

func (m *mockCodec) ParseCampaignLog(log types.Log) (*domain.CampaignEvent, error) {
	if m.parseErr != nil {
		return nil, m.parseErr
	}
	if ev, ok := m.parsedLogs[fmt.Sprintf("%d:%d", log.BlockNumber, log.Index)]; ok {
		return ev, nil
	}
	return nil, domain.ErrNotFound
}

func (m *mockCodec) ParseImpactMinted(log types.Log) (*domain.ImpactMintedEvent, error) {
	if ev, ok := m.impactLogs[log.TxHash.Hex()]; ok {
		return ev, nil
	}
	return nil, domain.ErrNotFound
}

// ---------------- test helpers ----------------

const testPrivKeyHex = "0xdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef"

func addr(h string) common.Address { return common.HexToAddress(h) }
func bigI(v int64) *big.Int        { return big.NewInt(v) }

func silentLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func testOrg(id string) *domain.Organization {
	return &domain.Organization{
		ID:            id,
		Name:          "Org " + id,
		WalletAddress: addr("0x0000000000000000000000000000000000000001"),
		PrivateKeyHex: testPrivKeyHex,
	}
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

func campaignLog(campaign *domain.Campaign, block uint64, index uint) types.Log {
	return types.Log{
		Address:     campaign.ContractAddress,
		Topics:      []common.Hash{common.HexToHash("0xevent")},
		Data:        []byte{},
		BlockNumber: block,
		TxHash:      common.HexToHash("0xtx"),
		Index:       index,
	}
}

func TestScannerMultiBatchCursorProgression(t *testing.T) {
	store := newMockStore()
	codec := &mockCodec{
		topics:     []common.Hash{common.HexToHash("0xany")},
		parsedLogs: make(map[string]*domain.CampaignEvent),
	}
	chain := newMockChain(monitor.BlockHeader{Number: 350, Timestamp: 1000})

	campaign := testCampaign("c1", "org1", time.Unix(2000, 0).UTC(), 100)
	_ = store.CreateCampaign(context.Background(), campaign)

	// 250 blocks of logs across three 100-block batches: [101,200], [201,300], [301,350].
	d1 := addr("0x00000000000000000000000000000000000000d1")
	var logs []types.Log
	for b := uint64(101); b <= 350; b++ {
		codec.parsedLogs[fmt.Sprintf("%d:%d", b, 0)] = &domain.CampaignEvent{
			Type: domain.CampaignEventDonation, Donor: d1, Amount: bigI(1), BlockNumber: b,
		}
		logs = append(logs, campaignLog(campaign, b, 0))
	}
	chain.logsByAddr[campaign.ContractAddress] = logs

	mon := monitor.NewMonitor(store, codec, chain, 0, silentLogger())
	if err := mon.PollOnce(context.Background()); err != nil {
		t.Fatalf("poll: %v", err)
	}

	cur, _ := store.GetCampaign(context.Background(), "c1")
	if cur.LastScannedBlock != 350 {
		t.Fatalf("cursor = %d, want 350", cur.LastScannedBlock)
	}
	if len(chain.filterRanges) != 3 {
		t.Fatalf("batch count = %d, want 3 (%v)", len(chain.filterRanges), chain.filterRanges)
	}
	if got := len(store.donations["c1"]); got != 250 {
		t.Fatalf("donations recorded = %d, want 250", got)
	}
}

func TestSettlementWithMatchingDonors(t *testing.T) {
	store := newMockStore()
	codec := &mockCodec{topics: []common.Hash{common.HexToHash("0xany")}}
	chain := newMockChain(monitor.BlockHeader{Number: 10, Timestamp: 2000})

	campaign := testCampaign("c2", "org1", time.Unix(1000, 0).UTC(), 10)
	_ = store.CreateCampaign(context.Background(), campaign)
	_ = store.CreateOrganization(context.Background(), testOrg("org1"))

	d1 := addr("0x00000000000000000000000000000000000000d1")
	d2 := addr("0x00000000000000000000000000000000000000d2")
	_ = store.RecordDonation(context.Background(), domain.Donation{CampaignID: "c2", DonorAddress: d1, Amount: bigI(30), BlockNumber: 1, LogIndex: 0})
	_ = store.RecordDonation(context.Background(), domain.Donation{CampaignID: "c2", DonorAddress: d2, Amount: bigI(30), BlockNumber: 2, LogIndex: 0})

	md := domain.MatchingDonor{
		CampaignID:      "c2",
		DonorAddress:    addr("0x00000000000000000000000000000000000000e1"),
		CommittedAmount: bigI(100),
		Status:          domain.MatchingStatusInProgress,
	}
	_ = store.RecordNewMatchingDonor(context.Background(), md)
	chain.settleEvents[md.DonorAddress] = &domain.CampaignEvent{
		Type:          domain.CampaignEventMatchingSettled,
		MatchingDonor: md.DonorAddress,
		Matched:       bigI(60),
		Refunded:      bigI(40),
	}

	mon := monitor.NewMonitor(store, codec, chain, 0, silentLogger())
	if err := mon.PollOnce(context.Background()); err != nil {
		t.Fatalf("poll: %v", err)
	}
	if len(chain.settleCalls) != 1 || chain.settleCalls[0] != md.DonorAddress {
		t.Fatalf("settle calls = %v, want [%s]", chain.settleCalls, md.DonorAddress.Hex())
	}
	if len(chain.endCalls) != 0 {
		t.Fatal("should not call endCampaign when unsettled matching donors exist")
	}

	// Minting happens directly from the settlement receipt, without waiting for
	// a MatchingDonationSettled log scan.
	if len(chain.mintCalls) != 2 {
		t.Fatalf("immediate mint calls = %d, want 2", len(chain.mintCalls))
	}
	nfts, _ := store.ListImpactNFTsByCampaign(context.Background(), "c2")
	if len(nfts) != 2 {
		t.Fatalf("recorded impact NFTs = %d, want 2", len(nfts))
	}
	if unsettled, _ := store.ListUnsettledMatchingDonors(context.Background(), "c2"); len(unsettled) != 0 {
		t.Fatalf("unsettled matching donors = %d, want 0", len(unsettled))
	}
}

func TestEndCampaignFallbackWhenNoMatchingDonors(t *testing.T) {
	store := newMockStore()
	codec := &mockCodec{topics: []common.Hash{common.HexToHash("0xany")}}
	chain := newMockChain(monitor.BlockHeader{Number: 10, Timestamp: 2000})

	campaign := testCampaign("c3", "org1", time.Unix(1000, 0).UTC(), 10)
	_ = store.CreateCampaign(context.Background(), campaign)
	_ = store.CreateOrganization(context.Background(), testOrg("org1"))

	mon := monitor.NewMonitor(store, codec, chain, 0, silentLogger())
	if err := mon.PollOnce(context.Background()); err != nil {
		t.Fatalf("poll: %v", err)
	}
	if len(chain.endCalls) != 1 || chain.endCalls[0] != campaign.ContractAddress {
		t.Fatalf("end calls = %v, want [%s]", chain.endCalls, campaign.ContractAddress.Hex())
	}
}

// ---------------- not due: end time not reached or scan not caught up ----------------

func TestSettlementNotDue(t *testing.T) {
	// Case 1: end time in the future.
	store := newMockStore()
	codec := &mockCodec{topics: []common.Hash{common.HexToHash("0xany")}}
	chain := newMockChain(monitor.BlockHeader{Number: 10, Timestamp: 500})

	_ = store.CreateCampaign(context.Background(), testCampaign("c4", "org1", time.Unix(2000, 0).UTC(), 10))
	_ = store.CreateOrganization(context.Background(), testOrg("org1"))

	mon := monitor.NewMonitor(store, codec, chain, 0, silentLogger())
	if err := mon.PollOnce(context.Background()); err != nil {
		t.Fatalf("poll: %v", err)
	}
	if len(chain.endCalls) > 0 || len(chain.settleCalls) > 0 {
		t.Fatal("expected no settlement when end time not reached")
	}

	// Case 2: end time passed, but log scan fails before catching up to head.
	chain2 := newMockChain(monitor.BlockHeader{Number: 20, Timestamp: 2000})
	codec2 := &mockCodec{
		topics:   []common.Hash{common.HexToHash("0xany")},
		parseErr: errors.New("corrupt log"),
	}
	store2 := newMockStore()
	campaign2 := testCampaign("c5", "org1", time.Unix(1000, 0).UTC(), 5)
	_ = store2.CreateCampaign(context.Background(), campaign2)
	_ = store2.CreateOrganization(context.Background(), testOrg("org1"))
	chain2.logsByAddr[campaign2.ContractAddress] = []types.Log{campaignLog(campaign2, 6, 0)}

	mon2 := monitor.NewMonitor(store2, codec2, chain2, 0, silentLogger())
	if err := mon2.PollOnce(context.Background()); err != nil {
		t.Fatalf("poll: %v", err)
	}
	if len(chain2.endCalls) > 0 || len(chain2.settleCalls) > 0 {
		t.Fatal("expected no settlement when scan cursor has not caught up to head")
	}
}

// ---------------- scanning: third-party settlements are recorded but not minted ----------------

func TestScannerRecordsThirdPartySettlementWithoutMinting(t *testing.T) {
	store := newMockStore()
	codec := &mockCodec{
		topics:     []common.Hash{common.HexToHash("0xany")},
		parsedLogs: make(map[string]*domain.CampaignEvent),
	}
	chain := newMockChain(monitor.BlockHeader{Number: 5, Timestamp: 500})

	// Keep the campaign before endTime so settleIfDue stays out of the way and
	// the scanner is the only path that observes the settlement log.
	campaign := testCampaign("c6", "org1", time.Unix(2000, 0).UTC(), 4)
	campaign.Status = domain.CampaignStatusEnded
	_ = store.CreateCampaign(context.Background(), campaign)
	_ = store.CreateOrganization(context.Background(), testOrg("org1"))

	md := addr("0x00000000000000000000000000000000000000e1")
	_ = store.RecordNewMatchingDonor(context.Background(), domain.MatchingDonor{
		CampaignID:      "c6",
		DonorAddress:    md,
		CommittedAmount: bigI(50),
		Status:          domain.MatchingStatusInProgress,
	})
	codec.parsedLogs["5:0"] = &domain.CampaignEvent{
		Type:          domain.CampaignEventMatchingSettled,
		MatchingDonor: md,
		Matched:       bigI(50),
		Refunded:      bigI(0),
	}
	chain.logsByAddr[campaign.ContractAddress] = []types.Log{campaignLog(campaign, 5, 0)}

	mon := monitor.NewMonitor(store, codec, chain, 0, silentLogger())
	if err := mon.PollOnce(context.Background()); err != nil {
		t.Fatalf("poll: %v", err)
	}

	if unsettled, _ := store.ListUnsettledMatchingDonors(context.Background(), "c6"); len(unsettled) != 0 {
		t.Fatalf("third-party settlement not reconciled, unsettled = %d", len(unsettled))
	}
	if len(chain.mintCalls) != 0 {
		t.Fatalf("scan-triggered mints = %d, want 0", len(chain.mintCalls))
	}
	cur, _ := store.GetCampaign(context.Background(), "c6")
	if cur.LastScannedBlock != 5 {
		t.Fatalf("cursor = %d, want 5", cur.LastScannedBlock)
	}
}

// ---------------- settlement + minting: idempotent across poll cycles ----------------

func TestSettlementMintingIsIdempotentAcrossPolls(t *testing.T) {
	store := newMockStore()
	codec := &mockCodec{
		topics:     []common.Hash{common.HexToHash("0xany")},
		parsedLogs: make(map[string]*domain.CampaignEvent),
	}
	chain := newMockChain(monitor.BlockHeader{Number: 10, Timestamp: 2000})

	campaign := testCampaign("c7", "org1", time.Unix(1000, 0).UTC(), 10)
	_ = store.CreateCampaign(context.Background(), campaign)
	_ = store.CreateOrganization(context.Background(), testOrg("org1"))

	d1 := addr("0x00000000000000000000000000000000000000d1")
	md := addr("0x00000000000000000000000000000000000000e1")
	_ = store.RecordDonation(context.Background(), domain.Donation{CampaignID: "c7", DonorAddress: d1, Amount: bigI(10), BlockNumber: 1})
	_ = store.RecordNewMatchingDonor(context.Background(), domain.MatchingDonor{
		CampaignID:      "c7",
		DonorAddress:    md,
		CommittedAmount: bigI(10),
		Status:          domain.MatchingStatusInProgress,
	})
	chain.settleEvents[md] = &domain.CampaignEvent{
		Type:          domain.CampaignEventMatchingSettled,
		MatchingDonor: md,
		Matched:       bigI(10),
		Refunded:      bigI(0),
	}

	mon := monitor.NewMonitor(store, codec, chain, 0, silentLogger())
	if err := mon.PollOnce(context.Background()); err != nil {
		t.Fatalf("first poll: %v", err)
	}
	if len(chain.mintCalls) != 1 {
		t.Fatalf("first poll mint calls = %d, want 1", len(chain.mintCalls))
	}

	// Advance the head and expose the settlement log the scanner will see on
	// the next tick. The scanner must record it without minting a duplicate.
	chain.head = monitor.BlockHeader{Number: 11, Timestamp: 2001}
	codec.parsedLogs["11:0"] = &domain.CampaignEvent{
		Type:          domain.CampaignEventMatchingSettled,
		MatchingDonor: md,
		Matched:       bigI(10),
		Refunded:      bigI(0),
	}
	chain.logsByAddr[campaign.ContractAddress] = []types.Log{campaignLog(campaign, 11, 0)}

	if err := mon.PollOnce(context.Background()); err != nil {
		t.Fatalf("second poll: %v", err)
	}
	if len(chain.mintCalls) != 1 {
		t.Fatalf("second poll mint calls = %d, want 1 (no duplicate mint)", len(chain.mintCalls))
	}
	nfts, _ := store.ListImpactNFTsByCampaign(context.Background(), "c7")
	if len(nfts) != 1 {
		t.Fatalf("recorded impact NFTs = %d, want 1", len(nfts))
	}
}

func TestMonitorRunCancelsOnContext(t *testing.T) {
	store := newMockStore()
	codec := &mockCodec{topics: []common.Hash{common.HexToHash("0xany")}}
	chain := newMockChain(monitor.BlockHeader{Number: 10})

	mon := monitor.NewMonitor(store, codec, chain, 10*time.Millisecond, silentLogger())
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan error, 1)
	go func() { done <- mon.Run(ctx) }()

	time.Sleep(25 * time.Millisecond)
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

// ---------------- Client JSON-RPC signing, receipt, and revert handling ----------------

type rpcFunc func(method string, args []any) (any, error)

func (fn rpcFunc) CallContext(_ context.Context, result any, method string, args ...any) error {
	resp, err := fn(method, args)
	if err != nil {
		return err
	}
	raw, err := json.Marshal(resp)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, result)
}

func TestClientMintAndRevertClassification(t *testing.T) {
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	from := crypto.PubkeyToAddress(key.PublicKey)
	nftContract := addr("0x0000000000000000000000000000000000000044")
	unDeployed := addr("0x0000000000000000000000000000000000000099")
	donor := addr("0x00000000000000000000000000000000000000d1")
	matchingDonor := addr("0x00000000000000000000000000000000000000e1")

	codec := &mockCodec{impactLogs: make(map[string]*domain.ImpactMintedEvent)}
	impactEvent := &domain.ImpactMintedEvent{
		TokenID:       bigI(7),
		Donor:         donor,
		MatchingDonor: matchingDonor,
		ImpactAmount:  bigI(50),
	}

	receiptStatus := "0x1"
	var decodedTx types.Transaction
	var sentHash common.Hash
	caller := rpcFunc(func(method string, args []any) (any, error) {
		switch method {
		case "eth_chainId":
			return "0x539", nil // 1337
		case "eth_getCode":
			if args[0].(common.Address) == unDeployed {
				return "0x", nil
			}
			return "0x6001", nil
		case "eth_getTransactionCount":
			return "0x3", nil
		case "eth_sendRawTransaction":
			rawBytes, err := hexutil.Decode(args[0].(string))
			if err != nil {
				return nil, err
			}
			if err := rlp.DecodeBytes(rawBytes, &decodedTx); err != nil {
				return nil, err
			}
			sentHash = crypto.Keccak256Hash(rawBytes)
			codec.impactLogs[sentHash.Hex()] = impactEvent
			return sentHash, nil
		case "eth_getTransactionReceipt":
			return map[string]any{
				"blockNumber":     "0xa",
				"status":          receiptStatus,
				"transactionHash": sentHash.Hex(),
				"logs": []map[string]any{{
					"address":         nftContract.Hex(),
					"topics":          []string{common.HexToHash("0x1").Hex()},
					"data":            "0x",
					"transactionHash": sentHash.Hex(),
					"blockNumber":     "0xa",
					"logIndex":        "0x0",
				}},
			}, nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	})

	ethClient := eth.NewClient(caller, nil)
	client := monitor.NewClient(ethClient, codec)
	keyHex := hex.EncodeToString(crypto.FromECDSA(key))

	if err := client.EndCampaign(context.Background(), unDeployed, keyHex); !errors.Is(err, domain.ErrContractNotFound) {
		t.Fatalf("expected ErrContractNotFound, got %v", err)
	}

	tokenID, gotHash, err := client.MintImpactNFT(context.Background(), nftContract, donor, matchingDonor, keyHex, bigI(50))
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	if tokenID.Cmp(bigI(7)) != 0 || gotHash != sentHash {
		t.Fatalf("got (tokenID=%s, hash=%s), want (7, %s)", tokenID, gotHash.Hex(), sentHash.Hex())
	}
	if decodedTx.GasPrice().Sign() != 0 || decodedTx.Nonce() != 3 {
		t.Fatalf("tx gasPrice=%s nonce=%d, want 0 and 3", decodedTx.GasPrice(), decodedTx.Nonce())
	}
	sender, err := types.Sender(types.NewEIP155Signer(bigI(1337)), &decodedTx)
	if err != nil || sender != from {
		t.Fatalf("recovered sender = %s (err=%v), want %s", sender.Hex(), err, from.Hex())
	}

	receiptStatus = "0x0"
	if err := client.EndCampaign(context.Background(), nftContract, keyHex); !errors.Is(err, domain.ErrExecutionReverted) {
		t.Fatalf("expected ErrExecutionReverted on status 0 receipt, got %v", err)
	}
}

func TestClientSettleMatchingDonationParsesReceiptEvent(t *testing.T) {
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	campaign := addr("0x0000000000000000000000000000000000000033")
	matchingDonor := addr("0x00000000000000000000000000000000000000e1")
	txHash := common.HexToHash("0x5678")
	settled := &domain.CampaignEvent{
		Type:          domain.CampaignEventMatchingSettled,
		BlockNumber:   10,
		TxHash:        txHash,
		LogIndex:      0,
		MatchingDonor: matchingDonor,
		Matched:       bigI(42),
		Refunded:      bigI(8),
	}
	codec := &mockCodec{
		parsedLogs: map[string]*domain.CampaignEvent{"10:0": settled},
	}
	caller := rpcFunc(func(method string, _ []any) (any, error) {
		switch method {
		case "eth_chainId":
			return "0x539", nil
		case "eth_getCode":
			return "0x6001", nil
		case "eth_getTransactionCount":
			return "0x1", nil
		case "eth_sendRawTransaction":
			return txHash, nil
		case "eth_getTransactionReceipt":
			return map[string]any{
				"blockNumber": "0xa",
				"status":      "0x1",
				"logs": []map[string]any{{
					"address":         campaign.Hex(),
					"topics":          []string{common.HexToHash("0x1").Hex()},
					"data":            "0x",
					"transactionHash": txHash.Hex(),
					"blockNumber":     "0xa",
					"logIndex":        "0x0",
				}},
			}, nil
		default:
			return nil, fmt.Errorf("unexpected method %s", method)
		}
	})

	ethClient := eth.NewClient(caller, nil)
	client := monitor.NewClient(ethClient, codec)
	keyHex := hex.EncodeToString(crypto.FromECDSA(key))
	ev, err := client.SettleMatchingDonation(context.Background(), campaign, matchingDonor, keyHex)
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if ev.Type != domain.CampaignEventMatchingSettled || ev.MatchingDonor != matchingDonor ||
		ev.Matched.Cmp(bigI(42)) != 0 || ev.Refunded.Cmp(bigI(8)) != 0 {
		t.Fatalf("unexpected settlement event: %+v", ev)
	}

	missingCodec := &mockCodec{parsedLogs: map[string]*domain.CampaignEvent{}}
	missingClient := monitor.NewClient(eth.NewClient(caller, nil), missingCodec)
	if _, err := missingClient.SettleMatchingDonation(context.Background(), campaign, matchingDonor, keyHex); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("expected ErrNotFound when receipt has no settlement log, got %v", err)
	}
}
