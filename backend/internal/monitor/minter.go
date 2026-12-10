package monitor

import (
	"context"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// mintForSettlement mints one CampaignImpactNFT per attributed donor for the
// settled Matching Donor commitment. Donors that already have a non-burned
// Impact NFT for the (campaign, matchingDonor) pair are skipped so retries
// after a mid-batch failure or restart are idempotent.
func (m *Monitor) mintForSettlement(ctx context.Context, campaign *domain.Campaign, matchingDonor common.Address, matchedAmount *big.Int) error {
	donations, err := m.store.ListDonationsByCampaign(ctx, campaign.ID)
	if err != nil {
		return fmt.Errorf("list donations for campaign %s: %w", campaign.ID, err)
	}

	attributions := ComputeCascadeAttributions(donations, matchedAmount)
	if len(attributions) == 0 {
		return nil
	}

	existing, err := m.store.ListImpactNFTsByCampaign(ctx, campaign.ID)
	if err != nil {
		return fmt.Errorf("list impact NFTs for campaign %s: %w", campaign.ID, err)
	}
	minted := nonBurnedByDonor(existing, matchingDonor)

	key, err := m.orgPrivateKey(ctx, campaign.OrgID)
	if err != nil {
		return err
	}

	for _, attr := range attributions {
		if _, ok := minted[attr.Donor]; ok {
			continue
		}
		tokenID, txHash, err := m.chain.MintImpactNFT(ctx,
			campaign.NFTContractAddress,
			attr.Donor, matchingDonor, key, attr.ImpactAmount,
		)
		if err != nil {
			return fmt.Errorf("mint impact NFT for donor %s matching donor %s campaign %s: %w",
				attr.Donor.Hex(), matchingDonor.Hex(), campaign.ID, err)
		}
		nft := domain.ImpactNFT{
			CampaignID:           campaign.ID,
			TokenID:              tokenID,
			DonorAddress:         attr.Donor,
			MatchingDonorAddress: matchingDonor,
			ImpactAmount:         attr.ImpactAmount,
			TxHash:               txHash,
		}
		if err := m.store.RecordImpactNFT(ctx, nft); err != nil {
			return fmt.Errorf("record impact NFT: %w", err)
		}
		minted[attr.Donor] = struct{}{}
	}
	return nil
}

func nonBurnedByDonor(nfts []domain.ImpactNFT, matchingDonor common.Address) map[common.Address]struct{} {
	out := make(map[common.Address]struct{}, len(nfts))
	for _, nft := range nfts {
		if !nft.Burned && nft.MatchingDonorAddress == matchingDonor {
			out[nft.DonorAddress] = struct{}{}
		}
	}
	return out
}
