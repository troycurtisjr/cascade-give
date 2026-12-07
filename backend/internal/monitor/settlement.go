package monitor

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"

	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// Settler performs automated post-endTime campaign settlement using the
// owning organization's key.
type Settler struct {
	chain Chain
	store domain.Store
}

// NewSettler constructs a Settler.
func NewSettler(chain Chain, store domain.Store) *Settler {
	return &Settler{chain: chain, store: store}
}

// SettleCampaign checks whether the campaign has caught up to head and passed
// its endTime. If so, it settles every unsettled Matching Donor via
// settleMatchingDonation, or ends the campaign via endCampaign when there are
// zero matching donors. Returns a summary of actions taken.
type SettlementResult struct {
	SettledMatchingDonors []common.Address
	EndedCampaign         bool
}

// SettleIfDue settles the campaign when its scan cursor is caught up to
// head.Number and head.Timestamp >= campaign.EndTime.
func (s *Settler) SettleIfDue(ctx context.Context, campaign *domain.Campaign, head BlockHeader) (*SettlementResult, error) {
	result := &SettlementResult{}

	// Only settle once logs are caught up to the current head.
	if campaign.LastScannedBlock < head.Number {
		return result, nil
	}
	// Only act once the end time has been reached.
	if head.Timestamp < uint64(campaign.EndTime.Unix()) {
		return result, nil
	}

	unsettled, err := s.store.ListUnsettledMatchingDonors(ctx, campaign.ID)
	if err != nil {
		return nil, fmt.Errorf("list unsettled matching donors for campaign %s: %w", campaign.ID, err)
	}

	org, err := s.store.GetOrganization(ctx, campaign.OrgID)
	if err != nil {
		return nil, fmt.Errorf("get organization %s for campaign %s: %w", campaign.OrgID, campaign.ID, err)
	}
	key, err := cryptoKey(org.PrivateKeyHex)
	if err != nil {
		return nil, fmt.Errorf("decode organization private key: %w", err)
	}

	if len(unsettled) > 0 {
		for _, md := range unsettled {
			if _, err := s.chain.SettleMatchingDonation(ctx, campaign.ContractAddress, md.DonorAddress, org.WalletAddress, key); err != nil {
				return nil, fmt.Errorf("settle matching donor %s for campaign %s: %w", md.DonorAddress.Hex(), campaign.ID, err)
			}
			result.SettledMatchingDonors = append(result.SettledMatchingDonors, md.DonorAddress)
		}
		return result, nil
	}

	// No matching donors: end the campaign cleanly if still in progress.
	if campaign.Status == domain.CampaignStatusInProgress {
		if _, err := s.chain.EndCampaign(ctx, campaign.ContractAddress, org.WalletAddress, key); err != nil {
			return nil, fmt.Errorf("end campaign %s: %w", campaign.ID, err)
		}
		result.EndedCampaign = true
	}
	return result, nil
}

// cryptoKey decodes a hex private key (with or without a "0x" prefix) into an ECDSA private key.
func cryptoKey(privateKeyHex string) (*ecdsa.PrivateKey, error) {
	key, err := crypto.HexToECDSA(strings.TrimPrefix(privateKeyHex, "0x"))
	if err != nil {
		return nil, fmt.Errorf("hex to ecdsa: %w", err)
	}
	return key, nil
}
