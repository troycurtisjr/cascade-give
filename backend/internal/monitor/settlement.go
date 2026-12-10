package monitor

import (
	"context"
	"fmt"

	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// settleIfDue settles the campaign once its scan cursor has caught up to
// head.Number and head.Timestamp >= campaign.EndTime: settling every unsettled
// Matching Donor via settleMatchingDonation, or ending the campaign via
// endCampaign when zero matching donors exist.
func (m *Monitor) settleIfDue(ctx context.Context, campaign *domain.Campaign, head BlockHeader) error {
	if campaign.LastScannedBlock < head.Number || head.Timestamp < uint64(campaign.EndTime.Unix()) {
		return nil
	}

	unsettled, err := m.store.ListUnsettledMatchingDonors(ctx, campaign.ID)
	if err != nil {
		return fmt.Errorf("list unsettled matching donors for campaign %s: %w", campaign.ID, err)
	}

	if len(unsettled) == 0 && campaign.Status != domain.CampaignStatusInProgress {
		return nil
	}

	key, err := m.orgPrivateKey(ctx, campaign.OrgID)
	if err != nil {
		return err
	}

	if len(unsettled) > 0 {
		for _, md := range unsettled {
			if err := m.settleMatchingDonor(ctx, campaign, md, key); err != nil {
				return err
			}
		}
		return nil
	}

	// Only has an effect if there were no matching donor's to settle, since the
	// settling method on the contract automatically marks the campaign as ended
	// as appropriate.
	if err := m.chain.EndCampaign(ctx, campaign.ContractAddress, key); err != nil {
		return fmt.Errorf("end campaign %s: %w", campaign.ID, err)
	}
	return nil
}

// settleMatchingDonor settles one Matching Donor and records the settlement and
// resulting Impact NFT mints immediately from the transaction receipt, rather
// than waiting for the next log-scan tick to rediscover the event.
func (m *Monitor) settleMatchingDonor(ctx context.Context, campaign *domain.Campaign, md domain.MatchingDonor, key string) error {
	ev, err := m.chain.SettleMatchingDonation(ctx, campaign.ContractAddress, md.DonorAddress, key)
	if err != nil {
		return fmt.Errorf("settle matching donor %s for campaign %s: %w", md.DonorAddress.Hex(), campaign.ID, err)
	}

	if err := m.store.RecordMatchingSettlement(ctx, campaign.ID, ev.MatchingDonor, ev.Matched, ev.Refunded); err != nil {
		return fmt.Errorf("record matching settlement for donor %s: %w", ev.MatchingDonor.Hex(), err)
	}
	if ev.Matched == nil || ev.Matched.Sign() <= 0 {
		return nil
	}
	if err := m.mintForSettlement(ctx, campaign, ev.MatchingDonor, ev.Matched); err != nil {
		return fmt.Errorf("mint impact NFTs for campaign %s donor %s: %w", campaign.ID, ev.MatchingDonor.Hex(), err)
	}
	return nil
}
