package eth

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

const (
	erc20AllowanceSelector = "dd62ed3e" // allowance(address,address)
	erc20ApproveSelector   = "095ea7b3" // approve(address,uint256)
)

// TokenCallTxParams describes an ERC-20-gated contract call for which the
// client should build an unsigned transaction sequence.
type TokenCallTxParams struct {
	From             common.Address
	TokenAddress     common.Address
	SpenderAndTarget common.Address
	Amount           *big.Int
	CallData         []byte
	CallDescription  string
}

// PackERC20Allowance encodes an ERC-20 allowance(owner, spender) call.
func PackERC20Allowance(owner, spender common.Address) []byte {
	out := make([]byte, 0, 4+32+32)
	out = append(out, common.FromHex(erc20AllowanceSelector)...)
	out = append(out, common.LeftPadBytes(owner.Bytes(), 32)...)
	out = append(out, common.LeftPadBytes(spender.Bytes(), 32)...)
	return out
}

// UnpackERC20Allowance decodes the uint256 return value of allowance(address,address).
func UnpackERC20Allowance(output []byte) (*big.Int, error) {
	if len(output) == 0 {
		return nil, fmt.Errorf("%w: empty allowance return", domain.ErrExecutionReverted)
	}
	// Some nodes return minimally encoded values; accept any non-empty up to 32 bytes
	// by left-padding, but reject oversized returns to avoid ambiguity.
	if len(output) > 32 {
		// Allow ABI-padded returns longer than 32 only when extra bytes are all zero
		// and a single word remains after trimming left zeros? Simpler: take last 32 bytes
		// if the prefix is all zero padding.
		if len(output)%32 == 0 {
			// standard ABI word(s) - first word is the uint256
			word := output[:32]
			return new(big.Int).SetBytes(word), nil
		}
		return nil, fmt.Errorf("%w: allowance return length %d", domain.ErrExecutionReverted, len(output))
	}
	return new(big.Int).SetBytes(common.LeftPadBytes(output, 32)), nil
}

// PackERC20Approve encodes an ERC-20 approve(spender, amount) call.
func PackERC20Approve(spender common.Address, amount *big.Int) ([]byte, error) {
	if amount == nil || amount.Sign() < 0 {
		return nil, fmt.Errorf("%w: approve amount must be a non-negative uint256", domain.ErrValidation)
	}
	out := make([]byte, 0, 4+32+32)
	out = append(out, common.FromHex(erc20ApproveSelector)...)
	out = append(out, common.LeftPadBytes(spender.Bytes(), 32)...)
	out = append(out, common.LeftPadBytes(amount.Bytes(), 32)...)
	return out, nil
}

// BuildTokenCallTxs builds the unsigned transaction sequence for an ERC-20-gated
// contract call. It checks allowance(from, spenderAndTarget) and returns either
// [approve, call] when allowance is insufficient or [call] when sufficient.
func (c *Client) BuildTokenCallTxs(ctx context.Context, params TokenCallTxParams) ([]domain.UnsignedTx, error) {
	if params.From == (common.Address{}) {
		return nil, fmt.Errorf("%w: from address is required", domain.ErrValidation)
	}
	if params.TokenAddress == (common.Address{}) {
		return nil, fmt.Errorf("%w: token address is required", domain.ErrValidation)
	}
	if params.SpenderAndTarget == (common.Address{}) {
		return nil, fmt.Errorf("%w: spender/target address is required", domain.ErrValidation)
	}
	if params.Amount == nil || params.Amount.Sign() <= 0 {
		return nil, fmt.Errorf("%w: amount must be a positive integer", domain.ErrValidation)
	}
	if len(params.CallData) == 0 {
		return nil, fmt.Errorf("%w: call data is required", domain.ErrValidation)
	}

	if err := c.EnsureContractDeployed(ctx, params.TokenAddress); err != nil {
		return nil, fmt.Errorf("token contract: %w", err)
	}
	if err := c.EnsureContractDeployed(ctx, params.SpenderAndTarget); err != nil {
		return nil, fmt.Errorf("target contract: %w", err)
	}

	chainID, err := c.ChainID(ctx)
	if err != nil {
		return nil, err
	}
	nonce, err := c.PendingNonceAt(ctx, params.From)
	if err != nil {
		return nil, err
	}

	allowanceData := PackERC20Allowance(params.From, params.SpenderAndTarget)
	allowanceOut, err := c.CallContract(ctx, params.TokenAddress, allowanceData)
	if err != nil {
		return nil, fmt.Errorf("erc20 allowance(%s,%s): %w", params.From.Hex(), params.SpenderAndTarget.Hex(), err)
	}
	allowance, err := UnpackERC20Allowance(allowanceOut)
	if err != nil {
		return nil, err
	}

	desc := strings.TrimSpace(params.CallDescription)
	if desc == "" {
		desc = "contract call"
	}

	gasPrice := new(big.Int) // zero-gas Besu
	value := new(big.Int)

	if allowance.Cmp(params.Amount) >= 0 {
		gasLimit, err := c.estimateOrFallback(ctx, params.From, params.SpenderAndTarget, params.CallData, c.tokenCallGasLimit, false)
		if err != nil {
			return nil, err
		}
		return []domain.UnsignedTx{{
			From:        params.From,
			To:          params.SpenderAndTarget,
			Nonce:       nonce,
			GasLimit:    gasLimit,
			GasPrice:    gasPrice,
			Value:       value,
			Data:        append([]byte(nil), params.CallData...),
			ChainID:     new(big.Int).Set(chainID),
			Description: desc,
		}}, nil
	}

	approveData, err := PackERC20Approve(params.SpenderAndTarget, params.Amount)
	if err != nil {
		return nil, err
	}
	approveGas, err := c.estimateOrFallback(ctx, params.From, params.TokenAddress, approveData, c.approveGasLimit, true)
	if err != nil {
		return nil, err
	}

	// The follow-up call cannot be reliably estimated before approve is mined,
	// because the target call may revert on insufficient allowance.
	callGas := c.tokenCallGasLimit
	if callGas == 0 {
		callGas = defaultTokenCallGasLimit
	}

	return []domain.UnsignedTx{
		{
			From:        params.From,
			To:          params.TokenAddress,
			Nonce:       nonce,
			GasLimit:    approveGas,
			GasPrice:    new(big.Int),
			Value:       new(big.Int),
			Data:        approveData,
			ChainID:     new(big.Int).Set(chainID),
			Description: fmt.Sprintf("Approve %s to spend tokens for %s", params.SpenderAndTarget.Hex(), desc),
		},
		{
			From:        params.From,
			To:          params.SpenderAndTarget,
			Nonce:       nonce + 1,
			GasLimit:    callGas,
			GasPrice:    new(big.Int),
			Value:       new(big.Int),
			Data:        append([]byte(nil), params.CallData...),
			ChainID:     new(big.Int).Set(chainID),
			Description: desc,
		},
	}, nil
}

func (c *Client) estimateOrFallback(ctx context.Context, from, to common.Address, data []byte, fallback uint64, allowFallbackOnNonRevert bool) (uint64, error) {
	gas, err := c.EstimateGas(ctx, CallMsg{
		From:     from,
		To:       &to,
		Data:     data,
		GasPrice: new(big.Int),
		Value:    new(big.Int),
	})
	if err != nil {
		// Preserve explicit EVM reverts and context errors.
		if isRevertErr(err) || isContextErr(err) {
			return 0, err
		}
		if allowFallbackOnNonRevert {
			if fallback == 0 {
				fallback = defaultCallGasLimit
			}
			return fallback, nil
		}
		return 0, err
	}
	return addGasHeadroom(gas), nil
}

func isRevertErr(err error) bool {
	return err != nil && errors.Is(err, domain.ErrExecutionReverted)
}

func isContextErr(err error) bool {
	return err != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded))
}
