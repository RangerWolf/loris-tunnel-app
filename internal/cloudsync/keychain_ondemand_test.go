package cloudsync

import (
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
)

type fakeServiceStore struct {
	mu      sync.Mutex
	items   map[string]map[string]string // service -> account -> value
	labels  map[string]map[string]string
	getErr  func(service, account string) error
	setErr  func(service, account string) error
	gets    map[string]int
	sets    map[string]int
	deletes map[string]int
}

func newFakeServiceStore() *fakeServiceStore {
	return &fakeServiceStore{
		items:   map[string]map[string]string{},
		labels:  map[string]map[string]string{},
		gets:    map[string]int{},
		sets:    map[string]int{},
		deletes: map[string]int{},
	}
}

func (f *fakeServiceStore) GetInService(service, account string) (string, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets[service]++
	if f.getErr != nil {
		if err := f.getErr(service, account); err != nil {
			return "", false, err
		}
	}
	if m := f.items[service]; m != nil {
		if v, ok := m[account]; ok {
			return v, true, nil
		}
	}
	return "", false, nil
}

func (f *fakeServiceStore) SetInService(service, label, account, secret string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sets[service]++
	if f.setErr != nil {
		if err := f.setErr(service, account); err != nil {
			return err
		}
	}
	if f.items[service] == nil {
		f.items[service] = map[string]string{}
	}
	if f.labels[service] == nil {
		f.labels[service] = map[string]string{}
	}
	f.items[service][account] = secret
	f.labels[service][account] = label
	return nil
}

func (f *fakeServiceStore) DeleteInService(service, account string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes[service]++
	if m := f.items[service]; m != nil {
		delete(m, account)
	}
	return nil
}

type legacyOnlyStore struct{ inner *fakeServiceStore }

func (l *legacyOnlyStore) GetInService(_, account string) (string, bool, error) {
	return l.inner.GetInService(legacyVaultKeychainService, account)
}
func (l *legacyOnlyStore) SetInService(_, label, account, secret string) error {
	return l.inner.SetInService(legacyVaultKeychainService, label, account, secret)
}
func (l *legacyOnlyStore) DeleteInService(_, account string) error {
	return l.inner.DeleteInService(legacyVaultKeychainService, account)
}

func TestMigratingVaultVerifiesBeforeMigratingMasterKeyAndPreservesLegacy(t *testing.T) {
	vaultPath := filepath.Join(t.TempDir(), vaultFileName)
	store := newFakeServiceStore()

	// Seed an existing encrypted vault protected by a legacy-service master key.
	vOld := newEncryptedVault(vaultPath, newMigratingKeyStore(&legacyOnlyStore{store}))
	if err := vOld.Set("loris-gateway:mcp", "secret-token-1"); err != nil {
		t.Fatalf("seed legacy vault: %v", err)
	}
	legacyKey := store.items[legacyVaultKeychainService][masterKeyAccount]
	if legacyKey == "" {
		t.Fatalf("expected legacy master key to be seeded")
	}
	delete(store.items, vaultKeychainService)
	store.gets = map[string]int{}
	store.sets = map[string]int{}

	// New migrating vault reads legacy master key, verifies it by decrypting vault.enc,
	// migrates to primary service with product label, and preserves legacy key for rollback.
	vNew := newEncryptedVault(vaultPath, newMigratingKeyStore(store))
	got, err := vNew.Get("loris-gateway:mcp")
	if err != nil || got != "secret-token-1" {
		t.Fatalf("Get after migration = %q, %v; want secret-token-1", got, err)
	}
	if store.items[vaultKeychainService][masterKeyAccount] != legacyKey {
		t.Fatalf("primary service did not receive verified master key")
	}
	if store.labels[vaultKeychainService][masterKeyAccount] != vaultKeychainLabel {
		t.Fatalf("primary label = %q, want %q", store.labels[vaultKeychainService][masterKeyAccount], vaultKeychainLabel)
	}
	if store.items[legacyVaultKeychainService][masterKeyAccount] != legacyKey {
		t.Fatalf("legacy master key was unexpectedly deleted")
	}

	// Subsequent opens must read only the primary service (zero legacy reads).
	store.gets = map[string]int{}
	vAgain := newEncryptedVault(vaultPath, newMigratingKeyStore(store))
	got, err = vAgain.Get("loris-gateway:mcp")
	if err != nil || got != "secret-token-1" {
		t.Fatalf("second open Get = %q, %v", got, err)
	}
	if store.gets[legacyVaultKeychainService] != 0 {
		t.Fatalf("legacy service reads after migration = %d, want 0", store.gets[legacyVaultKeychainService])
	}
}

func TestMigratingVaultStopsOnDeniedPrimaryAndNeverSynthesizesOverExistingFile(t *testing.T) {
	vaultPath := filepath.Join(t.TempDir(), vaultFileName)
	store := newFakeServiceStore()
	vSeed := newEncryptedVault(vaultPath, newMigratingKeyStore(store))
	if err := vSeed.Set("k", "v"); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// 1. Primary denied -> must NOT fall back to legacy service.
	store.gets = map[string]int{}
	store.getErr = func(service, account string) error {
		if service == vaultKeychainService {
			return ErrVaultDenied
		}
		return nil
	}
	vDenied := newEncryptedVault(vaultPath, newMigratingKeyStore(store))
	if _, err := vDenied.Get("k"); !IsVaultDenied(err) {
		t.Fatalf("expected ErrVaultDenied, got %v", err)
	}
	if store.gets[legacyVaultKeychainService] != 0 {
		t.Fatalf("must not fall back to legacy on denial, legacy gets=%d", store.gets[legacyVaultKeychainService])
	}

	// 2. Existing vault.enc with missing master key in both services -> must NOT overwrite or synthesize.
	store.getErr = nil
	store.items = map[string]map[string]string{}
	store.sets = map[string]int{}
	vMissing := newEncryptedVault(vaultPath, newMigratingKeyStore(store))
	if err := vMissing.Set("k2", "v2"); !IsVaultUnavailable(err) {
		t.Fatalf("expected ErrVaultUnavailable when vault.enc exists without key, got %v", err)
	}
	if store.sets[vaultKeychainService] != 0 {
		t.Fatalf("must not synthesize master key over existing vault.enc, sets=%d", store.sets[vaultKeychainService])
	}
}

func TestVaultDenialCoalescingAndReset(t *testing.T) {
	vaultPath := filepath.Join(t.TempDir(), vaultFileName)
	store := newFakeServiceStore()
	// Seed vault.enc so master-key lookup is exercised on reopen.
	vSeed := newEncryptedVault(vaultPath, newMigratingKeyStore(store))
	if err := vSeed.Set("a", "secret-a"); err != nil {
		t.Fatalf("seed vault: %v", err)
	}

	var calls atomic.Int32
	store.getErr = func(service, account string) error {
		calls.Add(1)
		return ErrVaultDenied
	}
	v := newEncryptedVault(vaultPath, newMigratingKeyStore(store))

	if _, err := v.Get("a"); !IsVaultDenied(err) {
		t.Fatalf("first Get err = %v, want ErrVaultDenied", err)
	}
	firstCount := calls.Load()
	if _, err := v.Get("b"); !IsVaultDenied(err) {
		t.Fatalf("second Get err = %v, want ErrVaultDenied", err)
	}
	if calls.Load() != firstCount {
		t.Fatalf("coalesced Get invoked store again: before=%d after=%d", firstCount, calls.Load())
	}

	// Explicit user retry resets denial and allows a new attempt.
	v.ResetDenial()
	if _, err := v.Get("b"); !IsVaultDenied(err) {
		t.Fatalf("post-reset Get err = %v, want ErrVaultDenied", err)
	}
	if calls.Load() <= firstCount {
		t.Fatalf("expected new store attempt after ResetDenial")
	}
}

func TestMigratingVaultDeleteCleansBothServices(t *testing.T) {
	vaultPath := filepath.Join(t.TempDir(), vaultFileName)
	store := newFakeServiceStore()
	v := newEncryptedVault(vaultPath, newMigratingKeyStore(store))
	if err := v.Set("loris-gateway:mcp", "new-token"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	// Simulate leftover legacy per-item entry in both services.
	_ = store.SetInService(legacyVaultKeychainService, vaultKeychainLabel, "loris-gateway:prod:mcp", "old-token")
	_ = store.SetInService(vaultKeychainService, vaultKeychainLabel, "loris-gateway:prod:mcp", "old-token")

	if err := v.Delete("loris-gateway:prod:mcp"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, ok := store.items[legacyVaultKeychainService]["loris-gateway:prod:mcp"]; ok {
		t.Fatalf("legacy per-item secret was not deleted")
	}
	if _, ok := store.items[vaultKeychainService]["loris-gateway:prod:mcp"]; ok {
		t.Fatalf("primary per-item secret was not deleted")
	}
}

func TestCloudSyncPausesBackgroundReadsOnVaultDeniedUntilManualSync(t *testing.T) {
	dir := t.TempDir()
	store := newFakeServiceStore()
	var calls atomic.Int32
	store.getErr = func(service, account string) error {
		calls.Add(1)
		return ErrVaultDenied
	}
	vault := newEncryptedVault(filepath.Join(dir, vaultFileName), newMigratingKeyStore(store))
	svc, err := New(filepath.Join(dir, SettingsFileName), "dev-1", "dev-mac", vault, Hooks{})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(svc.Close)
	svc.mu.Lock()
	svc.options = Options{
		Enabled:           true,
		Automatic:         true,
		ServerURL:         "https://sync.example.test",
		SpaceID:           "space-1",
		DeviceName:        "dev-mac",
		CredentialAccount: "acct-1",
	}
	svc.status.Enabled = true
	svc.status.Connected = true
	svc.status.Automatic = true
	svc.mu.Unlock()

	// Trigger sync -> hits ErrVaultDenied and pauses background reads.
	_, _ = svc.Sync()
	afterFirst := calls.Load()
	if afterFirst == 0 {
		t.Fatalf("expected initial automatic sync to probe vault")
	}
	svc.mu.Lock()
	denied := svc.vaultDenied
	svc.mu.Unlock()
	if !denied {
		t.Fatalf("expected vaultDenied=true after denied auto sync")
	}

	// Subsequent Focus() must NOT wake or hit the vault while vaultDenied is set.
	svc.Focus()
	select {
	case <-svc.wake:
		t.Fatalf("Focus() signaled wake while paused on vault denial")
	default:
	}
	if calls.Load() != afterFirst {
		t.Fatalf("Focus() triggered vault read while paused on denial: before=%d after=%d", afterFirst, calls.Load())
	}

	// Manual Sync() clears vaultDenied and calls ResetDenial(), attempting the vault again.
	_, _ = svc.Sync()
	if calls.Load() <= afterFirst {
		t.Fatalf("manual Sync() did not retry vault after ResetDenial: before=%d after=%d", afterFirst, calls.Load())
	}
}

func TestReview3_LegacyCleanupFailureReportedAndRetried(t *testing.T) {
	vaultPath := filepath.Join(t.TempDir(), vaultFileName)
	store := newFakeServiceStore()
	v := newEncryptedVault(vaultPath, newMigratingKeyStore(store))
	if err := v.Set("loris-gateway:mcp", "v1"); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// Inject a legacy delete denial when rotating/overwriting the secret.
	delDenied := &deleteFailStore{inner: store, err: ErrVaultDenied}
	v2 := newEncryptedVault(vaultPath, newMigratingKeyStore(delDenied))
	if err := v2.Set("loris-gateway:mcp", "v2"); err == nil || !IsVaultDenied(err) {
		t.Fatalf("expected cleanup failure to be reported, got %v", err)
	}
	// Once denial clears, ResetDenial + subsequent operation retries and clears PendingDeletes.
	delDenied.err = nil
	v2.ResetDenial()
	got, err := v2.Get("loris-gateway:mcp")
	if err != nil || got != "v2" {
		t.Fatalf("Get after retry = %q, %v", got, err)
	}
	if len(v2.data.PendingDeletes) != 0 {
		t.Fatalf("expected PendingDeletes to be cleared after retry, got %+v", v2.data.PendingDeletes)
	}
}

type deleteFailStore struct {
	inner *fakeServiceStore
	err   error
}

func (d *deleteFailStore) GetInService(service, account string) (string, bool, error) {
	return d.inner.GetInService(service, account)
}
func (d *deleteFailStore) SetInService(service, label, account, secret string) error {
	return d.inner.SetInService(service, label, account, secret)
}
func (d *deleteFailStore) DeleteInService(service, account string) error {
	if d.err != nil {
		return d.err
	}
	return d.inner.DeleteInService(service, account)
}

func TestReview4_MasterKeyMigrationFailureTrackedAndRetried(t *testing.T) {
	vaultPath := filepath.Join(t.TempDir(), vaultFileName)
	store := newFakeServiceStore()
	vOld := newEncryptedVault(vaultPath, newMigratingKeyStore(&legacyOnlyStore{store}))
	if err := vOld.Set("k", "val-1"); err != nil {
		t.Fatalf("seed legacy: %v", err)
	}
	delete(store.items, vaultKeychainService)

	// Deny writing the migrated master key to the primary service.
	store.setErr = func(service, account string) error {
		if service == vaultKeychainService && account == masterKeyAccount {
			return ErrVaultDenied
		}
		return nil
	}
	vNew := newEncryptedVault(vaultPath, newMigratingKeyStore(store))
	got, err := vNew.Get("k")
	if err != nil || got != "val-1" {
		t.Fatalf("Get with legacy fallback = %q, %v", got, err)
	}
	if !vNew.MigrationPending() {
		t.Fatalf("expected MigrationPending=true when primary master key write failed")
	}
	if store.items[vaultKeychainService][masterKeyAccount] != "" {
		t.Fatalf("unexpected primary master key written despite error")
	}

	// Clear error and ResetDenial -> next operation retries migration and clears MigrationPending.
	store.setErr = nil
	vNew.ResetDenial()
	if _, err := vNew.Get("k"); err != nil {
		t.Fatalf("Get after retry: %v", err)
	}
	if vNew.MigrationPending() {
		t.Fatalf("expected MigrationPending=false after retry succeeded")
	}
	if store.items[vaultKeychainService][masterKeyAccount] == "" {
		t.Fatalf("expected primary master key to be migrated on retry")
	}
}

func TestReview5_PerAccountDenialLatchedWithoutBlockingOtherAccounts(t *testing.T) {
	vaultPath := filepath.Join(t.TempDir(), vaultFileName)
	store := newFakeServiceStore()
	_ = store.SetInService(legacyVaultKeychainService, vaultKeychainLabel, "acct-ok", "ok-secret")
	var deniedCalls atomic.Int32
	store.getErr = func(service, account string) error {
		if account == "acct-denied" {
			deniedCalls.Add(1)
			return ErrVaultDenied
		}
		return nil
	}
	v := newEncryptedVault(vaultPath, newMigratingKeyStore(store))

	// Calling Get on the denied legacy account 3 times must only hit the store once.
	for i := 0; i < 3; i++ {
		if _, err := v.Get("acct-denied"); !IsVaultDenied(err) {
			t.Fatalf("call %d err = %v, want ErrVaultDenied", i+1, err)
		}
	}
	if deniedCalls.Load() != 1 {
		t.Fatalf("denied legacy account hit store %d times, want 1", deniedCalls.Load())
	}

	// Unrelated legacy account must NOT be blocked by acct-denied.
	got, err := v.Get("acct-ok")
	if err != nil || got != "ok-secret" {
		t.Fatalf("unrelated account blocked: got=%q err=%v", got, err)
	}

	// Explicit ResetDenial allows retrying acct-denied.
	v.ResetDenial()
	_, _ = v.Get("acct-denied")
	if deniedCalls.Load() != 2 {
		t.Fatalf("expected retry after ResetDenial, calls=%d", deniedCalls.Load())
	}
}
