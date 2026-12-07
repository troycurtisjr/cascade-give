package server

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/troycurtisjr/cascade-give/internal/domain"
)

// errEmptyResult signals that the service returned neither a result nor an error,
// which is treated as an upstream failure (502).
var errEmptyResult = errors.New("service returned an empty result")

// parseUUID validates a canonical hyphenated UUID path/query value (36 characters),
// returning its lowercase canonical form.
func parseUUID(field, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if len(raw) != 36 {
		return "", fmt.Errorf("%w: %s must be a canonical UUID", domain.ErrValidation, field)
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("%w: %s must be a canonical UUID", domain.ErrValidation, field)
	}
	return id.String(), nil
}
