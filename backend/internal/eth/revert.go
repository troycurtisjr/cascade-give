package eth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/rpc"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// classifyRPCError inspects an error returned by an EVM JSON-RPC call. Context
// cancellation/deadline errors are preserved directly; EVM revert errors have
// their revert payload extracted and decoded into domain.ErrExecutionReverted.
func (c *Client) classifyRPCError(err error) error {
	if err == nil || errors.Is(err, domain.ErrExecutionReverted) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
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

func (c *Client) decodeRevertBytes(revertData []byte, cause error) error {
	if c.revertDecoder != nil {
		if decoded := c.revertDecoder(revertData); decoded != nil {
			if errors.Is(decoded, domain.ErrExecutionReverted) {
				return decoded
			}
			return fmt.Errorf("%w: %v", domain.ErrExecutionReverted, decoded)
		}
	}
	if len(revertData) > 0 {
		if reason, err := abi.UnpackRevert(revertData); err == nil {
			return fmt.Errorf("%w: %s", domain.ErrExecutionReverted, reason)
		}
		return fmt.Errorf("%w: data %s (%v)", domain.ErrExecutionReverted, hexutil.Encode(revertData), cause)
	}
	return fmt.Errorf("%w: %v", domain.ErrExecutionReverted, cause)
}

func extractRevertData(err error) ([]byte, bool) {
	var dataErr rpc.DataError
	if !errors.As(err, &dataErr) {
		return nil, false
	}
	switch v := dataErr.ErrorData().(type) {
	case string:
		return decodeHexBytes(v)
	case map[string]any:
		if raw, ok := v["data"].(string); ok {
			return decodeHexBytes(raw)
		}
	}
	return nil, false
}

func decodeHexBytes(raw string) ([]byte, bool) {
	s := strings.TrimSpace(raw)
	if s == "0x" || s == "0X" {
		return nil, true
	}
	decoded, err := hexutil.Decode(s)
	if err != nil {
		return nil, false
	}
	return decoded, true
}

func isRevertRPCError(err error) bool {
	var rpcErr rpc.Error
	if errors.As(err, &rpcErr) && rpcErr.ErrorCode() == 3 {
		return true
	}
	return strings.Contains(strings.ToLower(err.Error()), "revert")
}
