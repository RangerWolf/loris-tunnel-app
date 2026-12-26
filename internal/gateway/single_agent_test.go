package gateway

import (
	"path/filepath"
	"testing"

	"loris-tunnel/internal/cloudsync"
	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/model"
)

func seedSingleAgentEnv(t *testing.T) (*conf.Storage, *countingVault, *Service, string) {
	t.Helper()
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	if _, err := storage.Update(func(c *conf.Config) error {
		c.Jumpers = []model.Jumper{
			{ID: 1, SyncID: "jmp-1", Name: "jump-1", Host: "jump.example.com", Port: 22, User: "ops", AuthType: "ssh_agent"},
		}
		c.Tunnels = []model.Tunnel{
			{ID: 10, SyncID: "tun-10", Name: "icocn-mysql", Provider: model.ProviderSSH, Mode: "local", LocalHost: "127.0.0.1", LocalPort: 3312, RemoteHost: "127.0.0.1", RemotePort: 3306, JumperIDs: []int{1}},
			{ID: 11, SyncID: "tun-11", Name: "other-mysql", Provider: model.ProviderSSH, Mode: "local", LocalHost: "127.0.0.1", LocalPort: 3313, RemoteHost: "127.0.0.1", RemotePort: 3306, JumperIDs: []int{1}},
		}
		return nil
	}); err != nil {
		t.Fatalf("seed config: %v", err)
	}
	vault := newCountingVault(map[string]string{
		"loris-gateway:dev:fingerprint": "fp-key-single",
	})
	gwPath := filepath.Join(dir, "gateway.toml")
	svc, err := New(storage, vault, gwPath, "dev")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(svc.Close)
	return storage, vault, svc, gwPath
}

func TestSingleAgentConstraintAndHasSavedPassword(t *testing.T) {
	storage, vault, svc, _ := seedSingleAgentEnv(t)

	// Save first bound database resource on tunnel 10.
	st, err := svc.SaveResource(ResourceInput{
		Resource: Resource{
			Name:           "icocn-mysql",
			Type:           "mysql",
			TunnelID:       10,
			PolicyID:       "sql-readonly",
			Username:       "root",
			Database:       "app",
			TimeoutSeconds: 30,
			MaxRows:        500,
		},
		Password: "secret-1",
	})
	if err != nil {
		t.Fatalf("SaveResource first: %v", err)
	}
	if len(st.Resources) != 1 || !st.Resources[0].HasSavedPassword {
		t.Fatalf("expected 1 resource with HasSavedPassword=true, got %+v", st.Resources)
	}
	firstID := st.Resources[0].ID

	// Attempting to create a SECOND bound DB account on tunnel 10 must return AGENT_ACCOUNT_EXISTS.
	if _, err := svc.SaveResource(ResourceInput{
		Resource: Resource{
			Name:           "icocn-mysql-2",
			Type:           "mysql",
			TunnelID:       10,
			PolicyID:       "sql-readonly",
			Username:       "reader",
			Database:       "app",
			TimeoutSeconds: 30,
			MaxRows:        500,
		},
		Password: "secret-2",
	}); err == nil || err.Error() != "AGENT_ACCOUNT_EXISTS" {
		t.Fatalf("expected AGENT_ACCOUNT_EXISTS for second account on same tunnel, got %v", err)
	}

	// Editing the SAME resource ID on tunnel 10 succeeds without re-entering password.
	st, err = svc.SaveResource(ResourceInput{
		Resource: Resource{
			ID:             firstID,
			Name:           "icocn-mysql-renamed",
			Type:           "mysql",
			TunnelID:       10,
			PolicyID:       "sql-readonly",
			Username:       "root",
			Database:       "app",
			TimeoutSeconds: 60,
			MaxRows:        500,
		},
	})
	if err != nil {
		t.Fatalf("edit same resource without password: %v", err)
	}
	if len(st.Resources) != 1 || st.Resources[0].ID != firstID || st.Resources[0].Name != "icocn-mysql-renamed" || !st.Resources[0].HasSavedPassword {
		t.Fatalf("unexpected state after edit: %+v", st.Resources)
	}

	// Creating a DB account on tunnel 11 (same remote host/port/user) is allowed independently.
	st, err = svc.SaveResource(ResourceInput{
		Resource: Resource{
			Name:           "other-mysql",
			Type:           "mysql",
			TunnelID:       11,
			PolicyID:       "sql-readonly",
			Username:       "root",
			Database:       "app",
			TimeoutSeconds: 30,
			MaxRows:        500,
		},
		Password: "secret-other",
	})
	if err != nil {
		t.Fatalf("SaveResource on different tunnel: %v", err)
	}
	if len(st.Resources) != 2 {
		t.Fatalf("expected 2 resources across two tunnels, got %d", len(st.Resources))
	}

	// State() reports HasSavedPassword with zero vault calls.
	gBefore, sBefore, dBefore := vault.totals()
	st, err = svc.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	gAfter, sAfter, dAfter := vault.totals()
	if gBefore != gAfter || sBefore != sAfter || dBefore != dAfter {
		t.Fatalf("State() touched vault when computing HasSavedPassword")
	}
	_ = storage
}

func TestSingleAgentRevealPasswordAndDenialSafety(t *testing.T) {
	_, vault, svc, _ := seedSingleAgentEnv(t)

	st, err := svc.SaveResource(ResourceInput{
		Resource: Resource{
			Name:           "icocn-mysql",
			Type:           "mysql",
			TunnelID:       10,
			PolicyID:       "sql-readonly",
			Username:       "root",
			TimeoutSeconds: 30,
			MaxRows:        500,
		},
		Password: "my-db-password",
	})
	if err != nil {
		t.Fatalf("SaveResource: %v", err)
	}
	resID := st.Resources[0].ID

	// Wrong tunnel ID is rejected.
	if _, err := svc.RevealTunnelAgentPassword(11, resID); err == nil || err.Error() != "RESOURCE_CHANGED" {
		t.Fatalf("wrong tunnel reveal = %v, want RESOURCE_CHANGED", err)
	}

	// Matching tunnel ID reveals saved password.
	pw, err := svc.RevealTunnelAgentPassword(10, resID)
	if err != nil || pw != "my-db-password" {
		t.Fatalf("RevealTunnelAgentPassword = %q, %v; want my-db-password", pw, err)
	}

	// Vault denial returns VAULT_DENIED and preserves resource and password flag.
	vault.getErr = cloudsync.ErrVaultDenied
	if _, err := svc.RevealTunnelAgentPassword(10, resID); err == nil || err.Error() != "VAULT_DENIED" {
		t.Fatalf("denied reveal = %v, want VAULT_DENIED", err)
	}
	st, _ = svc.State()
	if len(st.Resources) != 1 || !st.Resources[0].HasSavedPassword {
		t.Fatalf("resource lost HasSavedPassword after vault denial: %+v", st.Resources)
	}
}

func TestSingleAgentResolveDuplicateTunnelAgents(t *testing.T) {
	_, vault, svc, _ := seedSingleAgentEnv(t)

	// Simulate two legacy duplicate resources bound to tunnel 10.
	_ = vault.Set("loris-gateway:dev:cred-1", "pw-1")
	_ = vault.Set("loris-gateway:dev:cred-2", "pw-2")
	svc.mu.Lock()
	next := svc.copyData()
	next.Resources = append(next.Resources,
		Resource{
			ID: "dup-1", Name: "icocn-mysql", Type: "mysql", TunnelID: 10, TunnelRef: "tun-10",
			PolicyID: "sql-readonly", Enabled: true, Username: "root", Database: "app",
			Fingerprint: "fp-1", CredentialRef: "cred-1", TimeoutSeconds: 30, MaxRows: 500,
		},
		Resource{
			ID: "dup-2", Name: "icocn-mysql-2", Type: "mysql", TunnelID: 10, TunnelRef: "tun-10",
			PolicyID: "sql-readonly", Enabled: true, Username: "root", Database: "app",
			Fingerprint: "fp-2", CredentialRef: "cred-2", TimeoutSeconds: 30, MaxRows: 500,
		},
	)
	if err := svc.save(next); err != nil {
		svc.mu.Unlock()
		t.Fatalf("seed duplicates: %v", err)
	}
	svc.mu.Unlock()

	// Stale ExpectedIDs must fail with RESOURCE_CHANGED without mutating anything.
	if _, err := svc.ResolveDuplicateTunnelAgents(ResolveDuplicateInput{
		TunnelID:    10,
		KeepID:      "dup-1",
		ExpectedIDs: []string{"dup-1", "dup-other"},
	}); err == nil || err.Error() != "RESOURCE_CHANGED" {
		t.Fatalf("expected RESOURCE_CHANGED for stale ExpectedIDs, got %v", err)
	}

	// Confirm keeping dup-1 and removing dup-2.
	st, err := svc.ResolveDuplicateTunnelAgents(ResolveDuplicateInput{
		TunnelID:    10,
		KeepID:      "dup-1",
		ExpectedIDs: []string{"dup-2", "dup-1"},
	})
	if err != nil {
		t.Fatalf("ResolveDuplicateTunnelAgents: %v", err)
	}
	if len(st.Resources) != 1 || st.Resources[0].ID != "dup-1" || !st.Resources[0].Enabled || !st.Resources[0].HasSavedPassword {
		t.Fatalf("unexpected state after resolving duplicates: %+v", st.Resources)
	}
	// dup-1 credential must still exist; dup-2 credential must be deleted.
	if vault.data["loris-gateway:dev:cred-1"] != "pw-1" {
		t.Fatalf("kept credential was lost")
	}
	if _, exists := vault.data["loris-gateway:dev:cred-2"]; exists {
		t.Fatalf("removed duplicate credential was not cleaned up")
	}
}

func TestReviewP2_4_SuspendPreservesDiskAuthorizationOnRollback(t *testing.T) {
	_, _, svc, _ := seedSingleAgentEnv(t)

	svc.mu.Lock()
	next := svc.copyData()
	next.Resources = append(next.Resources, Resource{
		ID: "res-susp", Name: "icocn-mysql", Type: "mysql", TunnelID: 10, TunnelRef: "tun-10",
		PolicyID: "sql-readonly", Enabled: true, Username: "root", Database: "app",
		Fingerprint: "fp-valid", CredentialRef: "cred-susp", TimeoutSeconds: 30, MaxRows: 500,
	})
	if err := svc.save(next); err != nil {
		svc.mu.Unlock()
		t.Fatalf("save: %v", err)
	}
	svc.verifiedInSession["res-susp"] = "fp-valid"
	svc.mu.Unlock()

	// Suspend pauses session verification without wiping disk Enabled/Fingerprint.
	svc.SuspendTunnelAuthorization(10)
	st, err := svc.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if len(st.Resources) != 1 || !st.Resources[0].Enabled || st.Resources[0].Fingerprint != "fp-valid" || !st.Resources[0].VerificationPending {
		t.Fatalf("SuspendTunnelAuthorization wiped disk authorization: %+v", st.Resources)
	}
}
