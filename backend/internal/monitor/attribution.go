// Package monitor implements the background chain monitor: batched per-campaign
// Campaign event ingestion, automated post-endTime settlement, and chronological
// cascade attribution driving CampaignImpactNFT minting.
package monitor

import (
	"cmp"
	"math/big"
	"slices"

	"github.com/ethereum/go-ethereum/common"

	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// CascadeAttribution is the matching funds unlocked by a single Donor from a single
// Matching Donor's settled commitment. ImpactAmount is strictly the matched slice
// (never including the Donor's own contribution).
type CascadeAttribution struct {
	Donor        common.Address
	ImpactAmount *big.Int
}

// ComputeCascadeAttributions walks donations in chronological chain order
// (BlockNumber ASC, LogIndex ASC) consuming matchedAmount 1:1 until it is exhausted,
// summing the matched slices per unique donor.
//
// The result preserves first-seen donor order for deterministic mint ordering and only
// includes donors with a non-zero matched slice. The input slice and amounts are never
// mutated. A nil or non-positive matchedAmount yields no attributions.
func ComputeCascadeAttributions(donations []domain.Donation, matchedAmount *big.Int) []CascadeAttribution {
	if matchedAmount == nil || matchedAmount.Sign() <= 0 || len(donations) == 0 {
		return nil
	}

	ordered := slices.Clone(donations)
	slices.SortStableFunc(ordered, func(a, b domain.Donation) int {
		if c := cmp.Compare(a.BlockNumber, b.BlockNumber); c != 0 {
			return c
		}
		return cmp.Compare(a.LogIndex, b.LogIndex)
	})

	remaining := new(big.Int).Set(matchedAmount)
	totals := make(map[common.Address]*big.Int)
	var donorOrder []common.Address

	for _, d := range ordered {
		if remaining.Sign() <= 0 {
			break
		}
		if d.Amount == nil || d.Amount.Sign() <= 0 {
			continue
		}
		// Determine how much of a matching donation this donor triggers
		slice := new(big.Int).Set(d.Amount)
		if slice.Cmp(remaining) > 0 {
			slice.Set(remaining)
		}
		remaining.Sub(remaining, slice)

		// Account for the same donor donating multiple times, tracking the total
		// matching amount they caused from this matching donor
		total, seen := totals[d.DonorAddress]
		if !seen {
			total = new(big.Int)
			totals[d.DonorAddress] = total
			donorOrder = append(donorOrder, d.DonorAddress)
		}
		total.Add(total, slice)
	}

	attributions := make([]CascadeAttribution, 0, len(donorOrder))
	for _, donor := range donorOrder {
		if total := totals[donor]; total.Sign() > 0 {
			attributions = append(attributions, CascadeAttribution{Donor: donor, ImpactAmount: total})
		}
	}
	return attributions
}
