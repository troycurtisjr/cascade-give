package monitor

import (
	"context"
	"crypto/ecdsa"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// Monitor polls the chain on a configurable cadence, scanning per-campaign
// event logs, settling past-endTime campaigns, and minting Impact NFTs for
// settled matching donations.
type Monitor struct {
	store        domain.Store
	codec        domain.ContractCodec
	chain        Chain
	pollInterval time.Duration
	logger       *slog.Logger
}

// NewMonitor constructs a Monitor. A non-positive pollInterval defaults to 5 seconds.
func NewMonitor(store domain.Store, codec domain.ContractCodec, chain Chain, pollInterval time.Duration, logger *slog.Logger) *Monitor {
	if pollInterval <= 0 {
		pollInterval = 5 * time.Second
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Monitor{
		store:        store,
		codec:        codec,
		chain:        chain,
		pollInterval: pollInterval,
		logger:       logger,
	}
}

// Run ticks on the monitor's pollInterval until ctx is cancelled, executing an
// immediate monitoring cycle on startup before waiting for the first tick.
func (m *Monitor) Run(ctx context.Context) error {
	ticker := time.NewTicker(m.pollInterval)
	defer ticker.Stop()

	if err := m.PollOnce(ctx); err != nil {
		m.logger.Warn("initial scan failed", "err", err)
	}

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if err := m.PollOnce(ctx); err != nil {
				m.logger.Warn("scan cycle failed", "err", err)
			}
		}
	}
}

// PollOnce performs a single monitoring cycle: fetch the latest block header,
// scan all active/scan-pending campaigns up to head, and settle any campaign
// whose endTime has passed.
func (m *Monitor) PollOnce(ctx context.Context) error {
	head, err := m.chain.LatestBlockHeader(ctx)
	if err != nil {
		return fmt.Errorf("latest block header: %w", err)
	}

	campaigns, err := m.store.ListActiveOrScanPendingCampaigns(ctx)
	if err != nil {
		return fmt.Errorf("list active or scan-pending campaigns: %w", err)
	}

	for i := range campaigns {
		campaign := &campaigns[i]
		if err := m.scanCampaign(ctx, campaign, head.Number); err != nil {
			m.logger.Warn("scan campaign failed", "campaign", campaign.ID, "err", err)
			continue
		}
		if err := m.settleIfDue(ctx, campaign, head); err != nil {
			m.logger.Warn("settle campaign failed", "campaign", campaign.ID, "err", err)
		}
	}
	return nil
}

func (m *Monitor) orgPrivateKey(ctx context.Context, orgID string) (*ecdsa.PrivateKey, error) {
	org, err := m.store.GetOrganization(ctx, orgID)
	if err != nil {
		return nil, fmt.Errorf("get organization %s: %w", orgID, err)
	}
	hexKey := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(org.PrivateKeyHex), "0x"), "0X")
	key, err := crypto.HexToECDSA(hexKey)
	if err != nil {
		return nil, fmt.Errorf("decode organization private key: %w", err)
	}
	return key, nil
}
