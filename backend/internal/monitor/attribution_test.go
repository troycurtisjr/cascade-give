package monitor_test

import (
	"math/big"
	"testing"

	"github.com/ethereum/go-ethereum/common"

	"github.com/troycurtisjr/cascade-give/internal/domain"
	"github.com/troycurtisjr/cascade-give/internal/monitor"
)

var (
	donor1 = common.HexToAddress("0x00000000000000000000000000000000000000d1")
	donor2 = common.HexToAddress("0x00000000000000000000000000000000000000d2")
	donor3 = common.HexToAddress("0x00000000000000000000000000000000000000d3")
)

func donation(donor common.Address, amount int64, block uint64, logIndex uint) domain.Donation {
	return domain.Donation{DonorAddress: donor, Amount: big.NewInt(amount), BlockNumber: block, LogIndex: logIndex}
}

type wantAttr struct {
	donor  common.Address
	amount string
}

func assertAttributions(t *testing.T, got []monitor.CascadeAttribution, want []wantAttr) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d attributions %v, want %d %v", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i].Donor != want[i].donor || got[i].ImpactAmount.String() != want[i].amount {
			t.Errorf("attribution[%d] = (%s, %s), want (%s, %s)",
				i, got[i].Donor.Hex(), got[i].ImpactAmount, want[i].donor.Hex(), want[i].amount)
		}
	}
}

func TestComputeCascadeAttributionsDesignExample(t *testing.T) {
	donations := []domain.Donation{
		donation(donor1, 60, 10, 0),
		donation(donor2, 60, 11, 0),
	}

	// Matching Donor A: 100 matched → (D1, 60), (D2, 40).
	assertAttributions(t, monitor.ComputeCascadeAttributions(donations, big.NewInt(100)), []wantAttr{
		{donor1, "60"}, {donor2, "40"},
	})
	// Matching Donor B: 50 matched → (D1, 50) only.
	assertAttributions(t, monitor.ComputeCascadeAttributions(donations, big.NewInt(50)), []wantAttr{
		{donor1, "50"},
	})
}

func TestComputeCascadeAttributionsAggregatesRepeatDonors(t *testing.T) {
	donations := []domain.Donation{
		donation(donor1, 30, 5, 0),
		donation(donor2, 50, 5, 1),
		donation(donor1, 40, 6, 0),
		donation(donor3, 10, 7, 0),
	}
	// Walk: D1 30 (rem 70), D2 50 (rem 20), D1 20 (rem 0) → D1 50, D2 50; D3 unmatched.
	assertAttributions(t, monitor.ComputeCascadeAttributions(donations, big.NewInt(100)), []wantAttr{
		{donor1, "50"}, {donor2, "50"},
	})
}

func TestComputeCascadeAttributionsSortsChronologically(t *testing.T) {
	donations := []domain.Donation{
		donation(donor3, 100, 9, 0),
		donation(donor2, 100, 4, 3),
		donation(donor1, 100, 4, 1),
	}
	original := append([]domain.Donation(nil), donations...)

	assertAttributions(t, monitor.ComputeCascadeAttributions(donations, big.NewInt(150)), []wantAttr{
		{donor1, "100"}, {donor2, "50"},
	})
	for i := range donations {
		if donations[i].DonorAddress != original[i].DonorAddress || donations[i].BlockNumber != original[i].BlockNumber {
			t.Fatalf("input slice was mutated at index %d", i)
		}
	}
}

func TestComputeCascadeAttributionsMatchedExceedsDonations(t *testing.T) {
	donations := []domain.Donation{donation(donor1, 10, 1, 0), donation(donor2, 15, 2, 0)}
	assertAttributions(t, monitor.ComputeCascadeAttributions(donations, big.NewInt(1000)), []wantAttr{
		{donor1, "10"}, {donor2, "15"},
	})
}

func TestComputeCascadeAttributionsEmptyInputs(t *testing.T) {
	donations := []domain.Donation{donation(donor1, 10, 1, 0)}
	if got := monitor.ComputeCascadeAttributions(donations, nil); len(got) != 0 {
		t.Errorf("nil matched: got %v", got)
	}
	if got := monitor.ComputeCascadeAttributions(donations, big.NewInt(0)); len(got) != 0 {
		t.Errorf("zero matched: got %v", got)
	}
	if got := monitor.ComputeCascadeAttributions(nil, big.NewInt(10)); len(got) != 0 {
		t.Errorf("no donations: got %v", got)
	}
}

func TestComputeCascadeAttributionsDoesNotMutateAmounts(t *testing.T) {
	matched := big.NewInt(25)
	donations := []domain.Donation{donation(donor1, 20, 1, 0), donation(donor2, 20, 2, 0)}
	got := monitor.ComputeCascadeAttributions(donations, matched)
	assertAttributions(t, got, []wantAttr{{donor1, "20"}, {donor2, "5"}})

	if matched.Int64() != 25 || donations[0].Amount.Int64() != 20 || donations[1].Amount.Int64() != 20 {
		t.Fatalf("inputs mutated: matched=%s d0=%s d1=%s", matched, donations[0].Amount, donations[1].Amount)
	}
	got[0].ImpactAmount.SetInt64(999)
	if donations[0].Amount.Int64() != 20 {
		t.Fatal("attribution aliases donation amount")
	}
}

func TestComputeCascadeAttributionsUint256Precision(t *testing.T) {
	maxUint256 := new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))
	half := new(big.Int).Rsh(maxUint256, 1)
	donations := []domain.Donation{
		{DonorAddress: donor1, Amount: half, BlockNumber: 1},
		{DonorAddress: donor2, Amount: half, BlockNumber: 2},
	}
	matched := new(big.Int).Sub(maxUint256, big.NewInt(7))
	remainder := new(big.Int).Sub(matched, half)

	assertAttributions(t, monitor.ComputeCascadeAttributions(donations, matched), []wantAttr{
		{donor1, half.String()}, {donor2, remainder.String()},
	})
}
