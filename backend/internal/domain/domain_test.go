package domain_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// Compile-time checks that cross-stream interfaces are assignable and usable from external packages.
var (
	_ domain.Store         = (domain.Store)(nil)
	_ domain.ContractCodec = (domain.ContractCodec)(nil)
	_ domain.Service       = (domain.Service)(nil)
)

func TestStatusValidation(t *testing.T) {
	if !domain.CampaignStatusInProgress.Valid() {
		t.Fatal("expected in_progress CampaignStatus to be valid")
	}
	if !domain.CampaignStatusEnded.Valid() {
		t.Fatal("expected ended CampaignStatus to be valid")
	}
	if domain.CampaignStatus("draft").Valid() {
		t.Fatal("expected unknown CampaignStatus to be invalid")
	}

	if !domain.MatchingStatusInProgress.Valid() {
		t.Fatal("expected in_progress MatchingStatus to be valid")
	}
	if !domain.MatchingStatusSettled.Valid() {
		t.Fatal("expected settled MatchingStatus to be valid")
	}
	if domain.MatchingStatus("cancelled").Valid() {
		t.Fatal("expected unknown MatchingStatus to be invalid")
	}
}

func TestOrganizationOmitsSecretsInJSON(t *testing.T) {
	org := domain.Organization{
		ID:            "2b6f6a3e-9a47-4a51-b9e9-8f4d41f3f101",
		Name:          "Clean Water Fund",
		Mission:       "Safe drinking water access",
		WalletAddress: common.HexToAddress("0x1111111111111111111111111111111111111111"),
		PrivateKeyHex: "deadbeefcafebabe0123456789abcdef0123456789abcdef0123456789abcdef",
		APITokenHash:  "secret-sha256-token-hash",
		CreatedAt:     time.Unix(1700000000, 0).UTC(),
	}

	raw, err := json.Marshal(org)
	if err != nil {
		t.Fatalf("marshal organization: %v", err)
	}
	encoded := string(raw)
	if strings.Contains(encoded, org.PrivateKeyHex) || strings.Contains(encoded, "PrivateKeyHex") || strings.Contains(encoded, "private_key") {
		t.Fatalf("serialized Organization leaked private key field: %s", encoded)
	}
	if strings.Contains(encoded, org.APITokenHash) || strings.Contains(encoded, "APITokenHash") || strings.Contains(encoded, "api_token_hash") {
		t.Fatalf("serialized Organization leaked API token hash field: %s", encoded)
	}
}

func TestSentinelErrorsAreDistinctAndWrappable(t *testing.T) {
	sentinels := []error{
		domain.ErrNotFound,
		domain.ErrUnauthorized,
		domain.ErrForbidden,
		domain.ErrValidation,
		domain.ErrConflict,
		domain.ErrCampaignEnded,
		domain.ErrContractNotFound,
		domain.ErrExecutionReverted,
	}

	for i, target := range sentinels {
		wrapped := fmt.Errorf("context: %w", target)
		if !errors.Is(wrapped, target) {
			t.Fatalf("expected wrapped error %v to match %v", wrapped, target)
		}
		for j, other := range sentinels {
			if i != j && errors.Is(wrapped, other) {
				t.Fatalf("sentinel error %v unexpectedly matched %v", target, other)
			}
		}
	}
}

