package monitor

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// Monitor polls the chain on a configurable cadence, scanning per-campaign
// event logs, settling past-endTime campaigns, and minting Impact NFTs for
// settled matching donations.
type Monitor struct {
	store        domain.Store
	codec        domain.ContractCodec
	chain        Chain
	scanner      *Scanner
	settler      *Settler
	minter       *Minter
	pollInterval time.Duration
	logger       *slog.Logger
}

// NewMonitor constructs a Monitor. The scanner is wired to the minter so that
// MatchingDonationSettled events discovered during scanning trigger Impact NFT
// minting. pollInterval of zero defaults to 5 seconds.
func NewMonitor(store domain.Store, codec domain.ContractCodec, chain Chain, pollInterval time.Duration, logger *slog.Logger) *Monitor {
	if pollInterval <= 0 {
		pollInterval = 5 * time.Second
	}
	if logger == nil {
		logger = slog.Default()
	}
	scanner := NewScanner(chain, codec, store, 0)
	settler := NewSettler(chain, store)
	minter := NewMinter(chain, store, codec)

	// Wire settlement events discovered while scanning to the minting orchestrator.
	scanner.SetOnMatchingSettled(func(ctx context.Context, job MintJob) error {
		campaign, err := store.GetCampaign(ctx, job.CampaignID)
		if err != nil {
			return fmt.Errorf("get campaign %s: %w", job.CampaignID, err)
		}
		_, err = minter.MintForSettlement(ctx, campaign, job.MatchingDonor, job.MatchedAmount)
		return err
	})

	return &Monitor{
		store:        store,
		codec:        codec,
		chain:        chain,
		scanner:      scanner,
		settler:      settler,
		minter:       minter,
		pollInterval: pollInterval,
		logger:       logger,
	}
}

// Run ticks on the monitor's pollInterval until ctx is cancelled. On each tick
// it fetches the latest block header, scans every active/scan-pending campaign,
// and settles campaigns whose endTime has passed.
func (m *Monitor) Run(ctx context.Context) error {
	ticker := time.NewTicker(m.pollInterval)
	defer ticker.Stop()

	// Perform an immediate scan on startup so the monitor does not wait for the
	// first tick before catching up.
	if err := m.scanAndSettle(ctx); err != nil {
		m.logger.Warn("initial scan failed", "err", err)
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := m.scanAndSettle(ctx); err != nil {
				m.logger.Warn("scan cycle failed", "err", err)
			}
		}
	}
}

// scanAndSettle performs a single monitoring cycle: scan all active campaigns
// up to the current head, then settle any whose endTime has passed.
func (m *Monitor) scanAndSettle(ctx context.Context) error {
	head, err := m.chain.LatestBlockHeader(ctx)
	if err != nil {
		return fmt.Errorf("latest block header: %w", err)
	}

	campaigns, err := m.store.ListActiveOrScanPendingCampaigns(ctx)
	if err != nil {
		return fmt.Errorf("list active or scan-pending campaigns: %w", err)
	}

	for _, campaign := range campaigns {
		campaign := campaign
		if err := m.scanner.ScanCampaign(ctx, &campaign); err != nil {
			// Log and continue with other campaigns rather than aborting the cycle.
			m.logger.Warn("scan campaign failed", "campaign", campaign.ID, "err", err)
			continue
		}

		// Re-fetch the campaign so settlement sees the latest persisted state
		// (e.g. cursor advanced by the scan just performed).
		refreshed, err := m.store.GetCampaign(ctx, campaign.ID)
		if err != nil {
			m.logger.Warn("get campaign failed", "campaign", campaign.ID, "err", err)
			continue
		}

		if _, err := m.settler.SettleIfDue(ctx, refreshed, head); err != nil {
			m.logger.Warn("settle campaign failed", "campaign", campaign.ID, "err", err)
		}
	}
	return nil
}
