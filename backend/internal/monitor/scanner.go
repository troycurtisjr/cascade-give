package monitor

import (
	"context"
	"fmt"
	"math/big"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

const defaultBatchSize = 100

// MintJob describes a Matching Donor settlement that requires Impact NFT minting.
type MintJob struct {
	CampaignID     string
	MatchingDonor  common.Address
	MatchedAmount  *big.Int
}

// Scanner ingests Campaign contract event logs in batched block ranges,
// persisting them idempotently and advancing the campaign scan cursor only
// after every event in a batch is stored.
type Scanner struct {
	chain      Chain
	codec      domain.ContractCodec
	store      domain.Store
	batchSize  uint64

	// onMatchingSettled is invoked after a MatchingDonationSettled event is
	// persisted, to trigger Impact NFT minting for the (campaign, matchingDonor).
	onMatchingSettled func(ctx context.Context, job MintJob) error
}

// NewScanner constructs a Scanner. batchSize of zero defaults to defaultBatchSize.
func NewScanner(chain Chain, codec domain.ContractCodec, store domain.Store, batchSize uint64) *Scanner {
	if batchSize == 0 {
		batchSize = defaultBatchSize
	}
	return &Scanner{
		chain:     chain,
		codec:     codec,
		store:     store,
		batchSize: batchSize,
	}
}

// SetOnMatchingSettled registers the callback invoked when a settled matching
// donation requires Impact NFT minting.
func (s *Scanner) SetOnMatchingSettled(fn func(ctx context.Context, job MintJob) error) {
	s.onMatchingSettled = fn
}

// ScanCampaign scans [campaign.LastScannedBlock+1 .. head.Number] in batches of
// batchSize, decoding Campaign events and persisting them. The scan cursor is
// advanced to the end of each batch only after all events in that batch are
// persisted. Processing stops once the cursor catches up to head.Number.
func (s *Scanner) ScanCampaign(ctx context.Context, campaign *domain.Campaign) error {
	head, err := s.chain.LatestBlockHeader(ctx)
	if err != nil {
		return fmt.Errorf("latest block header: %w", err)
	}

	nextBlock := campaign.LastScannedBlock + 1
	for nextBlock <= head.Number {
		toBlock := nextBlock + s.batchSize - 1
		if toBlock > head.Number {
			toBlock = head.Number
		}
		if err := s.scanBatch(ctx, campaign, nextBlock, toBlock); err != nil {
			return err
		}
		// Advance the cursor only after all events in the batch are persisted.
		if err := s.store.UpdateCampaignScanCursor(ctx, campaign.ID, toBlock); err != nil {
			return fmt.Errorf("update scan cursor for campaign %s: %w", campaign.ID, err)
		}
		nextBlock = toBlock + 1
	}
	return nil
}

// scanBatch decodes and persists every Campaign event logged in [fromBlock, toBlock].
func (s *Scanner) scanBatch(ctx context.Context, campaign *domain.Campaign, fromBlock, toBlock uint64) error {
	logs, err := s.chain.FilterLogs(ctx,
		[]common.Address{campaign.ContractAddress},
		fromBlock, toBlock,
		[][]common.Hash{s.codec.CampaignEventTopics()},
	)
	if err != nil {
		return fmt.Errorf("filter logs for campaign %s blocks [%d,%d]: %w", campaign.ID, fromBlock, toBlock, err)
	}

	// Process logs in canonical chain order for deterministic attribution.
	sortLogs(logs)

	for _, log := range logs {
		ev, err := s.codec.ParseCampaignLog(log)
		if err != nil {
			return fmt.Errorf("parse campaign log (block %d, index %d): %w", log.BlockNumber, log.Index, err)
		}
		if err := s.persistEvent(ctx, campaign, ev, log); err != nil {
			return err
		}
	}
	return nil
}

// persistEvent stores a single decoded event and triggers minting on settlement.
func (s *Scanner) persistEvent(ctx context.Context, campaign *domain.Campaign, ev *domain.CampaignEvent, log types.Log) error {
	switch ev.Type {
	case domain.CampaignEventDonation:
		donation := domain.Donation{
			CampaignID:   campaign.ID,
			DonorAddress: ev.Donor,
			Amount:       ev.Amount,
			BlockNumber:  log.BlockNumber,
			TxHash:       log.TxHash,
			LogIndex:     log.Index,
		}
		if err := s.store.RecordDonation(ctx, donation); err != nil {
			return fmt.Errorf("record donation: %w", err)
		}
		return nil

	case domain.CampaignEventNewMatchingDonor:
		md := domain.MatchingDonor{
			CampaignID:      campaign.ID,
			DonorAddress:    ev.Donor,
			CommittedAmount: ev.Amount,
			Status:          domain.MatchingStatusInProgress,
			BlockNumber:     log.BlockNumber,
			TxHash:          log.TxHash,
		}
		if err := s.store.RecordNewMatchingDonor(ctx, md); err != nil {
			return fmt.Errorf("record new matching donor: %w", err)
		}
		return nil

	case domain.CampaignEventEnded:
		if err := s.store.MarkCampaignEnded(ctx, campaign.ID); err != nil {
			return fmt.Errorf("mark campaign ended: %w", err)
		}
		return nil

	case domain.CampaignEventMatchingSettled:
		if err := s.store.RecordMatchingSettlement(ctx, campaign.ID, ev.MatchingDonor, ev.Matched, ev.Refunded); err != nil {
			return fmt.Errorf("record matching settlement: %w", err)
		}
		// Trigger Impact NFT minting when the settlement unlocked matching funds.
		if ev.Matched != nil && ev.Matched.Sign() > 0 && s.onMatchingSettled != nil {
			job := MintJob{
				CampaignID:   campaign.ID,
				MatchingDonor: ev.MatchingDonor,
				MatchedAmount: ev.Matched,
			}
			if err := s.onMatchingSettled(ctx, job); err != nil {
				return fmt.Errorf("mint impact NFTs for campaign %s donor %s: %w", campaign.ID, ev.MatchingDonor.Hex(), err)
			}
		}
		return nil

	default:
		return fmt.Errorf("unknown campaign event type %q", ev.Type)
	}
}

// sortLogs orders logs by (BlockNumber ASC, Index ASC) for deterministic processing.
func sortLogs(logs []types.Log) {
	for i := 0; i < len(logs); i++ {
		for j := i + 1; j < len(logs); j++ {
			if logs[j].BlockNumber < logs[i].BlockNumber ||
				(logs[j].BlockNumber == logs[i].BlockNumber && logs[j].Index < logs[i].Index) {
				logs[i], logs[j] = logs[j], logs[i]
			}
		}
	}
}
