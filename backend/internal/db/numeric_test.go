package db_test

import (
	"context"
	"errors"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/troycurtisjr/cascade-give/internal/db"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

func TestUint256Conversion(t *testing.T) {
	zero := big.NewInt(0)
	oneEther, _ := new(big.Int).SetString("1000000000000000000", 10)
	largeTokens, _ := new(big.Int).SetString("99999999999999999999999999999999999999", 10)
	maxU256 := db.MaxUint256()

	validCases := []struct {
		name string
		val  *big.Int
		want string
	}{
		{name: "zero", val: zero, want: "0"},
		{name: "1e18 base units", val: oneEther, want: "1000000000000000000"},
		{name: "large token amount > 1e18", val: largeTokens, want: "99999999999999999999999999999999999999"},
		{name: "max uint256 (78 digits)", val: maxU256, want: "115792089237316195423570985008687907853269984665640564039457584007913129639935"},
	}

	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			encoded, err := db.FormatUint256(tc.val)
			if err != nil {
				t.Fatalf("FormatUint256(%v) unexpected error: %v", tc.val, err)
			}
			if encoded != tc.want {
				t.Fatalf("FormatUint256(%v) = %q, want %q", tc.val, encoded, tc.want)
			}

			decoded, err := db.ParseUint256(encoded)
			if err != nil {
				t.Fatalf("ParseUint256(%q) unexpected error: %v", encoded, err)
			}
			if decoded.Cmp(tc.val) != 0 {
				t.Fatalf("ParseUint256(%q) = %s, want %s", encoded, decoded.String(), tc.val.String())
			}
		})
	}

	t.Run("rejects invalid FormatUint256 inputs", func(t *testing.T) {
		overflow := new(big.Int).Add(db.MaxUint256(), big.NewInt(1))
		invalid := []*big.Int{
			nil,
			big.NewInt(-1),
			overflow,
		}
		for _, v := range invalid {
			if _, err := db.FormatUint256(v); !errors.Is(err, domain.ErrValidation) {
				t.Fatalf("FormatUint256(%v) error = %v, want ErrValidation", v, err)
			}
		}
	})

	t.Run("rejects invalid ParseUint256 inputs", func(t *testing.T) {
		overflow := new(big.Int).Add(db.MaxUint256(), big.NewInt(1)).Text(10)
		invalid := []string{
			"",
			"-1",
			"+10",
			" 42",
			"42 ",
			"12.34",
			"1e18",
			"0x10",
			"abc",
			overflow,
		}
		for _, s := range invalid {
			if _, err := db.ParseUint256(s); !errors.Is(err, domain.ErrValidation) {
				t.Fatalf("ParseUint256(%q) error = %v, want ErrValidation", s, err)
			}
		}
	})

	t.Run("optional uint256 helpers", func(t *testing.T) {
		optStr, err := db.FormatOptionalUint256(nil)
		if err != nil || optStr != nil {
			t.Fatalf("FormatOptionalUint256(nil) = (%v, %v), want (nil, nil)", optStr, err)
		}
		optVal, err := db.ParseOptionalUint256(nil)
		if err != nil || optVal != nil {
			t.Fatalf("ParseOptionalUint256(nil) = (%v, %v), want (nil, nil)", optVal, err)
		}

		optStr, err = db.FormatOptionalUint256(oneEther)
		if err != nil || optStr == nil || *optStr != "1000000000000000000" {
			t.Fatalf("FormatOptionalUint256(1e18) = (%v, %v)", optStr, err)
		}
		optVal, err = db.ParseOptionalUint256(optStr)
		if err != nil || optVal.Cmp(oneEther) != 0 {
			t.Fatalf("ParseOptionalUint256(1e18) = (%v, %v)", optVal, err)
		}
	})

	t.Run("arbitrary precision ParseBigInt supports sums above uint256", func(t *testing.T) {
		hugeSum := new(big.Int).Mul(db.MaxUint256(), big.NewInt(3))
		parsed, err := db.ParseBigInt(hugeSum.Text(10))
		if err != nil {
			t.Fatalf("ParseBigInt unexpected error: %v", err)
		}
		if parsed.Cmp(hugeSum) != 0 {
			t.Fatalf("ParseBigInt = %s, want %s", parsed, hugeSum)
		}
	})
}

func TestAddressAndHashNormalization(t *testing.T) {
	mixedCase := "0xAb5801a7D398351b8bE11C439e05C5B3259aeC9B"
	wantLower := strings.ToLower(mixedCase)

	norm, err := db.NormalizeAddressHex(mixedCase)
	if err != nil {
		t.Fatalf("NormalizeAddressHex(%q) error: %v", mixedCase, err)
	}
	if norm != wantLower {
		t.Fatalf("NormalizeAddressHex = %q, want %q", norm, wantLower)
	}

	addr, err := db.ParseAddress(mixedCase)
	if err != nil {
		t.Fatalf("ParseAddress(%q) error: %v", mixedCase, err)
	}
	if db.NormalizeAddress(addr) != wantLower {
		t.Fatalf("NormalizeAddress = %q, want %q", db.NormalizeAddress(addr), wantLower)
	}

	for _, bad := range []string{"", "Ab5801a7D398351b8bE11C439e05C5B3259aeC9B", "0x1234", "0xGGGG01a7D398351b8bE11C439e05C5B3259aeC9B"} {
		if _, err := db.ParseAddress(bad); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("ParseAddress(%q) error = %v, want ErrValidation", bad, err)
		}
	}

	txHash := common.HexToHash("0xABCDEF0123456789ABCDEF0123456789ABCDEF0123456789ABCDEF0123456789")
	normHash := db.NormalizeHash(txHash)
	if normHash != strings.ToLower(txHash.Hex()) {
		t.Fatalf("NormalizeHash = %q, want %q", normHash, strings.ToLower(txHash.Hex()))
	}
	parsedHash, err := db.ParseHash(txHash.Hex())
	if err != nil || parsedHash != txHash {
		t.Fatalf("ParseHash(%q) = (%v, %v)", txHash.Hex(), parsedHash, err)
	}
	for _, bad := range []string{"", "0x1234", strings.TrimPrefix(txHash.Hex(), "0x")} {
		if _, err := db.ParseHash(bad); !errors.Is(err, domain.ErrValidation) {
			t.Fatalf("ParseHash(%q) error = %v, want ErrValidation", bad, err)
		}
	}
}

func TestEmbeddedMigrationSchema(t *testing.T) {
	if err := db.Migrate(context.Background(), nil); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("Migrate(nil) error = %v, want ErrValidation", err)
	}

	sqlText, err := db.MigrationSQL("001_init.sql")
	if err != nil {
		t.Fatalf("MigrationSQL(001_init.sql): %v", err)
	}

	requiredFragments := []string{
		"CREATE TABLE IF NOT EXISTS organizations",
		"CREATE TABLE IF NOT EXISTS campaigns",
		"CREATE TABLE IF NOT EXISTS donations",
		"CREATE TABLE IF NOT EXISTS matching_donors",
		"CREATE TABLE IF NOT EXISTS impact_nfts",
		"NUMERIC(78, 0)",
		"UNIQUE (tx_hash, log_index)",
		"UNIQUE (campaign_id, donor_address)",
		"UNIQUE (campaign_id, token_id)",
		"idx_campaigns_org_id",
		"idx_campaigns_status",
		"idx_donations_campaign_block_log",
		"idx_impact_nfts_campaign_donor",
	}
	for _, frag := range requiredFragments {
		if !strings.Contains(sqlText, frag) {
			t.Fatalf("001_init.sql missing expected fragment %q", frag)
		}
	}
}
