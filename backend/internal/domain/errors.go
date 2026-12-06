package domain

import "errors"

var (
	// ErrNotFound indicates a requested entity does not exist.
	ErrNotFound = errors.New("not found")

	// ErrUnauthorized indicates missing or invalid bearer token credentials.
	ErrUnauthorized = errors.New("unauthorized")

	// ErrForbidden indicates valid credentials that do not own the target resource.
	ErrForbidden = errors.New("forbidden")

	// ErrValidation indicates invalid caller input or request parameters.
	ErrValidation = errors.New("validation failed")

	// ErrConflict indicates a state or uniqueness conflict (e.g. already burned or duplicate resource).
	ErrConflict = errors.New("conflict")

	// ErrCampaignEnded indicates an operation requires an active in-progress campaign,
	// but the campaign has already ended or passed its end time.
	ErrCampaignEnded = errors.New("campaign has ended")

	// ErrContractNotFound indicates no EVM bytecode is deployed at the target address.
	ErrContractNotFound = errors.New("contract not found at address")

	// ErrExecutionReverted indicates an EVM call, gas estimation, or transaction reverted.
	ErrExecutionReverted = errors.New("execution reverted")
)
