package db

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

var maxUint256 = new(big.Int).Sub(new(big.Int).Lsh(big.NewInt(1), 256), big.NewInt(1))

// MaxUint256 returns a new *big.Int set to 2^256 - 1.
func MaxUint256() *big.Int {
	return new(big.Int).Set(maxUint256)
}

// FormatUint256 validates that v is a non-nil integer in [0, 2^256-1] and formats it
// as an exact base-10 integer string suitable for Postgres NUMERIC(78, 0) storage.
func FormatUint256(v *big.Int) (string, error) {
	if v == nil {
		return "", fmt.Errorf("nil uint256 value: %w", domain.ErrValidation)
	}
	if v.Sign() < 0 {
		return "", fmt.Errorf("negative uint256 value %s: %w", v.String(), domain.ErrValidation)
	}
	if v.BitLen() > 256 {
		return "", fmt.Errorf("uint256 overflow (%d bits): %w", v.BitLen(), domain.ErrValidation)
	}
	return v.Text(10), nil
}

// FormatOptionalUint256 formats a nullable *big.Int for nullable NUMERIC(78, 0) columns.
func FormatOptionalUint256(v *big.Int) (*string, error) {
	if v == nil {
		return nil, nil
	}
	s, err := FormatUint256(v)
	if err != nil {
		return nil, err
	}
	return &s, nil
}

// ParseUint256 parses an exact base-10 integer string from NUMERIC(78, 0) into a *big.Int
// within the [0, 2^256-1] range.
func ParseUint256(s string) (*big.Int, error) {
	v, err := ParseBigInt(s)
	if err != nil {
		return nil, err
	}
	if v.BitLen() > 256 {
		return nil, fmt.Errorf("uint256 overflow in %q (%d bits): %w", s, v.BitLen(), domain.ErrValidation)
	}
	return v, nil
}

// ParseOptionalUint256 parses a nullable base-10 integer string into a *big.Int.
func ParseOptionalUint256(s *string) (*big.Int, error) {
	if s == nil {
		return nil, nil
	}
	return ParseUint256(*s)
}

// ParseBigInt parses an exact non-negative base-10 integer string of arbitrary precision
// (used for NUMERIC rollup sums that may aggregate multiple uint256 values).
func ParseBigInt(s string) (*big.Int, error) {
	if len(s) == 0 {
		return nil, fmt.Errorf("empty integer string: %w", domain.ErrValidation)
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return nil, fmt.Errorf("invalid base-10 integer %q: %w", s, domain.ErrValidation)
		}
	}
	v, ok := new(big.Int).SetString(s, 10)
	if !ok {
		return nil, fmt.Errorf("failed to parse base-10 integer %q: %w", s, domain.ErrValidation)
	}
	return v, nil
}

// NormalizeAddress returns the canonical lowercase 0x-prefixed 20-byte hex representation
// of addr used across all Postgres writes and queries.
func NormalizeAddress(addr common.Address) string {
	return strings.ToLower(addr.Hex())
}

// ParseAddress parses and validates a 0x-prefixed 20-byte hex Ethereum address.
func ParseAddress(s string) (common.Address, error) {
	if len(s) != 42 || (s[:2] != "0x" && s[:2] != "0X") || !common.IsHexAddress(s) {
		return common.Address{}, fmt.Errorf("invalid ethereum address %q: %w", s, domain.ErrValidation)
	}
	return common.HexToAddress(s), nil
}

// NormalizeAddressHex validates a 0x-prefixed Ethereum address string and returns its
// canonical lowercase hex representation.
func NormalizeAddressHex(s string) (string, error) {
	addr, err := ParseAddress(s)
	if err != nil {
		return "", err
	}
	return NormalizeAddress(addr), nil
}

// NormalizeHash returns the canonical lowercase 0x-prefixed 32-byte hex representation of h.
func NormalizeHash(h common.Hash) string {
	return strings.ToLower(h.Hex())
}

// ParseHash parses and validates a 0x-prefixed 32-byte hex transaction hash.
func ParseHash(s string) (common.Hash, error) {
	if len(s) != 66 || (s[:2] != "0x" && s[:2] != "0X") || !isHexDigits(s[2:]) {
		return common.Hash{}, fmt.Errorf("invalid transaction hash %q: %w", s, domain.ErrValidation)
	}
	return common.HexToHash(s), nil
}

func isHexDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return len(s) > 0
}
