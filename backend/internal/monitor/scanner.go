package monitor

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

const logBatchSize uint64 = 100

// scanCampaign scans [campaign.LastScannedBlock+1 .. headBlock] in batches of
// logBatchSize, decoding Campaign events and persisting them. The scan cursor
// is advanced to the end of each batch only after all events in that batch are
// persisted.
func (m *Monitor) scanCampaign(ctx context.Context, campaign *domain.Campaign, headBlock uint64) error {
	nextBlock := campaign.LastScannedBlock + 1
	for nextBlock <= headBlock {
		toBlock := min(nextBlock+logBatchSize-1, headBlock)
		if err := m.scanBatch(ctx, campaign, nextBlock, toBlock); err != nil {
			return err
		}
		if err := m.store.UpdateCampaignScanCursor(ctx, campaign.ID, toBlock); err != nil {
			return fmt.Errorf("update scan cursor for campaign %s: %w", campaign.ID, err)
		}
		campaign.LastScannedBlock = toBlock
		nextBlock = toBlock + 1
	}
	return nil
}

func (m *Monitor) scanBatch(ctx context.Context, campaign *domain.Campaign, fromBlock, toBlock uint64) error {
	logs, err := m.chain.FilterLogs(ctx,
		[]common.Address{campaign.ContractAddress},
		fromBlock, toBlock,
		[][]common.Hash{m.codec.CampaignEventTopics()},
	)
	if err != nil {
		return fmt.Errorf("filter logs for campaign %s blocks [%d,%d]: %w", campaign.ID, fromBlock, toBlock, err)
	}

	slices.SortFunc(logs, func(a, b types.Log) int {
		if c := cmp.Compare(a.BlockNumber, b.BlockNumber); c != 0 {
			return c
		}
		return cmp.Compare(a.Index, b.Index)
	})

	for _, log := range logs {
		ev, err := m.codec.ParseCampaignLog(log)
		if err != nil {
			return fmt.Errorf("parse campaign log (block %d, index %d): %w", log.BlockNumber, log.Index, err)
		}
		if err := m.persistEvent(ctx, campaign, ev, log); err != nil {
			return err
		}
	}
	return nil
}

func (m *Monitor) persistEvent(ctx context.Context, campaign *domain.Campaign, ev *domain.CampaignEvent, log types.Log) error {
	switch ev.Type {
	case domain.CampaignEventDonation:
		err := m.store.RecordDonation(ctx, domain.Donation{
			CampaignID:   campaign.ID,
			DonorAddress: ev.Donor,
			Amount:       ev.Amount,
			BlockNumber:  log.BlockNumber,
			TxHash:       log.TxHash,
			LogIndex:     log.Index,
		})
		if err != nil {
			return fmt.Errorf("record donation: %w", err)
		}
		return nil

	case domain.CampaignEventNewMatchingDonor:
		err := m.store.RecordNewMatchingDonor(ctx, domain.MatchingDonor{
			CampaignID:      campaign.ID,
			DonorAddress:    ev.Donor,
			CommittedAmount: ev.Amount,
			Status:          domain.MatchingStatusInProgress,
			BlockNumber:     log.BlockNumber,
			TxHash:          log.TxHash,
		})
		if err != nil {
			return fmt.Errorf("record new matching donor: %w", err)
		}
		return nil

	case domain.CampaignEventEnded:
		if err := m.store.MarkCampaignEnded(ctx, campaign.ID); err != nil {
			return fmt.Errorf("mark campaign ended: %w", err)
		}
		campaign.Status = domain.CampaignStatusEnded
		return nil

	case domain.CampaignEventMatchingSettled:
		// Our own settlements are recorded and minted directly from the
		// transaction receipt; scanning only reconciles settlements submitted
		// by third parties and keeps the cursor moving past their logs.
		if err := m.store.RecordMatchingSettlement(ctx, campaign.ID, ev.MatchingDonor, ev.Matched, ev.Refunded); err != nil {
			return fmt.Errorf("record matching settlement: %w", err)
		}
		return nil

	default:
		return fmt.Errorf("unknown campaign event type %q", ev.Type)
	}
}
