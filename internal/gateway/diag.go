package gateway

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"loris-tunnel/internal/forward"
)

// diagError is a stable, redacted failure the UI can localize. It never wraps raw SSH text.
type diagError struct {
	Place string
	Code  string
	Stage string
}

func (e *diagError) Error() string {
	if e == nil || e.Code == "" {
		return "GW:target:CONNECTION_FAILED"
	}
	place := e.Place
	if place == "" {
		place = "target"
	}
	return "GW:" + place + ":" + e.Code
}

func gw(place, code, stage string) error {
	return &diagError{Place: place, Code: code, Stage: stage}
}

func presentSSHError(err error, lastIsTarget bool) error {
	if err == nil {
		return nil
	}
	var diag *diagError
	if errors.As(err, &diag) {
		return diag
	}
	var chain *forward.ChainError
	if errors.As(err, &chain) {
		place := fmt.Sprintf("hop_%d", chain.Hop)
		if lastIsTarget && chain.Count > 0 && chain.Hop == chain.Count {
			place = "target"
		}
		return gw(place, chain.Reason, chain.Stage)
	}
	var keyErr *forward.KeyError
	if errors.As(err, &keyErr) {
		return gw("target", keyErr.Reason, "local")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return gw("target", "TIMEOUT", "dial")
	}
	if errors.Is(err, context.Canceled) {
		return gw("target", "CANCELED", "dial")
	}
	switch err.Error() {
	case "EXECUTION_TIMEOUT":
		return gw("target", "TIMEOUT", "dial")
	case "EXECUTION_CANCELED":
		return gw("target", "CANCELED", "dial")
	case "RESOURCE_CHANGED", "PASSWORD_REQUIRED", "INVALID_TARGET", "CONCURRENCY_LIMIT", "RESOURCE_UNAVAILABLE", "RESOURCE_DISABLED", "POLICY_DENIED", "VAULT_UNAVAILABLE",
		"TARGET_HOST_REQUIRED", "TARGET_HOST_NOT_ALLOWED", "INVALID_TARGET_HOST", "TARGET_NOT_ALLOWED", "HOST_KEY_CHANGED":
		return err
	default:
		return gw("target", "CONNECTION_FAILED", "")
	}
}

// publicSSHError keeps MCP failures at the existing coarse granularity.
func publicSSHError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	switch ctx.Err() {
	case context.DeadlineExceeded:
		return errors.New("EXECUTION_TIMEOUT")
	case context.Canceled:
		return errors.New("EXECUTION_CANCELED")
	}
	switch err.Error() {
	case "RESOURCE_CHANGED", "RESOURCE_DISABLED", "RESOURCE_UNAVAILABLE", "POLICY_DENIED", "PASSWORD_REQUIRED", "VAULT_UNAVAILABLE", "CONCURRENCY_LIMIT", "EXECUTION_FAILED", "EXECUTION_TIMEOUT", "EXECUTION_CANCELED",
		"TARGET_HOST_REQUIRED", "TARGET_HOST_NOT_ALLOWED", "INVALID_TARGET_HOST", "TARGET_NOT_ALLOWED", "HOST_KEY_CHANGED":
		return err
	}
	if strings.HasPrefix(err.Error(), "GW:") {
		return errors.New("CONNECTION_FAILED")
	}
	return errors.New("CONNECTION_FAILED")
}
