package db

import (
	"context"
	"fmt"
	"math"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

func checkBlockNumber(field string, v uint64) (int64, error) {
	if v > math.MaxInt64 {
		return 0, fmt.Errorf("%s %d overflows int64: %w", field, v, domain.ErrValidation)
	}
	return int64(v), nil
}

func toUint64(field string, v int64) (uint64, error) {
	if v < 0 {
		return 0, fmt.Errorf("negative stored %s %d: %w", field, v, domain.ErrValidation)
	}
	return uint64(v), nil
}

// RecordDonation idempotently persists a Donation event. Re-recording the same
// (tx_hash, log_index) is a no-op so chain rescans never duplicate rows.
func (s *PostgresStore) RecordDonation(ctx context.Context, donation domain.Donation) error {
	campaignID, err := validateRequiredUUID(donation.CampaignID, "campaign_id")
	if err != nil {
		return err
	}
	id, err := resolveOrGenerateID(donation.ID)
	if err != nil {
		return err
	}
	if donation.DonorAddress == (common.Address{}) {
		return fmt.Errorf("donation donor_address is required: %w", domain.ErrValidation)
	}
	if donation.TxHash == (common.Hash{}) {
		return fmt.Errorf("donation tx_hash is required: %w", domain.ErrValidation)
	}
	amount, err := FormatUint256(donation.Amount)
	if err != nil {
		return fmt.Errorf("donation amount: %w", err)
	}
	blockNumber, err := checkBlockNumber("block_number", donation.BlockNumber)
	if err != nil {
		return err
	}
	if donation.LogIndex > math.MaxInt32 {
		return fmt.Errorf("log_index %d overflows int32: %w", donation.LogIndex, domain.ErrValidation)
	}
	if err := s.checkPool(); err != nil {
		return err
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO donations (
			id, campaign_id, donor_address, amount, block_number, tx_hash, log_index
		) VALUES (
			$1, $2, $3, $4::numeric, $5, $6, $7
		)
		ON CONFLICT (tx_hash, log_index) DO NOTHING
	`,
		id,
		campaignID,
		NormalizeAddress(donation.DonorAddress),
		amount,
		blockNumber,
		NormalizeHash(donation.TxHash),
		int32(donation.LogIndex),
	)
	if err != nil {
		return fmt.Errorf("record donation: %w", classifyPgError(err))
	}
	return nil
}

// RecordNewMatchingDonor idempotently persists a NewMatchingDonor commitment. Re-recording
// the same (campaign_id, donor_address) is a no-op so chain rescans never duplicate rows
// or reset settlement outcomes.
func (s *PostgresStore) RecordNewMatchingDonor(ctx context.Context, matchingDonor domain.MatchingDonor) error {
	campaignID, err := validateRequiredUUID(matchingDonor.CampaignID, "campaign_id")
	if err != nil {
		return err
	}
	id, err := resolveOrGenerateID(matchingDonor.ID)
	if err != nil {
		return err
	}
	if matchingDonor.DonorAddress == (common.Address{}) {
		return fmt.Errorf("matching donor_address is required: %w", domain.ErrValidation)
	}
	if matchingDonor.TxHash == (common.Hash{}) {
		return fmt.Errorf("matching donor tx_hash is required: %w", domain.ErrValidation)
	}
	committed, err := FormatUint256(matchingDonor.CommittedAmount)
	if err != nil {
		return fmt.Errorf("matching committed_amount: %w", err)
	}
	status := matchingDonor.Status
	if status == "" {
		status = domain.MatchingStatusInProgress
	} else if !status.Valid() {
		return fmt.Errorf("invalid matching status %q: %w", status, domain.ErrValidation)
	}
	matched, err := FormatOptionalUint256(matchingDonor.MatchedAmount)
	if err != nil {
		return fmt.Errorf("matching matched_amount: %w", err)
	}
	refunded, err := FormatOptionalUint256(matchingDonor.RefundedAmount)
	if err != nil {
		return fmt.Errorf("matching refunded_amount: %w", err)
	}
	blockNumber, err := checkBlockNumber("block_number", matchingDonor.BlockNumber)
	if err != nil {
		return err
	}
	if err := s.checkPool(); err != nil {
		return err
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO matching_donors (
			id, campaign_id, donor_address, committed_amount, status,
			matched_amount, refunded_amount, block_number, tx_hash
		) VALUES (
			$1, $2, $3, $4::numeric, $5,
			$6::numeric, $7::numeric, $8, $9
		)
		ON CONFLICT (campaign_id, donor_address) DO NOTHING
	`,
		id,
		campaignID,
		NormalizeAddress(matchingDonor.DonorAddress),
		committed,
		string(status),
		matched,
		refunded,
		blockNumber,
		NormalizeHash(matchingDonor.TxHash),
	)
	if err != nil {
		return fmt.Errorf("record new matching donor: %w", classifyPgError(err))
	}
	return nil
}

// RecordMatchingSettlement marks a matching commitment as settled with its matched and refunded
// amounts. Re-applying an identical settlement is a no-op; a missing commitment returns
// domain.ErrNotFound and a conflicting re-settlement returns domain.ErrConflict.
func (s *PostgresStore) RecordMatchingSettlement(ctx context.Context, campaignID string, donorAddress common.Address, matchedAmount, refundedAmount *big.Int) error {
	cid, err := validateRequiredUUID(campaignID, "campaign_id")
	if err != nil {
		return err
	}
	if donorAddress == (common.Address{}) {
		return fmt.Errorf("matching donor_address is required: %w", domain.ErrValidation)
	}
	matched, err := FormatUint256(matchedAmount)
	if err != nil {
		return fmt.Errorf("matched_amount: %w", err)
	}
	refunded, err := FormatUint256(refundedAmount)
	if err != nil {
		return fmt.Errorf("refunded_amount: %w", err)
	}
	if err := s.checkPool(); err != nil {
		return err
	}

	addr := NormalizeAddress(donorAddress)
	tag, err := s.pool.Exec(ctx, `
		UPDATE matching_donors
		SET status = 'settled',
		    matched_amount = $3::numeric,
		    refunded_amount = $4::numeric
		WHERE campaign_id = $1
		  AND donor_address = $2
		  AND (
		      status = 'in_progress'
		      OR (matched_amount = $3::numeric AND refunded_amount = $4::numeric)
		  )
	`, cid, addr, matched, refunded)
	if err != nil {
		return fmt.Errorf("record matching settlement: %w", classifyPgError(err))
	}
	if tag.RowsAffected() > 0 {
		return nil
	}

	var exists bool
	if err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM matching_donors WHERE campaign_id = $1 AND donor_address = $2
		)
	`, cid, addr).Scan(&exists); err != nil {
		return fmt.Errorf("check matching donor existence: %w", classifyPgError(err))
	}
	if !exists {
		return fmt.Errorf("matching donor %s on campaign %s: %w", addr, cid, domain.ErrNotFound)
	}
	return fmt.Errorf("matching donor %s on campaign %s already settled with different amounts: %w", addr, cid, domain.ErrConflict)
}

// ListDonationsByCampaign returns all donations for a campaign in strict chain order
// (block_number ASC, log_index ASC).
func (s *PostgresStore) ListDonationsByCampaign(ctx context.Context, campaignID string) ([]domain.Donation, error) {
	cid, ok := parseLookupUUID(campaignID)
	if !ok {
		return []domain.Donation{}, nil
	}
	if err := s.checkPool(); err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id, campaign_id, donor_address, amount::text, block_number, tx_hash, log_index
		FROM donations
		WHERE campaign_id = $1
		ORDER BY block_number ASC, log_index ASC
	`, cid)
	if err != nil {
		return nil, fmt.Errorf("list donations: %w", classifyPgError(err))
	}
	defer rows.Close()

	donations := make([]domain.Donation, 0)
	for rows.Next() {
		var (
			d           domain.Donation
			donorHex    string
			amountStr   string
			blockNumber int64
			txHashHex   string
			logIndex    int32
		)
		if err := rows.Scan(&d.ID, &d.CampaignID, &donorHex, &amountStr, &blockNumber, &txHashHex, &logIndex); err != nil {
			return nil, fmt.Errorf("scan donation: %w", err)
		}
		if d.DonorAddress, err = ParseAddress(donorHex); err != nil {
			return nil, fmt.Errorf("parse donor_address: %w", err)
		}
		if d.Amount, err = ParseUint256(amountStr); err != nil {
			return nil, fmt.Errorf("parse amount: %w", err)
		}
		if d.BlockNumber, err = toUint64("block_number", blockNumber); err != nil {
			return nil, err
		}
		if d.TxHash, err = ParseHash(txHashHex); err != nil {
			return nil, fmt.Errorf("parse tx_hash: %w", err)
		}
		if logIndex < 0 {
			return nil, fmt.Errorf("negative stored log_index %d: %w", logIndex, domain.ErrValidation)
		}
		d.LogIndex = uint(logIndex)
		donations = append(donations, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate donations: %w", classifyPgError(err))
	}
	return donations, nil
}

// ListMatchingDonorsByCampaign returns all matching commitments for a campaign ordered by
// registration block.
func (s *PostgresStore) ListMatchingDonorsByCampaign(ctx context.Context, campaignID string) ([]domain.MatchingDonor, error) {
	return s.listMatchingDonors(ctx, campaignID, false)
}

// ListUnsettledMatchingDonors returns the in-progress matching commitments for a campaign.
func (s *PostgresStore) ListUnsettledMatchingDonors(ctx context.Context, campaignID string) ([]domain.MatchingDonor, error) {
	return s.listMatchingDonors(ctx, campaignID, true)
}

func (s *PostgresStore) listMatchingDonors(ctx context.Context, campaignID string, unsettledOnly bool) ([]domain.MatchingDonor, error) {
	cid, ok := parseLookupUUID(campaignID)
	if !ok {
		return []domain.MatchingDonor{}, nil
	}
	if err := s.checkPool(); err != nil {
		return nil, err
	}

	query := `
		SELECT id, campaign_id, donor_address, committed_amount::text, status,
		       matched_amount::text, refunded_amount::text, block_number, tx_hash
		FROM matching_donors
		WHERE campaign_id = $1
	`
	if unsettledOnly {
		query += ` AND status = 'in_progress'`
	}
	query += ` ORDER BY block_number ASC, donor_address ASC`

	rows, err := s.pool.Query(ctx, query, cid)
	if err != nil {
		return nil, fmt.Errorf("list matching donors: %w", classifyPgError(err))
	}
	defer rows.Close()

	donors := make([]domain.MatchingDonor, 0)
	for rows.Next() {
		var (
			md           domain.MatchingDonor
			donorHex     string
			committedStr string
			statusStr    string
			matchedStr   *string
			refundedStr  *string
			blockNumber  int64
			txHashHex    string
		)
		if err := rows.Scan(&md.ID, &md.CampaignID, &donorHex, &committedStr, &statusStr,
			&matchedStr, &refundedStr, &blockNumber, &txHashHex); err != nil {
			return nil, fmt.Errorf("scan matching donor: %w", err)
		}
		if md.DonorAddress, err = ParseAddress(donorHex); err != nil {
			return nil, fmt.Errorf("parse donor_address: %w", err)
		}
		if md.CommittedAmount, err = ParseUint256(committedStr); err != nil {
			return nil, fmt.Errorf("parse committed_amount: %w", err)
		}
		md.Status = domain.MatchingStatus(statusStr)
		if !md.Status.Valid() {
			return nil, fmt.Errorf("invalid stored matching status %q: %w", statusStr, domain.ErrValidation)
		}
		if md.MatchedAmount, err = ParseOptionalUint256(matchedStr); err != nil {
			return nil, fmt.Errorf("parse matched_amount: %w", err)
		}
		if md.RefundedAmount, err = ParseOptionalUint256(refundedStr); err != nil {
			return nil, fmt.Errorf("parse refunded_amount: %w", err)
		}
		if md.BlockNumber, err = toUint64("block_number", blockNumber); err != nil {
			return nil, err
		}
		if md.TxHash, err = ParseHash(txHashHex); err != nil {
			return nil, fmt.Errorf("parse tx_hash: %w", err)
		}
		donors = append(donors, md)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate matching donors: %w", classifyPgError(err))
	}
	return donors, nil
}

// RecordImpactNFT idempotently persists a minted Impact NFT. Re-recording the same
// (campaign_id, token_id) is a no-op.
func (s *PostgresStore) RecordImpactNFT(ctx context.Context, nft domain.ImpactNFT) error {
	campaignID, err := validateRequiredUUID(nft.CampaignID, "campaign_id")
	if err != nil {
		return err
	}
	id, err := resolveOrGenerateID(nft.ID)
	if err != nil {
		return err
	}
	tokenID, err := FormatUint256(nft.TokenID)
	if err != nil {
		return fmt.Errorf("impact nft token_id: %w", err)
	}
	impact, err := FormatUint256(nft.ImpactAmount)
	if err != nil {
		return fmt.Errorf("impact nft impact_amount: %w", err)
	}
	if nft.DonorAddress == (common.Address{}) {
		return fmt.Errorf("impact nft donor_address is required: %w", domain.ErrValidation)
	}
	if nft.MatchingDonorAddress == (common.Address{}) {
		return fmt.Errorf("impact nft matching_donor_address is required: %w", domain.ErrValidation)
	}
	if nft.TxHash == (common.Hash{}) {
		return fmt.Errorf("impact nft tx_hash is required: %w", domain.ErrValidation)
	}
	if err := s.checkPool(); err != nil {
		return err
	}

	_, err = s.pool.Exec(ctx, `
		INSERT INTO impact_nfts (
			id, campaign_id, token_id, donor_address, matching_donor_address,
			impact_amount, tx_hash, burned
		) VALUES (
			$1, $2, $3::numeric, $4, $5,
			$6::numeric, $7, $8
		)
		ON CONFLICT (campaign_id, token_id) DO NOTHING
	`,
		id,
		campaignID,
		tokenID,
		NormalizeAddress(nft.DonorAddress),
		NormalizeAddress(nft.MatchingDonorAddress),
		impact,
		NormalizeHash(nft.TxHash),
		nft.Burned,
	)
	if err != nil {
		return fmt.Errorf("record impact nft: %w", classifyPgError(err))
	}
	return nil
}

// ListImpactNFTsByCampaign returns all recorded Impact NFTs (including burned) for a campaign
// ordered by token_id.
func (s *PostgresStore) ListImpactNFTsByCampaign(ctx context.Context, campaignID string) ([]domain.ImpactNFT, error) {
	cid, ok := parseLookupUUID(campaignID)
	if !ok {
		return []domain.ImpactNFT{}, nil
	}
	if err := s.checkPool(); err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
		SELECT id, campaign_id, token_id::text, donor_address, matching_donor_address,
		       impact_amount::text, tx_hash, burned
		FROM impact_nfts
		WHERE campaign_id = $1
		ORDER BY token_id ASC
	`, cid)
	if err != nil {
		return nil, fmt.Errorf("list impact nfts: %w", classifyPgError(err))
	}
	defer rows.Close()

	nfts := make([]domain.ImpactNFT, 0)
	for rows.Next() {
		var (
			n                domain.ImpactNFT
			tokenIDStr       string
			donorHex         string
			matchingDonorHex string
			impactStr        string
			txHashHex        string
		)
		if err := rows.Scan(&n.ID, &n.CampaignID, &tokenIDStr, &donorHex, &matchingDonorHex,
			&impactStr, &txHashHex, &n.Burned); err != nil {
			return nil, fmt.Errorf("scan impact nft: %w", err)
		}
		if n.TokenID, err = ParseUint256(tokenIDStr); err != nil {
			return nil, fmt.Errorf("parse token_id: %w", err)
		}
		if n.DonorAddress, err = ParseAddress(donorHex); err != nil {
			return nil, fmt.Errorf("parse donor_address: %w", err)
		}
		if n.MatchingDonorAddress, err = ParseAddress(matchingDonorHex); err != nil {
			return nil, fmt.Errorf("parse matching_donor_address: %w", err)
		}
		if n.ImpactAmount, err = ParseUint256(impactStr); err != nil {
			return nil, fmt.Errorf("parse impact_amount: %w", err)
		}
		if n.TxHash, err = ParseHash(txHashHex); err != nil {
			return nil, fmt.Errorf("parse tx_hash: %w", err)
		}
		nfts = append(nfts, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate impact nfts: %w", classifyPgError(err))
	}
	return nfts, nil
}

// MarkImpactNFTBurned idempotently marks the Impact NFT (campaignID, tokenID) as burned,
// returning domain.ErrNotFound when no such NFT is recorded.
func (s *PostgresStore) MarkImpactNFTBurned(ctx context.Context, campaignID string, tokenID *big.Int) error {
	cid, ok := parseLookupUUID(campaignID)
	if !ok {
		return fmt.Errorf("campaign %q: %w", campaignID, domain.ErrNotFound)
	}
	tid, err := FormatUint256(tokenID)
	if err != nil {
		return fmt.Errorf("impact nft token_id: %w", err)
	}
	if err := s.checkPool(); err != nil {
		return err
	}

	tag, err := s.pool.Exec(ctx, `
		UPDATE impact_nfts
		SET burned = TRUE
		WHERE campaign_id = $1 AND token_id = $2::numeric
	`, cid, tid)
	if err != nil {
		return fmt.Errorf("mark impact nft burned: %w", classifyPgError(err))
	}
	if tag.RowsAffected() == 0 {
		return fmt.Errorf("impact nft %s on campaign %s: %w", tid, cid, domain.ErrNotFound)
	}
	return nil
}

// ListDonorImpactSummaries returns per-donor aggregated contribution and unlocked
// matching rollups for a campaign, ordered by each donor's first donation
// (block_number ASC, log_index ASC). Overall impact is computed directly in exact
// NUMERIC(78, 0) arithmetic as total_donated + COALESCE(total_matched_unlocked, 0).
func (s *PostgresStore) ListDonorImpactSummaries(ctx context.Context, campaignID string) ([]domain.DonorImpactSummary, error) {
	cid, ok := parseLookupUUID(campaignID)
	if !ok {
		return []domain.DonorImpactSummary{}, nil
	}
	if err := s.checkPool(); err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
		WITH donation_agg AS (
			SELECT donor_address,
			       SUM(amount) AS total_donated,
			       MIN(block_number) AS first_block,
			       MIN(log_index) AS first_log_index
			FROM donations
			WHERE campaign_id = $1
			GROUP BY donor_address
		),
		impact_agg AS (
			SELECT donor_address, SUM(impact_amount) AS total_matched_unlocked
			FROM impact_nfts
			WHERE campaign_id = $1 AND NOT burned
			GROUP BY donor_address
		)
		SELECT
			d.donor_address,
			d.total_donated::text,
			COALESCE(i.total_matched_unlocked, 0)::text AS total_matched_unlocked,
			(d.total_donated + COALESCE(i.total_matched_unlocked, 0))::text AS overall_impact
		FROM donation_agg d
		LEFT JOIN impact_agg i ON i.donor_address = d.donor_address
		ORDER BY d.first_block ASC, d.first_log_index ASC, d.donor_address ASC
	`, cid)
	if err != nil {
		return nil, fmt.Errorf("list donor impact summaries: %w", classifyPgError(err))
	}
	defer rows.Close()

	summaries := make([]domain.DonorImpactSummary, 0)
	for rows.Next() {
		var (
			summary          domain.DonorImpactSummary
			donorHex         string
			totalDonatedStr  string
			totalMatchedStr  string
			overallImpactStr string
		)
		if err := rows.Scan(&donorHex, &totalDonatedStr, &totalMatchedStr, &overallImpactStr); err != nil {
			return nil, fmt.Errorf("scan donor impact summary: %w", err)
		}
		if summary.DonorAddress, err = ParseAddress(donorHex); err != nil {
			return nil, fmt.Errorf("parse donor_address: %w", err)
		}
		if summary.TotalDonated, err = ParseBigInt(totalDonatedStr); err != nil {
			return nil, fmt.Errorf("parse total_donated: %w", err)
		}
		if summary.TotalMatchedUnlocked, err = ParseBigInt(totalMatchedStr); err != nil {
			return nil, fmt.Errorf("parse total_matched_unlocked: %w", err)
		}
		if summary.OverallImpact, err = ParseBigInt(overallImpactStr); err != nil {
			return nil, fmt.Errorf("parse overall_impact: %w", err)
		}
		summaries = append(summaries, summary)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate donor impact summaries: %w", classifyPgError(err))
	}
	return summaries, nil
}
