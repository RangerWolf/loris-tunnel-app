package cloudsync

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

type fakeKeyStore struct {
	items       map[string]string
	getCalls    map[string]int
	setCalls    map[string]int
	deleteCalls map[string]int
	getErr      map[string]error
	setErr      error
}

func newFakeKeyStore() *fakeKeyStore {
	return &fakeKeyStore{
		items:       make(map[string]string),
		getCalls:    make(map[string]int),
		setCalls:    make(map[string]int),
		deleteCalls: make(map[string]int),
		getErr:      make(map[string]error),
	}
}

func (f *fakeKeyStore) GetKey(account string) (string, bool, error) {
	f.getCalls[account]++
	if err, ok := f.getErr[account]; ok && err != nil {
		return "", false, err
	}
	v, ok := f.items[account]
	return v, ok, nil
}

func (f *fakeKeyStore) SetKey(account, value string) error {
	f.setCalls[account]++
	if f.setErr != nil {
		return f.setErr
	}
	f.items[account] = value
	return nil
}

func (f *fakeKeyStore) DeleteKey(account string) error {
	f.deleteCalls[account]++
	delete(f.items, account)
	return nil
}

func (f *fakeKeyStore) resetCounts() {
	f.getCalls = make(map[string]int)
	f.setCalls = make(map[string]int)
	f.deleteCalls = make(map[string]int)
}

func (f *fakeKeyStore) totalGetCalls() int {
	total := 0
	for _, n := range f.getCalls {
		total += n
	}
	return total
}

func TestEncryptedVaultNoOpForUsersWithoutSecrets(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, vaultFileName)
	store := newFakeKeyStore()
	v := newEncryptedVault(path, store)

	if _, err := v.Get("loris-gateway:mcp"); err == nil {
		t.Fatal("expected not found for missing key")
	}
	if _, err := v.Get("loris-gateway:mcp"); err == nil {
		t.Fatal("expected cached not found on second read")
	}
	if store.getCalls["loris-gateway:mcp"] != 1 {
		t.Fatalf("expected 1 legacy probe, got %d", store.getCalls["loris-gateway:mcp"])
	}
	if store.setCalls[masterKeyAccount] != 0 || store.getCalls[masterKeyAccount] != 0 {
		t.Fatalf("must not touch master key when no secrets exist")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("vault.enc should not be created when no secrets exist, err=%v", err)
	}
}

func TestEncryptedVaultSingleKeychainReadAcrossManySecrets(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, vaultFileName)
	store := newFakeKeyStore()
	v := newEncryptedVault(path, store)

	secrets := map[string]string{
		"sync-prod":                    "sync-token-abc",
		"loris-gateway:mcp":            "mcp-bearer-xyz",
		"loris-gateway:prod:fingerprint": "fp-secret-123",
	}
	for i := 1; i <= 10; i++ {
		secrets[fmt.Sprintf("loris-gateway:prod:db-%d", i)] = fmt.Sprintf("db-pass-secret-%d", i)
	}
	for k, val := range secrets {
		if err := v.Set(k, val); err != nil {
			t.Fatalf("Set(%q): %v", k, err)
		}
	}

	// Only 1 Keychain item should exist: the master key.
	if len(store.items) != 1 || store.items[masterKeyAccount] == "" {
		t.Fatalf("expected only master key in keychain, got keys=%v", store.items)
	}

	// Verify file permissions and ciphertext confidentiality.
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat vault.enc: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("vault.enc perm = %o, want 0600", perm)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read vault.enc: %v", err)
	}
	for _, secret := range secrets {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("plaintext secret %q leaked into vault.enc", secret)
		}
	}

	// Simulate app restart / upgrade to a new unsigned build.
	store.resetCounts()
	v2 := newEncryptedVault(path, store)
	for k, want := range secrets {
		got, err := v2.Get(k)
		if err != nil || got != want {
			t.Fatalf("reloaded Get(%q) = %q, %v; want %q", k, got, err, want)
		}
	}
	if store.totalGetCalls() != 1 || store.getCalls[masterKeyAccount] != 1 {
		t.Fatalf("expected exactly 1 Keychain read (master-key), got %v", store.getCalls)
	}
}

func TestEncryptedVaultLazyLegacyMigrationAndRollbackSafety(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, vaultFileName)
	store := newFakeKeyStore()
	// Pre-populate legacy Keychain items written by an older version.
	store.items["sync-prod"] = "legacy-sync-token"
	store.items["loris-gateway:mcp"] = "legacy-mcp-token"
	store.items["loris-gateway:prod:db-1"] = "legacy-db-pass"

	// First run on upgraded version lazily migrates legacy items into vault.enc.
	v1 := newEncryptedVault(path, store)
	for k, want := range map[string]string{
		"sync-prod":               "legacy-sync-token",
		"loris-gateway:mcp":       "legacy-mcp-token",
		"loris-gateway:prod:db-1": "legacy-db-pass",
	} {
		got, err := v1.Get(k)
		if err != nil || got != want {
			t.Fatalf("migrate Get(%q) = %q, %v; want %q", k, got, err, want)
		}
	}
	// Querying a nonexistent legacy key records it as checked.
	if _, err := v1.Get("loris-gateway:prod:mcp"); err == nil {
		t.Fatal("expected legacy prod mcp key to be absent")
	}

	// Legacy Keychain entries are preserved for rollback compatibility.
	if store.items["sync-prod"] != "legacy-sync-token" || store.items["loris-gateway:prod:db-1"] != "legacy-db-pass" {
		t.Fatal("legacy keychain items should be preserved for downgrade compatibility")
	}

	// Next version startup must ONLY read master-key (1 Keychain call total).
	store.resetCounts()
	v2 := newEncryptedVault(path, store)
	for k, want := range map[string]string{
		"sync-prod":               "legacy-sync-token",
		"loris-gateway:mcp":       "legacy-mcp-token",
		"loris-gateway:prod:db-1": "legacy-db-pass",
	} {
		got, err := v2.Get(k)
		if err != nil || got != want {
			t.Fatalf("v2 Get(%q) = %q, %v; want %q", k, got, err, want)
		}
	}
	if _, err := v2.Get("loris-gateway:prod:mcp"); err == nil {
		t.Fatal("expected checked nonexistent key to remain not found")
	}
	if store.totalGetCalls() != 1 || store.getCalls[masterKeyAccount] != 1 {
		t.Fatalf("expected only 1 Keychain read on next version, got %v", store.getCalls)
	}

	// Delete removes from both vault.enc and legacy Keychain so it cannot resurrect.
	if err := v2.Delete("loris-gateway:prod:db-1"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, exists := store.items["loris-gateway:prod:db-1"]; exists {
		t.Fatal("Delete must also remove legacy keychain entry")
	}
	v3 := newEncryptedVault(path, store)
	if _, err := v3.Get("loris-gateway:prod:db-1"); err == nil {
		t.Fatal("deleted secret must not resurrect on reload")
	}
}

func TestEncryptedVaultRotatedSecretCannotResurrectWhenVaultFileLost(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, vaultFileName)
	store := newFakeKeyStore()
	store.items["loris-gateway:mcp"] = "old-rotated-mcp-token"

	// Lazily migrate legacy token into vault.enc.
	v1 := newEncryptedVault(path, store)
	got, err := v1.Get("loris-gateway:mcp")
	if err != nil || got != "old-rotated-mcp-token" {
		t.Fatalf("initial migrate Get = %q, %v", got, err)
	}

	// Rotate the token via Set; legacy Keychain entry must be removed.
	if err := v1.Set("loris-gateway:mcp", "new-mcp-token"); err != nil {
		t.Fatalf("Set rotated token: %v", err)
	}
	if _, exists := store.items["loris-gateway:mcp"]; exists {
		t.Fatal("Set must remove stale legacy Keychain entry after updating vault.enc")
	}

	// Even if vault.enc is later lost, the old rotated token must NEVER resurrect.
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove vault.enc: %v", err)
	}
	v2 := newEncryptedVault(path, store)
	if got, err := v2.Get("loris-gateway:mcp"); err == nil || got != "" {
		t.Fatalf("rotated token resurrected after vault.enc loss: got=%q err=%v", got, err)
	}
}

func TestEncryptedVaultDoesNotClobberOnDeniedOrMissingMasterKey(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, vaultFileName)
	store := newFakeKeyStore()

	v1 := newEncryptedVault(path, store)
	if err := v1.Set("sync-prod", "important-token"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	origMaster := store.items[masterKeyAccount]
	origFile, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read vault.enc: %v", err)
	}

	// Case 1: User clicks Deny (-128) on Keychain prompt.
	store.getErr[masterKeyAccount] = errors.New("Keychain read failed (-128)")
	vDenied := newEncryptedVault(path, store)
	if _, err := vDenied.Get("sync-prod"); err == nil {
		t.Fatal("expected error when keychain prompt is denied")
	}
	if err := vDenied.Set("other", "value"); err == nil {
		t.Fatal("expected Set to fail when existing vault cannot be unlocked")
	}
	if store.items[masterKeyAccount] != origMaster {
		t.Fatal("master key must never be overwritten when access is denied")
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(after, origFile) {
		t.Fatal("vault.enc must never be modified when access is denied")
	}

	// Case 2: Master key missing while vault.enc exists on disk.
	delete(store.getErr, masterKeyAccount)
	delete(store.items, masterKeyAccount)
	vMissing := newEncryptedVault(path, store)
	if _, err := vMissing.Get("sync-prod"); err == nil {
		t.Fatal("expected error when master key is missing for existing vault.enc")
	}
	if err := vMissing.Set("other", "value"); err == nil {
		t.Fatal("expected Set to fail instead of clobbering existing vault.enc")
	}
	if store.items[masterKeyAccount] != "" {
		t.Fatal("must not generate a new master key over an existing vault.enc")
	}
	if after, _ := os.ReadFile(path); !bytes.Equal(after, origFile) {
		t.Fatal("vault.enc must remain intact when master key is missing")
	}
}
