package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

const maxRequestBodyBytes = 64 << 10 // 64 KiB

var errNilService = errors.New("service unavailable")

type errorResponse struct {
	Error string `json:"error"`
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeError(w http.ResponseWriter, err error) {
	status, msg := mapError(err)
	writeJSON(w, status, errorResponse{Error: msg})
}

func mapError(err error) (int, string) {
	switch {
	case errors.Is(err, errNilService):
		return http.StatusServiceUnavailable, err.Error()
	case errors.Is(err, domain.ErrValidation):
		return http.StatusBadRequest, err.Error()
	case errors.Is(err, domain.ErrUnauthorized):
		return http.StatusUnauthorized, err.Error()
	case errors.Is(err, domain.ErrForbidden):
		return http.StatusForbidden, err.Error()
	case errors.Is(err, domain.ErrNotFound), errors.Is(err, domain.ErrContractNotFound):
		return http.StatusNotFound, err.Error()
	case errors.Is(err, domain.ErrConflict):
		return http.StatusConflict, err.Error()
	case errors.Is(err, domain.ErrCampaignEnded), errors.Is(err, domain.ErrExecutionReverted):
		return http.StatusUnprocessableEntity, err.Error()
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return http.StatusGatewayTimeout, "request timed out"
	default:
		return http.StatusBadGateway, "upstream error: " + err.Error()
	}
}

// decodeStrictJSON enforces a 64 KiB request body limit, rejects unknown JSON fields,
// requires a top-level JSON object, and ensures no trailing tokens follow the object.
func decodeStrictJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	if r.Body == nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "request body is required"})
		return false
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	br := bufio.NewReader(r.Body)

	firstByte, err := peekFirstNonWhitespace(br)
	if err != nil {
		if errors.Is(err, io.EOF) {
			writeJSON(w, http.StatusBadRequest, errorResponse{Error: "request body must not be empty"})
			return false
		}
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid JSON request body: " + err.Error()})
		return false
	}
	if firstByte != '{' {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "request body must be a single JSON object"})
		return false
	}

	dec := json.NewDecoder(br)
	dec.DisallowUnknownFields()

	if err := dec.Decode(dst); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid JSON request body: " + err.Error()})
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "request body must contain a single JSON object"})
		return false
	}
	return true
}

// decodeOptionalEmptyJSON permits either an empty body or an empty JSON object ({})
// while still enforcing the 64 KiB body limit and rejecting unknown fields or extra tokens.
func decodeOptionalEmptyJSON(w http.ResponseWriter, r *http.Request) bool {
	if r.Body == nil {
		return true
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	br := bufio.NewReader(r.Body)

	firstByte, err := peekFirstNonWhitespace(br)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return true
		}
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid JSON request body: " + err.Error()})
		return false
	}
	if firstByte != '{' {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "request body must be empty or a single JSON object"})
		return false
	}

	dec := json.NewDecoder(br)
	dec.DisallowUnknownFields()

	var empty struct{}
	if err := dec.Decode(&empty); err != nil {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "invalid JSON request body: " + err.Error()})
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, errorResponse{Error: "request body must contain a single JSON object"})
		return false
	}
	return true
}

func peekFirstNonWhitespace(br *bufio.Reader) (byte, error) {
	for {
		b, err := br.ReadByte()
		if err != nil {
			return 0, err
		}
		switch b {
		case ' ', '\t', '\n', '\r':
			continue
		default:
			if err := br.UnreadByte(); err != nil {
				return 0, err
			}
			return b, nil
		}
	}
}

// parsePositiveUint256 parses a strictly positive base-10 integer string bounded by uint256.
func parsePositiveUint256(field, raw string) (*big.Int, error) {
	val, err := parseUint256(field, raw)
	if err != nil {
		return nil, err
	}
	if val.Sign() <= 0 {
		return nil, fmt.Errorf("%w: %s must be a positive base-10 integer string", domain.ErrValidation, field)
	}
	return val, nil
}

// parseUint256 parses a non-negative base-10 integer string bounded by uint256.
func parseUint256(field, raw string) (*big.Int, error) {
	if raw == "" || !isAllDecimalDigits(raw) {
		return nil, fmt.Errorf("%w: %s must be a base-10 integer string", domain.ErrValidation, field)
	}
	val, ok := new(big.Int).SetString(raw, 10)
	if !ok || val.Sign() < 0 || val.BitLen() > 256 {
		return nil, fmt.Errorf("%w: %s exceeds uint256 bounds", domain.ErrValidation, field)
	}
	return val, nil
}

func isAllDecimalDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// parseHexAddress validates a 0x-prefixed 20-byte non-zero Ethereum hex address.
func parseHexAddress(field, raw string) (common.Address, error) {
	if len(raw) != 42 || !strings.HasPrefix(raw, "0x") || !common.IsHexAddress(raw) {
		return common.Address{}, fmt.Errorf("%w: %s must be a 0x-prefixed 20-byte hex address", domain.ErrValidation, field)
	}
	addr := common.HexToAddress(raw)
	if addr == (common.Address{}) {
		return common.Address{}, fmt.Errorf("%w: %s must not be the zero address", domain.ErrValidation, field)
	}
	return addr, nil
}

// parseEndTime parses either an RFC3339 timestamp string or positive Unix seconds (as a JSON number or string).
func parseEndTime(raw json.RawMessage) (time.Time, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return time.Time{}, fmt.Errorf("%w: end_time is required", domain.ErrValidation)
	}

	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return time.Time{}, fmt.Errorf("%w: invalid end_time string", domain.ErrValidation)
		}
		if s == "" {
			return time.Time{}, fmt.Errorf("%w: end_time is required", domain.ErrValidation)
		}
		if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
			if t.Unix() <= 0 {
				return time.Time{}, fmt.Errorf("%w: end_time must be after Unix epoch", domain.ErrValidation)
			}
			return t.UTC(), nil
		}
		if isAllDecimalDigits(s) {
			sec, err := strconv.ParseInt(s, 10, 64)
			if err == nil && sec > 0 {
				return time.Unix(sec, 0).UTC(), nil
			}
		}
		return time.Time{}, fmt.Errorf("%w: end_time must be an RFC3339 timestamp or positive Unix seconds", domain.ErrValidation)
	}

	if isAllDecimalDigits(trimmed) {
		sec, err := strconv.ParseInt(trimmed, 10, 64)
		if err == nil && sec > 0 {
			return time.Unix(sec, 0).UTC(), nil
		}
	}

	return time.Time{}, fmt.Errorf("%w: end_time must be an RFC3339 timestamp or positive Unix seconds", domain.ErrValidation)
}

func bigIntString(v *big.Int) string {
	if v == nil {
		return "0"
	}
	return v.String()
}
