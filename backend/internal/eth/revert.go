package eth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// RevertDecoder decodes raw EVM revert payload bytes into a descriptive error
// wrapping domain.ErrExecutionReverted (compatible with domain.ContractCodec.DecodeRevert).
type RevertDecoder func(data []byte) error

// classifyRPCError inspects an error returned by eth_call or eth_estimateGas.
// Context cancellation/deadline errors are preserved directly; EVM revert errors
// have their revert data extracted and decoded into domain.ErrExecutionReverted.
func (c *Client) classifyRPCError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}

	if revertData, ok := extractRevertData(err); ok {
		return c.decodeRevertBytes(revertData, err)
	}

	if isRevertRPCError(err) {
		return fmt.Errorf("%w: %v", domain.ErrExecutionReverted, err)
	}

	return err
}

// decodeRevertBytes converts raw EVM revert bytes into an error wrapping
// domain.ErrExecutionReverted using the configured RevertDecoder if present,
// falling back to standard Solidity Error(string)/Panic(uint256) unpacking.
func (c *Client) decodeRevertBytes(revertData []byte, cause error) error {
	if errors.Is(cause, domain.ErrExecutionReverted) {
		return cause
	}

	if c.revertDecoder != nil {
		if decoded := c.revertDecoder(bytes.Clone(revertData)); decoded != nil {
			if errors.Is(decoded, domain.ErrExecutionReverted) {
				return decoded
			}
			return fmt.Errorf("%w: %v", domain.ErrExecutionReverted, decoded)
		}
	}

	if len(revertData) > 0 {
		if reason, unpackErr := abi.UnpackRevert(revertData); unpackErr == nil {
			return fmt.Errorf("%w: %s", domain.ErrExecutionReverted, reason)
		}
		if cause != nil {
			return fmt.Errorf("%w: data %s (%v)", domain.ErrExecutionReverted, hexutil.Encode(revertData), cause)
		}
		return fmt.Errorf("%w: data %s", domain.ErrExecutionReverted, hexutil.Encode(revertData))
	}

	if cause != nil {
		return fmt.Errorf("%w: %v", domain.ErrExecutionReverted, cause)
	}
	return domain.ErrExecutionReverted
}

// extractRevertData attempts to extract raw hex-encoded revert bytes from a
// JSON-RPC error implementing rpc.DataError across Geth, Besu, and mock shapes.
func extractRevertData(err error) ([]byte, bool) {
	var dataErr rpc.DataError
	if !errors.As(err, &dataErr) {
		return nil, false
	}

	return parseErrorDataValue(dataErr.ErrorData())
}

func parseErrorDataValue(val any) ([]byte, bool) {
	switch v := val.(type) {
	case nil:
		return nil, false
	case []byte:
		return bytes.Clone(v), true
	case hexutil.Bytes:
		return bytes.Clone([]byte(v)), true
	case string:
		return decodeHexRevertString(v)
	case map[string]any:
		for _, key := range []string{"data", "result", "revertReason"} {
			if nested, exists := v[key]; exists {
				if b, ok := parseErrorDataValue(nested); ok {
					return b, true
				}
			}
		}
		return nil, false
	default:
		return nil, false
	}
}

func decodeHexRevertString(raw string) ([]byte, bool) {
	s := strings.TrimSpace(raw)
	if len(s) >= len("reverted ") && strings.EqualFold(s[:len("reverted ")], "reverted ") {
		s = strings.TrimSpace(s[len("reverted "):])
	}
	if !strings.HasPrefix(s, "0x") && !strings.HasPrefix(s, "0X") {
		return nil, false
	}
	if len(s) == 2 {
		return []byte{}, true
	}
	decoded, err := hexutil.Decode(s)
	if err != nil {
		return nil, false
	}
	return decoded, true
}

func isRevertRPCError(err error) bool {
	if errors.Is(err, domain.ErrExecutionReverted) {
		return true
	}
	var rpcErr rpc.Error
	if errors.As(err, &rpcErr) && rpcErr.ErrorCode() == 3 {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "execution reverted") ||
		strings.Contains(msg, "transaction reverted") ||
		strings.Contains(msg, "vm execution error") ||
		strings.Contains(msg, "always failing transaction") ||
		strings.Contains(msg, "revert")
}
