package forward

import (
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Key error reasons are stable codes. Error text never includes key bytes or passphrases.
const (
	KeyReasonEmpty              = "KEY_EMPTY"
	KeyReasonNotFound           = "KEY_NOT_FOUND"
	KeyReasonDirectory          = "KEY_DIRECTORY"
	KeyReasonPermission         = "KEY_PERMISSION"
	KeyReasonPermissionWide     = "KEY_PERMISSION_WIDE"
	KeyReasonPassphraseRequired = "KEY_PASSPHRASE_REQUIRED"
	KeyReasonPassphraseWrong    = "KEY_PASSPHRASE_WRONG"
	KeyReasonParse              = "KEY_PARSE"
)

// KeyInfo is the inspected local private key plus a non-blocking permission warning.
// Warning is KeyReasonPermissionWide when group or other permission bits are set.
type KeyInfo struct {
	Signer      ssh.Signer
	Fingerprint string
	Warning     string
	Mode        string
}

// KeyError classifies local private-key inspection. Unwrap preserves the OS or parser error.
type KeyError struct {
	Reason string
	Err    error
}

func (e *KeyError) Error() string {
	switch e.Reason {
	case KeyReasonEmpty:
		return "ssh key path is empty"
	case KeyReasonNotFound:
		return "ssh key file not found"
	case KeyReasonDirectory:
		return "ssh key path is a directory"
	case KeyReasonPermission:
		return "ssh key file is not readable"
	case KeyReasonPassphraseRequired:
		return "ssh key passphrase is required"
	case KeyReasonPassphraseWrong:
		return "ssh key passphrase is incorrect"
	default:
		return "unable to parse private key; check the file format and passphrase"
	}
}

func (e *KeyError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// InspectPrivateKey resolves a local path and parses one private key.
// It does not search other files. Encryption is decided by the parser, not the extension.
// The returned fingerprint is the SHA256 public-key fingerprint.
func InspectPrivateKey(path, passphrase string) (ssh.Signer, string, error) {
	info, err := InspectPrivateKeyInfo(path, passphrase)
	if err != nil {
		return nil, "", err
	}
	return info.Signer, info.Fingerprint, nil
}

// InspectPrivateKeyInfo inspects a local private key and reports when its file
// permissions are wider than OpenSSH allows. It never changes file permissions.
// Windows does not expose POSIX permission bits, so the check is skipped there.
func InspectPrivateKeyInfo(path, passphrase string) (KeyInfo, error) {
	if strings.TrimSpace(path) == "" {
		return KeyInfo{}, &KeyError{Reason: KeyReasonEmpty}
	}
	resolved, err := resolveKeyPath(path)
	if err != nil {
		reason := KeyReasonParse
		if os.IsNotExist(err) {
			reason = KeyReasonNotFound
		}
		return KeyInfo{}, &KeyError{Reason: reason, Err: err}
	}
	fi, err := os.Stat(resolved)
	if err != nil {
		return KeyInfo{}, &KeyError{Reason: keyStatReason(err), Err: err}
	}
	if fi.IsDir() {
		return KeyInfo{}, &KeyError{Reason: KeyReasonDirectory}
	}
	raw, err := os.ReadFile(resolved)
	if err != nil {
		return KeyInfo{}, &KeyError{Reason: keyStatReason(err), Err: err}
	}
	signer, err := parsePrivateSigner(raw, passphrase)
	if err != nil {
		return KeyInfo{}, err
	}
	out := KeyInfo{Signer: signer, Fingerprint: ssh.FingerprintSHA256(signer.PublicKey())}
	if runtime.GOOS != "windows" {
		if perm := fi.Mode().Perm(); perm&0077 != 0 {
			out.Warning = KeyReasonPermissionWide
			out.Mode = fmt.Sprintf("%04o", perm)
		}
	}
	return out, nil
}

func keyStatReason(err error) string {
	if os.IsNotExist(err) {
		return KeyReasonNotFound
	}
	if os.IsPermission(err) {
		return KeyReasonPermission
	}
	return KeyReasonPermission
}

func parsePrivateSigner(raw []byte, passphrase string) (ssh.Signer, error) {
	if passphrase != "" {
		signer, err := ssh.ParsePrivateKeyWithPassphrase(raw, []byte(passphrase))
		if err == nil {
			return signer, nil
		}
		if errors.Is(err, x509.IncorrectPasswordError) {
			if plain, plainErr := ssh.ParsePrivateKey(raw); plainErr == nil {
				return plain, nil
			}
			return nil, &KeyError{Reason: KeyReasonPassphraseWrong, Err: err}
		}
		if plain, plainErr := ssh.ParsePrivateKey(raw); plainErr == nil {
			return plain, nil
		} else if missing := (*ssh.PassphraseMissingError)(nil); errors.As(plainErr, &missing) {
			return nil, &KeyError{Reason: KeyReasonPassphraseWrong, Err: err}
		}
		return nil, &KeyError{Reason: KeyReasonParse, Err: err}
	}
	signer, err := ssh.ParsePrivateKey(raw)
	if err == nil {
		return signer, nil
	}
	var missing *ssh.PassphraseMissingError
	if errors.As(err, &missing) {
		return nil, &KeyError{Reason: KeyReasonPassphraseRequired, Err: err}
	}
	return nil, &KeyError{Reason: KeyReasonParse, Err: err}
}
