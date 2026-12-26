package cloudsync

import (
	"errors"
	"fmt"
	"os"
)

var (
	// ErrVaultNotFound indicates the requested account explicitly does not exist
	// in the credential store. It wraps os.ErrNotExist for compatibility.
	ErrVaultNotFound = fmt.Errorf("vault item not found: %w", os.ErrNotExist)
	// ErrVaultDenied indicates the user canceled/denied OS credential access or
	// interaction is not allowed. Callers must NOT treat this as "missing" or
	// generate replacement secrets.
	ErrVaultDenied = errors.New("vault access denied")
	// ErrVaultUnavailable indicates the credential store failed for another
	// reason (corrupt vault, missing master key for existing vault, OS error).
	ErrVaultUnavailable = errors.New("vault unavailable")
)

func IsVaultNotFound(err error) bool {
	return err != nil && errors.Is(err, os.ErrNotExist)
}

func IsVaultDenied(err error) bool {
	return err != nil && errors.Is(err, ErrVaultDenied)
}

func IsVaultUnavailable(err error) bool {
	return err != nil && errors.Is(err, ErrVaultUnavailable)
}

// Vault keeps tokens in the OS credential store. There is no plaintext fallback.
type Vault interface {
	Get(account string) (string, error)
	Set(account, token string) error
	Delete(account string) error
}

type SystemVault struct{}
