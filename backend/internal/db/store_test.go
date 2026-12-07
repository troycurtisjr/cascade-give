package db_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/google/uuid"
	"github.com/troycurtisjr/cascade-give/internal/db"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

func TestOrganizationAndCampaignValidation(t *testing.T) {
	ctx := context.Background()
	store := db.NewPostgresStore(nil)

	t.Run("CreateOrganization validation", func(t *testing.T) {
		if err := store.CreateOrganization(ctx, nil); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("CreateOrganization(nil) = %v, want ErrValidation", err)
		}
		if err := store.CreateOrganization(ctx, &domain.Organization{Name: "Only Name"}); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("CreateOrganization(incomplete) = %v, want ErrValidation", err)
		}
	})

	t.Run("GetOrganization not found", func(t *testing.T) {
		if _, err := store.GetOrganization(ctx, "not-a-uuid"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("GetOrganization(not-a-uuid) = %v, want ErrNotFound", err)
		}
	})

	t.Run("GetOrganizationByTokenHash not found", func(t *testing.T) {
		if _, err := store.GetOrganizationByTokenHash(ctx, "   "); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("GetOrganizationByTokenHash(blank) = %v, want ErrNotFound", err)
		}
	})

	t.Run("CreateCampaign validation", func(t *testing.T) {
		if err := store.CreateCampaign(ctx, &domain.Campaign{
			OrgID:              uuid.NewString(),
			Name:               "Camp",
			Description:        "Desc",
			TokenAddress:       common.HexToAddress("0x1111111111111111111111111111111111111111"),
			BeneficiaryAddress: common.HexToAddress("0x2222222222222222222222222222222222222222"),
			ContractAddress:    common.HexToAddress("0x3333333333333333333333333333333333333333"),
			NFTContractAddress: common.HexToAddress("0x4444444444444444444444444444444444444444"),
			EndTime:            time.Now().Add(time.Hour),
			Status:             domain.CampaignStatus("invalid"),
		}); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("CreateCampaign(invalid status) = %v, want ErrValidation", err)
		}
	})

	t.Run("GetCampaign not found", func(t *testing.T) {
		if _, err := store.GetCampaign(ctx, "not-a-uuid"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("GetCampaign(not-a-uuid) = %v, want ErrNotFound", err)
		}
	})

	t.Run("ListCampaigns validation", func(t *testing.T) {
		if _, err := store.ListCampaigns(ctx, domain.CampaignFilter{Status: domain.CampaignStatus("bad")}); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("ListCampaigns(bad status) = %v, want ErrValidation", err)
		}
	})

	t.Run("ListCampaigns non-uuid org", func(t *testing.T) {
		nonUUIDOrgCampaigns, err := store.ListCampaigns(ctx, domain.CampaignFilter{OrgID: "not-a-uuid"})
		if err != nil || len(nonUUIDOrgCampaigns) != 0 {
			t.Fatalf("ListCampaigns(non-uuid org) = (%v, %v), want ([], nil)", nonUUIDOrgCampaigns, err)
		}
	})

	t.Run("UpdateCampaignScanCursor overflow", func(t *testing.T) {
		if err := store.UpdateCampaignScanCursor(ctx, uuid.NewString(), uint64(math.MaxInt64)+1); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("UpdateCampaignScanCursor(overflow) = %v, want ErrValidation", err)
		}
	})

	t.Run("UpdateCampaignScanCursor not found", func(t *testing.T) {
		if err := store.UpdateCampaignScanCursor(ctx, "not-a-uuid", 10); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("UpdateCampaignScanCursor(not-a-uuid) = %v, want ErrNotFound", err)
		}
	})

	t.Run("MarkCampaignEnded not found", func(t *testing.T) {
		if err := store.MarkCampaignEnded(ctx, "not-a-uuid"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("MarkCampaignEnded(not-a-uuid) = %v, want ErrNotFound", err)
		}
	})
}
