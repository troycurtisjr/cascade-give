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

	if err := store.CreateOrganization(ctx, nil); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("CreateOrganization(nil) = %v, want ErrValidation", err)
	}

	if err := store.CreateOrganization(ctx, &domain.Organization{Name: "Only Name"}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("CreateOrganization(incomplete) = %v, want ErrValidation", err)
	}

	if _, err := store.GetOrganization(ctx, "not-a-uuid"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("GetOrganization(not-a-uuid) = %v, want ErrNotFound", err)
	}

	if _, err := store.GetOrganizationByTokenHash(ctx, "   "); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("GetOrganizationByTokenHash(blank) = %v, want ErrNotFound", err)
	}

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

	if _, err := store.GetCampaign(ctx, "not-a-uuid"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("GetCampaign(not-a-uuid) = %v, want ErrNotFound", err)
	}

	if _, err := store.ListCampaigns(ctx, domain.CampaignFilter{Status: domain.CampaignStatus("bad")}); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("ListCampaigns(bad status) = %v, want ErrValidation", err)
	}

	nonUUIDOrgCampaigns, err := store.ListCampaigns(ctx, domain.CampaignFilter{OrgID: "not-a-uuid"})
	if err != nil || len(nonUUIDOrgCampaigns) != 0 {
		t.Fatalf("ListCampaigns(non-uuid org) = (%v, %v), want ([], nil)", nonUUIDOrgCampaigns, err)
	}

	if err := store.UpdateCampaignScanCursor(ctx, uuid.NewString(), uint64(math.MaxInt64)+1); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("UpdateCampaignScanCursor(overflow) = %v, want ErrValidation", err)
	}

	if err := store.UpdateCampaignScanCursor(ctx, "not-a-uuid", 10); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("UpdateCampaignScanCursor(not-a-uuid) = %v, want ErrNotFound", err)
	}

	if err := store.MarkCampaignEnded(ctx, "not-a-uuid"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("MarkCampaignEnded(not-a-uuid) = %v, want ErrNotFound", err)
	}
}
