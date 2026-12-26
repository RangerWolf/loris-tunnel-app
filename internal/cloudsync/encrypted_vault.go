package cloudsync

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
)

const (
	vaultKeychainService       = "cc.lorisdev.tunnel.vault"
	legacyVaultKeychainService = "cc.lorisdev.tunnel.cloud-sync"
	vaultKeychainLabel         = "Loris Tunnel"

	masterKeyAccount = "loris-vault:master-key"
	vaultFileName    = "vault.enc"
	vaultFileMagic   = "LTV1"
	vaultFileVersion = 1
	masterKeyBytes   = 32
	vaultNonceBytes  = 12
)

type keyStore interface {
	GetKey(account string) (value string, found bool, err error)
	SetKey(account, value string) error
	DeleteKey(account string) error
}

// serviceKeyStore is a service-scoped OS Keychain backend used on macOS to
// migrate from legacyVaultKeychainService to vaultKeychainService on demand.
type serviceKeyStore interface {
	GetInService(service, account string) (value string, found bool, err error)
	SetInService(service, label, account, value string) error
	DeleteInService(service, account string) error
}

type migratingKeyStore struct {
	backend serviceKeyStore
}

func newMigratingKeyStore(backend serviceKeyStore) *migratingKeyStore {
	return &migratingKeyStore{backend: backend}
}

func (m *migratingKeyStore) GetKey(account string) (string, bool, error) {
	val, found, err := m.backend.GetInService(vaultKeychainService, account)
	if err != nil {
		// Never fall back to legacy service on denied/corrupt errors.
		return "", false, err
	}
	if found {
		return val, true, nil
	}
	return m.backend.GetInService(legacyVaultKeychainService, account)
}

func (m *migratingKeyStore) GetKeyWithOrigin(account string) (value string, found bool, fromLegacy bool, err error) {
	val, ok, err := m.backend.GetInService(vaultKeychainService, account)
	if err != nil {
		return "", false, false, err
	}
	if ok {
		return val, true, false, nil
	}
	val, ok, err = m.backend.GetInService(legacyVaultKeychainService, account)
	if err != nil || !ok {
		return "", false, false, err
	}
	return val, true, true, nil
}

func (m *migratingKeyStore) SetKey(account, value string) error {
	return m.backend.SetInService(vaultKeychainService, vaultKeychainLabel, account, value)
}

func (m *migratingKeyStore) DeleteLegacyKey(account string) error {
	return m.backend.DeleteInService(legacyVaultKeychainService, account)
}

func (m *migratingKeyStore) DeleteKey(account string) error {
	errNew := m.backend.DeleteInService(vaultKeychainService, account)
	if IsVaultDenied(errNew) {
		return errNew
	}
	errOld := m.backend.DeleteInService(legacyVaultKeychainService, account)
	if errNew != nil {
		return errNew
	}
	return errOld
}

type vaultEnvelope struct {
	Version        int               `json:"version"`
	Entries        map[string]string `json:"entries"`
	Checked        map[string]bool   `json:"checked,omitempty"`
	PendingDeletes map[string]bool   `json:"pendingDeletes,omitempty"`
}

// EncryptedVault stores all application secrets inside a single AES-256-GCM
// encrypted local file protected by one master key in the OS Keychain.
// Existing per-item Keychain entries from older versions are lazily migrated on
// read while left intact for rollback compatibility until explicitly deleted.
type EncryptedVault struct {
	mu               sync.Mutex
	path             string
	store            keyStore
	masterKey        []byte
	loaded           bool
	data             vaultEnvelope
	missingInMem     map[string]bool
	masterDenyErr    error
	accountDenied    map[string]error
	migrationPending bool
	migrationErr     error
}

func newEncryptedVault(path string, store keyStore) *EncryptedVault {
	return &EncryptedVault{
		path:          path,
		store:         store,
		missingInMem:  make(map[string]bool),
		accountDenied: make(map[string]error),
	}
}

// ResetDenial clears persisted master-key and per-account denial latches so an
// explicit user retry immediately prompts the OS credential store again.
func (v *EncryptedVault) ResetDenial() {
	v.mu.Lock()
	v.masterDenyErr = nil
	clear(v.accountDenied)
	v.mu.Unlock()
}

// MigrationPending reports whether a verified legacy master key still needs to
// be written into the product-level Keychain service.
func (v *EncryptedVault) MigrationPending() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.migrationPending
}

func (v *EncryptedVault) retryPendingLocked() {
	if v.migrationPending && len(v.masterKey) == masterKeyBytes && v.masterDenyErr == nil {
		if err := v.store.SetKey(masterKeyAccount, base64.StdEncoding.EncodeToString(v.masterKey)); err == nil {
			v.migrationPending = false
			v.migrationErr = nil
		} else {
			v.migrationErr = err
			if IsVaultDenied(err) {
				v.masterDenyErr = err
			}
			slog.Warn("vault master key migration retry failed", "error", err)
		}
	}
	if len(v.data.PendingDeletes) > 0 {
		changed := false
		for acct := range v.data.PendingDeletes {
			if v.accountDenied[acct] != nil {
				continue
			}
			if err := v.store.DeleteKey(acct); err == nil || IsVaultNotFound(err) {
				delete(v.data.PendingDeletes, acct)
				changed = true
			} else if IsVaultDenied(err) {
				v.accountDenied[acct] = err
			}
		}
		if changed {
			_ = v.saveLocked()
		}
	}
}

func (v *EncryptedVault) Get(account string) (string, error) {
	if account == "" || account == masterKeyAccount {
		return "", errors.New("invalid vault account")
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if !v.loaded {
		exists, err := vaultFileExists(v.path)
		if err != nil {
			return "", err
		}
		if exists {
			if err := v.ensureLoadedLocked(false); err != nil {
				return "", err
			}
		} else {
			if v.missingInMem[account] {
				return "", ErrVaultNotFound
			}
			if deniedErr := v.accountDenied[account]; deniedErr != nil {
				return "", deniedErr
			}
			val, found, err := v.store.GetKey(account)
			if err != nil {
				if IsVaultDenied(err) {
					v.accountDenied[account] = err
				}
				return "", err
			}
			delete(v.accountDenied, account)
			if !found {
				v.missingInMem[account] = true
				return "", ErrVaultNotFound
			}
			// Best-effort lazy migration of a legacy Keychain entry into vault.enc.
			// Keep the legacy entry intact so downgrades to older versions still work.
			if err := v.ensureLoadedLocked(true); err == nil {
				prevEntries := cloneStringMap(v.data.Entries)
				prevChecked := cloneBoolMap(v.data.Checked)
				v.data.Entries[account] = val
				delete(v.data.Checked, account)
				if err := v.saveLocked(); err != nil {
					v.data.Entries = prevEntries
					v.data.Checked = prevChecked
				}
			}
			return val, nil
		}
	}

	v.retryPendingLocked()
	if val, ok := v.data.Entries[account]; ok {
		return val, nil
	}
	if v.data.Checked[account] {
		return "", ErrVaultNotFound
	}
	if deniedErr := v.accountDenied[account]; deniedErr != nil {
		return "", deniedErr
	}

	val, found, err := v.store.GetKey(account)
	if err != nil {
		if IsVaultDenied(err) {
			v.accountDenied[account] = err
		}
		return "", err
	}
	delete(v.accountDenied, account)
	prevEntries := cloneStringMap(v.data.Entries)
	prevChecked := cloneBoolMap(v.data.Checked)
	if !found {
		v.data.Checked[account] = true
		if err := v.saveLocked(); err != nil {
			v.data.Entries = prevEntries
			v.data.Checked = prevChecked
		}
		return "", ErrVaultNotFound
	}

	v.data.Entries[account] = val
	delete(v.data.Checked, account)
	if err := v.saveLocked(); err != nil {
		v.data.Entries = prevEntries
		v.data.Checked = prevChecked
	}
	return val, nil
}

func (v *EncryptedVault) Set(account, token string) error {
	if account == "" || account == masterKeyAccount {
		return errors.New("invalid vault account")
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if err := v.ensureLoadedLocked(true); err != nil {
		return err
	}
	prevEntries := cloneStringMap(v.data.Entries)
	prevChecked := cloneBoolMap(v.data.Checked)

	v.data.Entries[account] = token
	delete(v.data.Checked, account)
	delete(v.missingInMem, account)

	if err := v.saveLocked(); err != nil {
		v.data.Entries = prevEntries
		v.data.Checked = prevChecked
		return err
	}
	v.retryPendingLocked()
	// Remove any stale legacy Keychain entry for this account so an overwritten
	// or rotated secret cannot resurrect if vault.enc is later lost.
	if err := v.store.DeleteKey(account); err != nil && !IsVaultNotFound(err) {
		if v.data.PendingDeletes == nil {
			v.data.PendingDeletes = make(map[string]bool)
		}
		v.data.PendingDeletes[account] = true
		_ = v.saveLocked()
		if IsVaultDenied(err) {
			v.accountDenied[account] = err
		}
		slog.Warn("Failed to clean up legacy Keychain entry after Set", "account", account, "error", err)
		return fmt.Errorf("cleanup legacy credential: %w", err)
	}
	if v.data.PendingDeletes[account] {
		delete(v.data.PendingDeletes, account)
		_ = v.saveLocked()
	}
	return nil
}

func (v *EncryptedVault) Delete(account string) error {
	if account == "" || account == masterKeyAccount {
		return errors.New("invalid vault account")
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	exists, err := vaultFileExists(v.path)
	if err != nil {
		return err
	}
	if v.loaded || exists {
		if err := v.ensureLoadedLocked(false); err != nil {
			return err
		}
		prevEntries := cloneStringMap(v.data.Entries)
		prevChecked := cloneBoolMap(v.data.Checked)
		delete(v.data.Entries, account)
		v.data.Checked[account] = true
		if err := v.saveLocked(); err != nil {
			v.data.Entries = prevEntries
			v.data.Checked = prevChecked
			return err
		}
	}
	v.missingInMem[account] = true
	return v.store.DeleteKey(account)
}

func (v *EncryptedVault) ensureLoadedLocked(createIfMissing bool) error {
	if v.loaded {
		return nil
	}
	exists, err := vaultFileExists(v.path)
	if err != nil {
		return err
	}
	if exists {
		key, fromLegacy, err := v.loadMasterKeyLocked(false)
		if err != nil {
			return err
		}
		raw, err := os.ReadFile(v.path)
		if err != nil {
			return fmt.Errorf("read vault file: %w", err)
		}
		env, err := decryptVaultEnvelope(key, raw)
		if err != nil {
			return fmt.Errorf("%v: %w", err, ErrVaultUnavailable)
		}
		// Only migrate a legacy master key into the new product-level Keychain
		// service AFTER it successfully decrypts vault.enc. Keep the legacy
		// master key intact for downgrade compatibility.
		if fromLegacy {
			if migErr := v.store.SetKey(masterKeyAccount, base64.StdEncoding.EncodeToString(key)); migErr != nil {
				v.migrationPending = true
				v.migrationErr = migErr
				if IsVaultDenied(migErr) {
					v.masterDenyErr = migErr
				}
				slog.Warn("vault master key migration failed; keeping legacy key for retry", "error", migErr)
			} else {
				v.migrationPending = false
				v.migrationErr = nil
			}
		}
		v.masterKey = key
		v.data = env
		v.loaded = true
		v.retryPendingLocked()
		return nil
	}
	if !createIfMissing {
		return ErrVaultNotFound
	}
	key, _, err := v.loadMasterKeyLocked(true)
	if err != nil {
		return err
	}
	v.masterKey = key
	v.data = newVaultEnvelope()
	v.loaded = true
	return nil
}

func (v *EncryptedVault) loadMasterKeyLocked(createIfMissing bool) ([]byte, bool, error) {
	if len(v.masterKey) == masterKeyBytes {
		return v.masterKey, false, nil
	}
	if v.masterDenyErr != nil {
		return nil, false, v.masterDenyErr
	}
	var encoded string
	var found bool
	var fromLegacy bool
	var err error
	if m, ok := v.store.(interface {
		GetKeyWithOrigin(account string) (string, bool, bool, error)
	}); ok {
		encoded, found, fromLegacy, err = m.GetKeyWithOrigin(masterKeyAccount)
	} else {
		encoded, found, err = v.store.GetKey(masterKeyAccount)
	}
	if err != nil {
		if IsVaultDenied(err) {
			v.masterDenyErr = err
		}
		return nil, false, err
	}
	v.masterDenyErr = nil
	if found {
		key, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || len(key) != masterKeyBytes {
			return nil, false, fmt.Errorf("vault master key is invalid: %w", ErrVaultUnavailable)
		}
		return key, fromLegacy, nil
	}
	if !createIfMissing {
		return nil, false, fmt.Errorf("vault master key not found: %w", ErrVaultUnavailable)
	}
	key := make([]byte, masterKeyBytes)
	if _, err := io.ReadFull(rand.Reader, key); err != nil {
		return nil, false, fmt.Errorf("generate vault master key: %w", err)
	}
	if err := v.store.SetKey(masterKeyAccount, base64.StdEncoding.EncodeToString(key)); err != nil {
		return nil, false, err
	}
	return key, false, nil
}

func (v *EncryptedVault) saveLocked() error {
	if len(v.masterKey) != masterKeyBytes {
		return errors.New("vault master key unavailable")
	}
	ciphertext, err := encryptVaultEnvelope(v.masterKey, v.data)
	if err != nil {
		return err
	}
	dir := filepath.Dir(v.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create vault directory: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".vault.enc.tmp-*")
	if err != nil {
		return fmt.Errorf("create temp vault file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp vault file: %w", err)
	}
	if _, err := tmp.Write(ciphertext); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp vault file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp vault file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp vault file: %w", err)
	}
	if err := os.Rename(tmpPath, v.path); err != nil {
		return fmt.Errorf("replace vault file: %w", err)
	}
	cleanup = false
	return nil
}

func newVaultEnvelope() vaultEnvelope {
	return vaultEnvelope{
		Version: vaultFileVersion,
		Entries: make(map[string]string),
		Checked: make(map[string]bool),
	}
}

func encryptVaultEnvelope(key []byte, env vaultEnvelope) ([]byte, error) {
	if env.Version == 0 {
		env.Version = vaultFileVersion
	}
	if env.Entries == nil {
		env.Entries = make(map[string]string)
	}
	plain, err := json.Marshal(env)
	if err != nil {
		return nil, fmt.Errorf("marshal vault: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("init vault cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("init vault gcm: %w", err)
	}
	nonce := make([]byte, vaultNonceBytes)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return nil, fmt.Errorf("generate vault nonce: %w", err)
	}
	aad := []byte(vaultFileMagic)
	sealed := gcm.Seal(nil, nonce, plain, aad)
	out := make([]byte, 0, len(aad)+len(nonce)+len(sealed))
	out = append(out, aad...)
	out = append(out, nonce...)
	out = append(out, sealed...)
	return out, nil
}

func decryptVaultEnvelope(key, raw []byte) (vaultEnvelope, error) {
	headerLen := len(vaultFileMagic) + vaultNonceBytes
	if len(raw) < headerLen || string(raw[:len(vaultFileMagic)]) != vaultFileMagic {
		return vaultEnvelope{}, errors.New("corrupt vault file")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return vaultEnvelope{}, fmt.Errorf("init vault cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return vaultEnvelope{}, fmt.Errorf("init vault gcm: %w", err)
	}
	aad := raw[:len(vaultFileMagic)]
	nonce := raw[len(vaultFileMagic):headerLen]
	ciphertext := raw[headerLen:]
	plain, err := gcm.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return vaultEnvelope{}, fmt.Errorf("decrypt vault file: %w", err)
	}
	var env vaultEnvelope
	if err := json.Unmarshal(plain, &env); err != nil {
		return vaultEnvelope{}, fmt.Errorf("decode vault file: %w", err)
	}
	if env.Entries == nil {
		env.Entries = make(map[string]string)
	}
	if env.Checked == nil {
		env.Checked = make(map[string]bool)
	}
	return env, nil
}

func vaultFileExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, err
}

func cloneStringMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func cloneBoolMap(in map[string]bool) map[string]bool {
	out := make(map[string]bool, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
