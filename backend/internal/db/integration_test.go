package db_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"math/big"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/troycurtisjr/cascade-give/internal/db"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// newTestStore provisions an isolated, freshly migrated Postgres schema for a single test
// and returns a PostgresStore bound to it. Tests are skipped unless TEST_DATABASE_URL is set.
func newTestStore(t *testing.T) (*db.PostgresStore, *pgxpool.Pool) {
	t.Helper()

	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; skipping Postgres integration test")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	adminCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	adminConn, err := pgx.ConnectConfig(ctx, adminCfg.ConnConfig)
	if err != nil {
		t.Fatalf("connect admin: %v", err)
	}
	defer adminConn.Close(ctx)

	schema := "cg_test_" + randomHex(t, 8)
	if _, err := adminConn.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatalf("create test schema %s: %v", schema, err)
	}

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	cfg.MaxConns = 4

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("create test pool: %v", err)
	}

	t.Cleanup(func() {
		pool.Close()
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		conn, err := pgx.ConnectConfig(cleanupCtx, adminCfg.ConnConfig)
		if err != nil {
			t.Logf("cleanup connect: %v", err)
			return
		}
		defer conn.Close(cleanupCtx)
		if _, err := conn.Exec(cleanupCtx, "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE"); err != nil {
			t.Logf("drop test schema %s: %v", schema, err)
		}
	})

	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	// Migrate must be idempotent.
	if err := db.Migrate(ctx, pool); err != nil {
		t.Fatalf("second migrate: %v", err)
	}

	return db.NewPostgresStore(pool), pool
}

func randomHex(t *testing.T, n int) string {
	t.Helper()
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("random bytes: %v", err)
	}
	return hex.EncodeToString(buf)
}

func randomAddress(t *testing.T) common.Address {
	t.Helper()
	buf := make([]byte, common.AddressLength)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("random address: %v", err)
	}
	return common.BytesToAddress(buf)
}

func randomHash(t *testing.T) common.Hash {
	t.Helper()
	buf := make([]byte, common.HashLength)
	if _, err := rand.Read(buf); err != nil {
		t.Fatalf("random hash: %v", err)
	}
	return common.BytesToHash(buf)
}

func mustBig(t *testing.T, s string) *big.Int {
	t.Helper()
	v, ok := new(big.Int).SetString(s, 10)
	if !ok {
		t.Fatalf("invalid big int literal %q", s)
	}
	return v
}

func createTestOrg(t *testing.T, store *db.PostgresStore, name, mission string) *domain.Organization {
	t.Helper()
	org := &domain.Organization{
		Name:          name,
		Mission:       mission,
		WalletAddress: randomAddress(t),
		PrivateKeyHex: randomHex(t, 32),
		APITokenHash:  randomHex(t, 32),
	}
	if err := store.CreateOrganization(context.Background(), org); err != nil {
		t.Fatalf("CreateOrganization(%s): %v", name, err)
	}
	return org
}

func createTestCampaign(t *testing.T, store *db.PostgresStore, orgID, name, description string, seedBlock uint64) *domain.Campaign {
	t.Helper()
	c := &domain.Campaign{
		OrgID:              orgID,
		Name:               name,
		Description:        description,
		TokenAddress:       randomAddress(t),
		BeneficiaryAddress: randomAddress(t),
		ContractAddress:    randomAddress(t),
		NFTContractAddress: randomAddress(t),
		EndTime:            time.Now().Add(24 * time.Hour).Truncate(time.Microsecond),
		SeedBlock:          seedBlock,
		LastScannedBlock:   seedBlock - 1,
	}
	if err := store.CreateCampaign(context.Background(), c); err != nil {
		t.Fatalf("CreateCampaign(%s): %v", name, err)
	}
	return c
}

func campaignNames(campaigns []domain.Campaign) []string {
	names := make([]string, len(campaigns))
	for i, c := range campaigns {
		names[i] = c.Name
	}
	return names
}

func assertNames(t *testing.T, label string, got []domain.Campaign, want ...string) {
	t.Helper()
	gotNames := campaignNames(got)
	if strings.Join(gotNames, ",") != strings.Join(want, ",") {
		t.Fatalf("%s: got campaigns %v, want %v", label, gotNames, want)
	}
}

func TestIntegrationOrganizations(t *testing.T) {
	store, pool := newTestStore(t)
	ctx := context.Background()

	org := createTestOrg(t, store, "Clean Water Fund", "Safe drinking water for every village")
	if org.ID == "" || org.CreatedAt.IsZero() {
		t.Fatalf("CreateOrganization did not populate ID/CreatedAt: %+v", org)
	}
	other := createTestOrg(t, store, "Forest Alliance", "Reforestation of cleared land")

	// Wallet addresses are stored in canonical lowercase form.
	var storedWallet string
	if err := pool.QueryRow(ctx, `SELECT wallet_address FROM organizations WHERE id = $1`, org.ID).Scan(&storedWallet); err != nil {
		t.Fatalf("query stored wallet: %v", err)
	}
	if storedWallet != strings.ToLower(org.WalletAddress.Hex()) {
		t.Fatalf("stored wallet_address = %q, want lowercase %q", storedWallet, strings.ToLower(org.WalletAddress.Hex()))
	}

	got, err := store.GetOrganization(ctx, org.ID)
	if err != nil {
		t.Fatalf("GetOrganization: %v", err)
	}
	if got.Name != org.Name || got.Mission != org.Mission || got.WalletAddress != org.WalletAddress ||
		got.PrivateKeyHex != org.PrivateKeyHex || got.APITokenHash != org.APITokenHash {
		t.Fatalf("GetOrganization mismatch: got %+v, want %+v", got, org)
	}

	byToken, err := store.GetOrganizationByTokenHash(ctx, org.APITokenHash)
	if err != nil {
		t.Fatalf("GetOrganizationByTokenHash: %v", err)
	}
	if byToken.ID != org.ID {
		t.Fatalf("GetOrganizationByTokenHash returned org %s, want %s", byToken.ID, org.ID)
	}

	if _, err := store.GetOrganizationByTokenHash(ctx, "unknown-hash"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("GetOrganizationByTokenHash(unknown) = %v, want ErrNotFound", err)
	}
	if _, err := store.GetOrganization(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("GetOrganization(missing) = %v, want ErrNotFound", err)
	}

	// Duplicate wallet or token hash is a conflict.
	dup := &domain.Organization{
		Name:          "Dup",
		Mission:       "Dup",
		WalletAddress: org.WalletAddress,
		PrivateKeyHex: randomHex(t, 32),
		APITokenHash:  randomHex(t, 32),
	}
	if err := store.CreateOrganization(ctx, dup); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("CreateOrganization(duplicate wallet) = %v, want ErrConflict", err)
	}

	all, err := store.ListOrganizations(ctx, "")
	if err != nil {
		t.Fatalf("ListOrganizations: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("ListOrganizations returned %d orgs, want 2", len(all))
	}

	byName, err := store.ListOrganizations(ctx, "water")
	if err != nil || len(byName) != 1 || byName[0].ID != org.ID {
		t.Fatalf("ListOrganizations(water) = (%v, %v), want [%s]", byName, err, org.ID)
	}
	byMission, err := store.ListOrganizations(ctx, "REFOREST")
	if err != nil || len(byMission) != 1 || byMission[0].ID != other.ID {
		t.Fatalf("ListOrganizations(REFOREST) = (%v, %v), want [%s]", byMission, err, other.ID)
	}
	wildcard, err := store.ListOrganizations(ctx, "%")
	if err != nil || len(wildcard) != 0 {
		t.Fatalf("ListOrganizations(%%) = (%v, %v), want no literal-percent matches", wildcard, err)
	}
}

func TestIntegrationCampaigns(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()

	waterOrg := createTestOrg(t, store, "Clean Water Fund", "Safe drinking water")
	forestOrg := createTestOrg(t, store, "Forest Alliance", "Reforestation")

	wells := createTestCampaign(t, store, waterOrg.ID, "Village Wells", "Drill new wells", 100)
	filters := createTestCampaign(t, store, waterOrg.ID, "Filter Kits", "Household filtration kits", 120)
	trees := createTestCampaign(t, store, forestOrg.ID, "Million Trees", "Plant native saplings", 150)

	if wells.Status != domain.CampaignStatusInProgress || wells.ID == "" || wells.CreatedAt.IsZero() {
		t.Fatalf("CreateCampaign defaults not populated: %+v", wells)
	}

	got, err := store.GetCampaign(ctx, wells.ID)
	if err != nil {
		t.Fatalf("GetCampaign: %v", err)
	}
	if got.OrgID != waterOrg.ID || got.Name != wells.Name || got.Description != wells.Description ||
		got.TokenAddress != wells.TokenAddress || got.BeneficiaryAddress != wells.BeneficiaryAddress ||
		got.ContractAddress != wells.ContractAddress || got.NFTContractAddress != wells.NFTContractAddress ||
		!got.EndTime.Equal(wells.EndTime) || got.Status != domain.CampaignStatusInProgress ||
		got.SeedBlock != 100 || got.LastScannedBlock != 99 {
		t.Fatalf("GetCampaign mismatch:\n got  %+v\n want %+v", got, wells)
	}
	if _, err := store.GetCampaign(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("GetCampaign(missing) = %v, want ErrNotFound", err)
	}

	// Unknown org is rejected via foreign key.
	orphan := &domain.Campaign{
		OrgID:              "00000000-0000-0000-0000-000000000000",
		Name:               "Orphan",
		Description:        "No org",
		TokenAddress:       randomAddress(t),
		BeneficiaryAddress: randomAddress(t),
		ContractAddress:    randomAddress(t),
		NFTContractAddress: randomAddress(t),
		EndTime:            time.Now().Add(time.Hour),
	}
	if err := store.CreateCampaign(ctx, orphan); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("CreateCampaign(unknown org) = %v, want ErrNotFound", err)
	}

	// Duplicate contract address is a conflict.
	dupContract := *filters
	dupContract.ID = ""
	dupContract.NFTContractAddress = randomAddress(t)
	if err := store.CreateCampaign(ctx, &dupContract); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("CreateCampaign(duplicate contract) = %v, want ErrConflict", err)
	}

	all, err := store.ListCampaigns(ctx, domain.CampaignFilter{})
	if err != nil {
		t.Fatalf("ListCampaigns(all): %v", err)
	}
	assertNames(t, "all", all, "Village Wells", "Filter Kits", "Million Trees")

	byOrg, err := store.ListCampaigns(ctx, domain.CampaignFilter{OrgID: waterOrg.ID})
	if err != nil {
		t.Fatalf("ListCampaigns(org): %v", err)
	}
	assertNames(t, "by org", byOrg, "Village Wells", "Filter Kits")

	byCampaignName, err := store.ListCampaigns(ctx, domain.CampaignFilter{Query: "wells"})
	if err != nil {
		t.Fatalf("ListCampaigns(query wells): %v", err)
	}
	assertNames(t, "query wells", byCampaignName, "Village Wells")

	byDescription, err := store.ListCampaigns(ctx, domain.CampaignFilter{Query: "SAPLINGS"})
	if err != nil {
		t.Fatalf("ListCampaigns(query saplings): %v", err)
	}
	assertNames(t, "query saplings", byDescription, "Million Trees")

	byOrgName, err := store.ListCampaigns(ctx, domain.CampaignFilter{Query: "clean water"})
	if err != nil {
		t.Fatalf("ListCampaigns(query org name): %v", err)
	}
	assertNames(t, "query org name", byOrgName, "Village Wells", "Filter Kits")

	byOrgMission, err := store.ListCampaigns(ctx, domain.CampaignFilter{Query: "reforestation"})
	if err != nil {
		t.Fatalf("ListCampaigns(query org mission): %v", err)
	}
	assertNames(t, "query org mission", byOrgMission, "Million Trees")

	// Scan cursor progression.
	for _, block := range []uint64{110, 610, 1110} {
		if err := store.UpdateCampaignScanCursor(ctx, wells.ID, block); err != nil {
			t.Fatalf("UpdateCampaignScanCursor(%d): %v", block, err)
		}
		c, err := store.GetCampaign(ctx, wells.ID)
		if err != nil {
			t.Fatalf("GetCampaign after cursor update: %v", err)
		}
		if c.LastScannedBlock != block || c.SeedBlock != 100 {
			t.Fatalf("cursor = %d (seed %d), want %d (seed 100)", c.LastScannedBlock, c.SeedBlock, block)
		}
	}
	if err := store.UpdateCampaignScanCursor(ctx, "00000000-0000-0000-0000-000000000000", 5); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("UpdateCampaignScanCursor(missing) = %v, want ErrNotFound", err)
	}

	// MarkCampaignEnded is idempotent and drives status filters.
	if err := store.MarkCampaignEnded(ctx, filters.ID); err != nil {
		t.Fatalf("MarkCampaignEnded: %v", err)
	}
	if err := store.MarkCampaignEnded(ctx, filters.ID); err != nil {
		t.Fatalf("MarkCampaignEnded(repeat): %v", err)
	}
	if err := store.MarkCampaignEnded(ctx, "00000000-0000-0000-0000-000000000000"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("MarkCampaignEnded(missing) = %v, want ErrNotFound", err)
	}

	ended, err := store.ListCampaigns(ctx, domain.CampaignFilter{Status: domain.CampaignStatusEnded})
	if err != nil {
		t.Fatalf("ListCampaigns(ended): %v", err)
	}
	assertNames(t, "ended", ended, "Filter Kits")

	inProgressWater, err := store.ListCampaigns(ctx, domain.CampaignFilter{OrgID: waterOrg.ID, Status: domain.CampaignStatusInProgress})
	if err != nil {
		t.Fatalf("ListCampaigns(org+in_progress): %v", err)
	}
	assertNames(t, "org+in_progress", inProgressWater, "Village Wells")

	_ = trees
}

func TestIntegrationActiveOrScanPendingCampaigns(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()

	org := createTestOrg(t, store, "Org", "Mission")
	active := createTestCampaign(t, store, org.ID, "Active", "still running", 10)
	endedDone := createTestCampaign(t, store, org.ID, "EndedDone", "fully settled & minted", 20)
	endedUnsettled := createTestCampaign(t, store, org.ID, "EndedUnsettled", "matching donor not settled", 30)
	endedNeedsMint := createTestCampaign(t, store, org.ID, "EndedNeedsMint", "settled but NFTs missing", 40)
	endedZeroMatch := createTestCampaign(t, store, org.ID, "EndedZeroMatch", "settled with zero matched", 50)

	for _, c := range []*domain.Campaign{endedDone, endedUnsettled, endedNeedsMint, endedZeroMatch} {
		if err := store.MarkCampaignEnded(ctx, c.ID); err != nil {
			t.Fatalf("MarkCampaignEnded(%s): %v", c.Name, err)
		}
	}

	donor := randomAddress(t)
	matcherA := randomAddress(t)

	// EndedDone: settled with matched 100 and NFTs covering it (one burned + replacement).
	recordMatcher(t, store, endedDone.ID, matcherA, "100", 21)
	if err := store.RecordMatchingSettlement(ctx, endedDone.ID, matcherA, big.NewInt(100), big.NewInt(0)); err != nil {
		t.Fatalf("settle EndedDone: %v", err)
	}
	recordNFT(t, store, endedDone.ID, 1, donor, matcherA, "100", true)
	recordNFT(t, store, endedDone.ID, 2, donor, matcherA, "100", false)

	// EndedUnsettled: in-progress matcher.
	recordMatcher(t, store, endedUnsettled.ID, matcherA, "50", 31)

	// EndedNeedsMint: settled with matched 80, NFTs only cover 30 (plus a burned NFT that must not count).
	recordMatcher(t, store, endedNeedsMint.ID, matcherA, "80", 41)
	if err := store.RecordMatchingSettlement(ctx, endedNeedsMint.ID, matcherA, big.NewInt(80), big.NewInt(0)); err != nil {
		t.Fatalf("settle EndedNeedsMint: %v", err)
	}
	recordNFT(t, store, endedNeedsMint.ID, 1, donor, matcherA, "30", false)
	recordNFT(t, store, endedNeedsMint.ID, 2, randomAddress(t), matcherA, "50", true)

	// EndedZeroMatch: settled with matched 0 (full refund); nothing to mint.
	recordMatcher(t, store, endedZeroMatch.ID, matcherA, "70", 51)
	if err := store.RecordMatchingSettlement(ctx, endedZeroMatch.ID, matcherA, big.NewInt(0), big.NewInt(70)); err != nil {
		t.Fatalf("settle EndedZeroMatch: %v", err)
	}

	pending, err := store.ListActiveOrScanPendingCampaigns(ctx)
	if err != nil {
		t.Fatalf("ListActiveOrScanPendingCampaigns: %v", err)
	}
	assertNames(t, "active or scan pending", pending, active.Name, endedUnsettled.Name, endedNeedsMint.Name)
}

func recordMatcher(t *testing.T, store *db.PostgresStore, campaignID string, addr common.Address, committed string, block uint64) {
	t.Helper()
	if err := store.RecordNewMatchingDonor(context.Background(), domain.MatchingDonor{
		CampaignID:      campaignID,
		DonorAddress:    addr,
		CommittedAmount: mustBig(t, committed),
		BlockNumber:     block,
		TxHash:          randomHash(t),
	}); err != nil {
		t.Fatalf("RecordNewMatchingDonor: %v", err)
	}
}

func recordDonation(t *testing.T, store *db.PostgresStore, campaignID string, donor common.Address, amount string, block uint64, logIndex uint) {
	t.Helper()
	if err := store.RecordDonation(context.Background(), domain.Donation{
		CampaignID:   campaignID,
		DonorAddress: donor,
		Amount:       mustBig(t, amount),
		BlockNumber:  block,
		TxHash:       randomHash(t),
		LogIndex:     logIndex,
	}); err != nil {
		t.Fatalf("RecordDonation: %v", err)
	}
}

func recordNFT(t *testing.T, store *db.PostgresStore, campaignID string, tokenID int64, donor, matcher common.Address, impact string, burned bool) {
	t.Helper()
	if err := store.RecordImpactNFT(context.Background(), domain.ImpactNFT{
		CampaignID:           campaignID,
		TokenID:              big.NewInt(tokenID),
		DonorAddress:         donor,
		MatchingDonorAddress: matcher,
		ImpactAmount:         mustBig(t, impact),
		TxHash:               randomHash(t),
		Burned:               burned,
	}); err != nil {
		t.Fatalf("RecordImpactNFT: %v", err)
	}
}

func TestIntegrationIdempotentDonations(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()

	org := createTestOrg(t, store, "Org", "Mission")
	campaign := createTestCampaign(t, store, org.ID, "Camp", "Desc", 100)

	donorA := randomAddress(t)
	donorB := randomAddress(t)
	maxU256 := db.MaxUint256()
	large := mustBig(t, "123456789012345678901234567890") // > 10^18 base units

	txSame := randomHash(t)
	donations := []domain.Donation{
		// Deliberately inserted out of chain order.
		{CampaignID: campaign.ID, DonorAddress: donorB, Amount: large, BlockNumber: 105, TxHash: randomHash(t), LogIndex: 0},
		{CampaignID: campaign.ID, DonorAddress: donorA, Amount: maxU256, BlockNumber: 101, TxHash: txSame, LogIndex: 3},
		{CampaignID: campaign.ID, DonorAddress: donorA, Amount: big.NewInt(7), BlockNumber: 101, TxHash: txSame, LogIndex: 1},
	}
	for round := 0; round < 3; round++ {
		for _, d := range donations {
			if err := store.RecordDonation(ctx, d); err != nil {
				t.Fatalf("RecordDonation round %d: %v", round, err)
			}
		}
	}

	got, err := store.ListDonationsByCampaign(ctx, campaign.ID)
	if err != nil {
		t.Fatalf("ListDonationsByCampaign: %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("ListDonationsByCampaign returned %d rows after repeated inserts, want 3", len(got))
	}
	wantOrder := []struct {
		block    uint64
		logIndex uint
		amount   *big.Int
		donor    common.Address
	}{
		{101, 1, big.NewInt(7), donorA},
		{101, 3, maxU256, donorA},
		{105, 0, large, donorB},
	}
	for i, w := range wantOrder {
		if got[i].BlockNumber != w.block || got[i].LogIndex != w.logIndex || got[i].Amount.Cmp(w.amount) != 0 || got[i].DonorAddress != w.donor {
			t.Fatalf("donation[%d] = %+v, want block=%d log=%d amount=%s donor=%s", i, got[i], w.block, w.logIndex, w.amount, w.donor.Hex())
		}
		if got[i].CampaignID != campaign.ID || got[i].ID == "" {
			t.Fatalf("donation[%d] missing IDs: %+v", i, got[i])
		}
	}
	if got[1].TxHash != txSame {
		t.Fatalf("donation tx hash round-trip = %s, want %s", got[1].TxHash.Hex(), txSame.Hex())
	}

	// Overflow and negative amounts are rejected before reaching SQL.
	overflow := new(big.Int).Add(maxU256, big.NewInt(1))
	if err := store.RecordDonation(ctx, domain.Donation{CampaignID: campaign.ID, DonorAddress: donorA, Amount: overflow, BlockNumber: 1, TxHash: randomHash(t)}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("RecordDonation(overflow) = %v, want ErrValidation", err)
	}

	empty, err := store.ListDonationsByCampaign(ctx, "00000000-0000-0000-0000-000000000000")
	if err != nil || len(empty) != 0 {
		t.Fatalf("ListDonationsByCampaign(missing) = (%v, %v), want empty", empty, err)
	}
}

func TestIntegrationIdempotentMatchingDonors(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()

	org := createTestOrg(t, store, "Org", "Mission")
	campaign := createTestCampaign(t, store, org.ID, "Camp", "Desc", 100)

	matcherA := randomAddress(t)
	matcherB := randomAddress(t)
	largeCommit := mustBig(t, "500000000000000000000000") // 500k tokens @ 18 decimals

	mdA := domain.MatchingDonor{CampaignID: campaign.ID, DonorAddress: matcherA, CommittedAmount: largeCommit, BlockNumber: 102, TxHash: randomHash(t)}
	mdB := domain.MatchingDonor{CampaignID: campaign.ID, DonorAddress: matcherB, CommittedAmount: big.NewInt(50), BlockNumber: 101, TxHash: randomHash(t)}
	for round := 0; round < 2; round++ {
		if err := store.RecordNewMatchingDonor(ctx, mdA); err != nil {
			t.Fatalf("RecordNewMatchingDonor(A) round %d: %v", round, err)
		}
		if err := store.RecordNewMatchingDonor(ctx, mdB); err != nil {
			t.Fatalf("RecordNewMatchingDonor(B) round %d: %v", round, err)
		}
	}

	all, err := store.ListMatchingDonorsByCampaign(ctx, campaign.ID)
	if err != nil {
		t.Fatalf("ListMatchingDonorsByCampaign: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("ListMatchingDonorsByCampaign returned %d rows, want 2", len(all))
	}
	if all[0].DonorAddress != matcherB || all[1].DonorAddress != matcherA {
		t.Fatalf("matching donors not ordered by block: %+v", all)
	}
	if all[1].Status != domain.MatchingStatusInProgress || all[1].CommittedAmount.Cmp(largeCommit) != 0 ||
		all[1].MatchedAmount != nil || all[1].RefundedAmount != nil || all[1].TxHash != mdA.TxHash {
		t.Fatalf("matching donor A mismatch: %+v", all[1])
	}

	unsettled, err := store.ListUnsettledMatchingDonors(ctx, campaign.ID)
	if err != nil || len(unsettled) != 2 {
		t.Fatalf("ListUnsettledMatchingDonors = (%d, %v), want 2", len(unsettled), err)
	}

	matched := mustBig(t, "120000000000000000000")
	refunded := new(big.Int).Sub(largeCommit, matched)
	for round := 0; round < 3; round++ {
		if err := store.RecordMatchingSettlement(ctx, campaign.ID, matcherA, matched, refunded); err != nil {
			t.Fatalf("RecordMatchingSettlement round %d: %v", round, err)
		}
	}

	// Re-ingesting NewMatchingDonor after settlement must not reset the settled row.
	if err := store.RecordNewMatchingDonor(ctx, mdA); err != nil {
		t.Fatalf("RecordNewMatchingDonor(A) after settlement: %v", err)
	}

	all, err = store.ListMatchingDonorsByCampaign(ctx, campaign.ID)
	if err != nil {
		t.Fatalf("ListMatchingDonorsByCampaign after settle: %v", err)
	}
	settledA := all[1]
	if settledA.Status != domain.MatchingStatusSettled || settledA.MatchedAmount.Cmp(matched) != 0 || settledA.RefundedAmount.Cmp(refunded) != 0 {
		t.Fatalf("settled matching donor A mismatch: %+v", settledA)
	}

	unsettled, err = store.ListUnsettledMatchingDonors(ctx, campaign.ID)
	if err != nil || len(unsettled) != 1 || unsettled[0].DonorAddress != matcherB {
		t.Fatalf("ListUnsettledMatchingDonors after settle = (%+v, %v), want [B]", unsettled, err)
	}

	// Conflicting re-settlement and unknown matching donor.
	if err := store.RecordMatchingSettlement(ctx, campaign.ID, matcherA, big.NewInt(1), big.NewInt(2)); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("RecordMatchingSettlement(conflicting) = %v, want ErrConflict", err)
	}
	if err := store.RecordMatchingSettlement(ctx, campaign.ID, randomAddress(t), big.NewInt(1), big.NewInt(0)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("RecordMatchingSettlement(unknown donor) = %v, want ErrNotFound", err)
	}
}

func TestIntegrationImpactNFTs(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()

	org := createTestOrg(t, store, "Org", "Mission")
	campaign := createTestCampaign(t, store, org.ID, "Camp", "Desc", 100)
	otherCampaign := createTestCampaign(t, store, org.ID, "Other", "Desc", 100)

	donor := randomAddress(t)
	matcher := randomAddress(t)
	maxU256 := db.MaxUint256()
	bigToken := new(big.Int).Sub(maxU256, big.NewInt(5))

	nft := domain.ImpactNFT{
		CampaignID:           campaign.ID,
		TokenID:              bigToken,
		DonorAddress:         donor,
		MatchingDonorAddress: matcher,
		ImpactAmount:         mustBig(t, "60000000000000000000"),
		TxHash:               randomHash(t),
	}
	for round := 0; round < 3; round++ {
		if err := store.RecordImpactNFT(ctx, nft); err != nil {
			t.Fatalf("RecordImpactNFT round %d: %v", round, err)
		}
	}
	recordNFT(t, store, campaign.ID, 1, donor, randomAddress(t), "50", false)
	// Same token_id on a different campaign (different NFT contract) is allowed.
	recordNFT(t, store, otherCampaign.ID, 1, donor, matcher, "10", false)

	nfts, err := store.ListImpactNFTsByCampaign(ctx, campaign.ID)
	if err != nil {
		t.Fatalf("ListImpactNFTsByCampaign: %v", err)
	}
	if len(nfts) != 2 {
		t.Fatalf("ListImpactNFTsByCampaign returned %d rows, want 2", len(nfts))
	}
	if nfts[0].TokenID.Cmp(big.NewInt(1)) != 0 || nfts[1].TokenID.Cmp(bigToken) != 0 {
		t.Fatalf("impact NFTs not ordered by token_id: %s, %s", nfts[0].TokenID, nfts[1].TokenID)
	}
	if nfts[1].DonorAddress != donor || nfts[1].MatchingDonorAddress != matcher ||
		nfts[1].ImpactAmount.Cmp(nft.ImpactAmount) != 0 || nfts[1].TxHash != nft.TxHash || nfts[1].Burned {
		t.Fatalf("impact NFT round-trip mismatch: %+v", nfts[1])
	}

	for round := 0; round < 2; round++ {
		if err := store.MarkImpactNFTBurned(ctx, campaign.ID, bigToken); err != nil {
			t.Fatalf("MarkImpactNFTBurned round %d: %v", round, err)
		}
	}
	if err := store.MarkImpactNFTBurned(ctx, campaign.ID, big.NewInt(999)); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("MarkImpactNFTBurned(missing) = %v, want ErrNotFound", err)
	}

	nfts, err = store.ListImpactNFTsByCampaign(ctx, campaign.ID)
	if err != nil {
		t.Fatalf("ListImpactNFTsByCampaign after burn: %v", err)
	}
	if !nfts[1].Burned || nfts[0].Burned {
		t.Fatalf("burn state mismatch: %+v", nfts)
	}

	otherNFTs, err := store.ListImpactNFTsByCampaign(ctx, otherCampaign.ID)
	if err != nil || len(otherNFTs) != 1 || otherNFTs[0].Burned {
		t.Fatalf("other campaign NFTs = (%+v, %v), want single unburned", otherNFTs, err)
	}
}

func TestIntegrationDonorImpactSummaries(t *testing.T) {
	store, _ := newTestStore(t)
	ctx := context.Background()

	org := createTestOrg(t, store, "Org", "Mission")
	campaign := createTestCampaign(t, store, org.ID, "Camp", "Desc", 100)

	// Donor addresses (first-donation block determines summary ordering).
	donorA := randomAddress(t)
	donorB := randomAddress(t)
	donorC := randomAddress(t)
	matcherA := randomAddress(t)
	matcherB := randomAddress(t)

	// Scale amounts above 10^18 base units to exercise exact uint256/NUMERIC precision.
	scale := mustBig(t, "1000000000000000000") // 1e18

	// Donor A: two donations (30e18 then 30e18) = 60e18 total, first at block 101.
	recordDonation(t, store, campaign.ID, donorA, new(big.Int).Mul(mustBig(t, "30"), scale).Text(10), 101, 0)
	recordDonation(t, store, campaign.ID, donorA, new(big.Int).Mul(mustBig(t, "30"), scale).Text(10), 102, 5)
	// Donor B: single donation of 60e18 at block 101, log index 3 (after donor A's first).
	recordDonation(t, store, campaign.ID, donorB, new(big.Int).Mul(mustBig(t, "60"), scale).Text(10), 101, 3)
	// Donor C: single donation of 30e18 at block 103, no Impact NFTs (matched unlocked = 0).
	recordDonation(t, store, campaign.ID, donorC, new(big.Int).Mul(mustBig(t, "30"), scale).Text(10), 103, 0)

	// Impact NFTs (non-burned), mirroring the DESIGN.md cascade example scaled by 1e18:
	//   Against matcherA (matched 100e18): donorA unlocks 60e18, donorB unlocks 40e18.
	//   Against matcherB (matched 50e18):  donorA unlocks 50e18, donorB unlocks 0 (no NFT).
	recordNFT(t, store, campaign.ID, 1, donorA, matcherA, new(big.Int).Mul(mustBig(t, "60"), scale).Text(10), false)
	recordNFT(t, store, campaign.ID, 2, donorB, matcherA, new(big.Int).Mul(mustBig(t, "40"), scale).Text(10), false)
	recordNFT(t, store, campaign.ID, 3, donorA, matcherB, new(big.Int).Mul(mustBig(t, "50"), scale).Text(10), false)
	// Burned NFT for donor A must NOT count toward matched unlocked.
	recordNFT(t, store, campaign.ID, 9, donorA, matcherA, new(big.Int).Mul(mustBig(t, "999"), scale).Text(10), true)

	summaries, err := store.ListDonorImpactSummaries(ctx, campaign.ID)
	if err != nil {
		t.Fatalf("ListDonorImpactSummaries: %v", err)
	}

	want := []struct {
		donor        common.Address
		donated      string
		matchedUn    string
		overall      string
	}{
		{donorA, "60000000000000000000", "110000000000000000000", "170000000000000000000"},
		{donorB, "60000000000000000000", "40000000000000000000", "100000000000000000000"},
		{donorC, "30000000000000000000", "0", "30000000000000000000"},
	}
	if len(summaries) != len(want) {
		t.Fatalf("ListDonorImpactSummaries returned %d summaries, want %d: %+v", len(summaries), len(want), summaries)
	}
	for i, w := range want {
		s := summaries[i]
		if s.DonorAddress != w.donor {
			t.Fatalf("summary[%d] donor = %s, want %s", i, s.DonorAddress.Hex(), w.donor.Hex())
		}
		if s.TotalDonated.String() != w.donated {
			t.Fatalf("summary[%d] total_donated = %s, want %s", i, s.TotalDonated.String(), w.donated)
		}
		if s.TotalMatchedUnlocked.String() != w.matchedUn {
			t.Fatalf("summary[%d] total_matched_unlocked = %s, want %s (burned NFT must be excluded)", i, s.TotalMatchedUnlocked.String(), w.matchedUn)
		}
		if s.OverallImpact.String() != w.overall {
			t.Fatalf("summary[%d] overall_impact = %s, want %s", i, s.OverallImpact.String(), w.overall)
		}
		// Verify overall == donated + matched_unlocked in Go as well.
		expectedOverall := new(big.Int).Add(s.TotalDonated, s.TotalMatchedUnlocked)
		if s.OverallImpact.Cmp(expectedOverall) != 0 {
			t.Fatalf("summary[%d] overall %s != donated %s + matched %s = %s", i, s.OverallImpact, s.TotalDonated, s.TotalMatchedUnlocked, expectedOverall)
		}
	}

	// Empty campaign returns no summaries (not an error).
	empty := createTestCampaign(t, store, org.ID, "Empty", "no activity", 200)
	emptySummaries, err := store.ListDonorImpactSummaries(ctx, empty.ID)
	if err != nil {
		t.Fatalf("ListDonorImpactSummaries(empty): %v", err)
	}
	if len(emptySummaries) != 0 {
		t.Fatalf("ListDonorImpactSummaries(empty) = %d summaries, want 0", len(emptySummaries))
	}

	// Unknown campaign returns empty (not an error).
	unknown, err := store.ListDonorImpactSummaries(ctx, "00000000-0000-0000-0000-000000000000")
	if err != nil || len(unknown) != 0 {
		t.Fatalf("ListDonorImpactSummaries(unknown) = (%v, %v), want empty", unknown, err)
	}
}
