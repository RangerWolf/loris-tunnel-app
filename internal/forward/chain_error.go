package forward

import (
	"context"
	"errors"
	"strings"
	"syscall"

	"golang.org/x/crypto/ssh/knownhosts"
)

// ChainError describes one hop failure without embedding addresses, credentials, or raw SSH text.
type ChainError struct {
	Hop    int
	Count  int
	Stage  string
	Reason string
	Err    error
}

func (e *ChainError) Error() string {
	if e == nil || e.Reason == "" {
		return "CONNECTION_FAILED"
	}
	return e.Reason
}

func (e *ChainError) Unwrap() error { return e.Err }

func chainFail(index, count int, stage string, err error) error {
	if err == nil {
		return nil
	}
	var existing *ChainError
	if errors.As(err, &existing) {
		return existing
	}
	return &ChainError{Hop: index + 1, Count: count, Stage: stage, Reason: classifyStage(stage, err), Err: err}
}

func classifyStage(stage string, err error) string {
	reason := classifySSHError(err)
	switch reason {
	case "DIAL_FAILED":
		if stage == "handshake" {
			return "CONNECTION_FAILED"
		}
		if stage == "auth" {
			return "AUTH_FAILED"
		}
	}
	return reason
}

func classifySSHError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "TIMEOUT"
	}
	if errors.Is(err, context.Canceled) {
		return "CANCELED"
	}
	var keyErr *KeyError
	if errors.As(err, &keyErr) {
		return keyErr.Reason
	}
	var unknown *knownhosts.KeyError
	if errors.As(err, &unknown) {
		if len(unknown.Want) == 0 {
			return "HOST_KEY_UNKNOWN"
		}
		return "HOST_KEY_CHANGED"
	}
	var revoked *knownhosts.RevokedError
	if errors.As(err, &revoked) {
		return "HOST_KEY_CHANGED"
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return "CONNECTION_REFUSED"
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "host key changed"):
		return "HOST_KEY_CHANGED"
	case strings.Contains(msg, "unable to authenticate"):
		return "AUTH_FAILED"
	case strings.Contains(msg, "connection refused"):
		return "CONNECTION_REFUSED"
	case strings.Contains(msg, "i/o timeout"), strings.Contains(msg, "timeout"):
		return "TIMEOUT"
	default:
		return "DIAL_FAILED"
	}
}
