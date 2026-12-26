package gateway

import (
	"context"
	"strings"
	"testing"

	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/model"
)

func legacyDatabaseFixture(t *testing.T) (*Service, memoryVault) {
	t.Helper()
	s, v, _ := independentFixture(t)
	if _, err := s.storage.Update(func(c *conf.Config) error {
		for i := range c.Jumpers {
			c.Jumpers[i].SyncID = "sync-1"
		}
		c.Tunnels = []model.Tunnel{
			{ID: 1, Name: "db-tunnel", RemoteHost: "db.example", RemotePort: 3306, JumperIDs: []int{1}},
			{ID: 2, Name: "db-tunnel-2", RemoteHost: "db.example", RemotePort: 3306, JumperIDs: []int{1}},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	legacy := Resource{
		ID: "legacy-db", Name: "legacy-db", Type: "mysql", TargetMode: "direct",
		TargetHost: "db.example", TargetPort: 3306, JumperRefs: []string{"sync-1"},
		PolicyID: "sql-readonly", Username: "default", TimeoutSeconds: 120, MaxRows: 1000,
		CredentialRef: "legacy-ref",
	}
	next := s.copyData()
	next.Resources = []Resource{legacy}
	if err := s.vault.Set(s.credentialKey("legacy-ref"), "old-secret"); err != nil {
		t.Fatal(err)
	}
	if err := s.vault.Set(s.credentialKey("fingerprint"), randomSecret()); err != nil {
		t.Fatal(err)
	}
	cfg, err := s.storage.Load()
	if err != nil {
		t.Fatal(err)
	}
	target, chain, _, err := s.resolve(cfg, legacy)
	if err != nil {
		t.Fatal(err)
	}
	legacy.CredentialRoute = credentialRoute(target, chain)
	next.Resources = []Resource{legacy}
	if err := s.save(next); err != nil {
		t.Fatal(err)
	}
	return s, v
}

func boundDraftInput(r Resource, tunnelID int, password string) ResourceInput {
	return ResourceInput{
		Resource: Resource{
			ID: r.ID, Name: r.Name, Type: r.Type, TunnelID: tunnelID,
			PolicyID: r.PolicyID, Username: r.Username, AuthType: r.AuthType,
			Database: r.Database, CLIPath: r.CLIPath, TLS: r.TLS,
			TimeoutSeconds: r.TimeoutSeconds, MaxRows: r.MaxRows,
			BypassHostVerification: r.BypassHostVerification,
		},
		Password: password,
	}
}

func TestSaveResourceRejectsNewDirectDatabase(t *testing.T) {
	s, v, in := independentFixture(t)
	ctx := context.Background()
	direct := ResourceInput{
		Resource: Resource{
			Name: "direct-db", Type: "mysql", TargetMode: "direct", TargetHost: "db.example",
			TargetPort: 3306, PolicyID: "sql-readonly", Username: "default", TimeoutSeconds: 120, MaxRows: 1000,
		},
		Password:  "secret",
		JumperIDs: []int{1},
	}
	proof, err := s.TestDraft(ctx, direct)
	if err != nil {
		t.Fatalf("direct draft test must stay available: %v", err)
	}
	direct.VerificationToken = proof.VerificationToken
	if _, err := s.SaveResource(direct); err == nil || !strings.Contains(err.Error(), "bound to an SSH local tunnel") {
		t.Fatalf("expected new direct database to be rejected, got %v", err)
	}
	if len(s.data.Resources) != 0 || len(v) != 0 {
		t.Fatal("rejected direct save must not write anything")
	}
	_ = in

	// A bound database cannot be converted back to direct through save.
	bound := ResourceInput{
		Resource: Resource{
			Name: "bound-db", Type: "mysql", TunnelID: 1, PolicyID: "sql-readonly",
			Username: "default", TimeoutSeconds: 120, MaxRows: 1000,
		},
		Password: "secret",
	}
	if _, err := s.storage.Update(func(c *conf.Config) error {
		c.Tunnels = []model.Tunnel{{ID: 1, Name: "db-tunnel", RemoteHost: "db.example", RemotePort: 3306, JumperIDs: []int{1}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	proof, err = s.TestDraft(ctx, bound)
	if err != nil {
		t.Fatalf("bound draft: %v", err)
	}
	bound.VerificationToken = proof.VerificationToken
	state, err := s.SaveResource(bound)
	if err != nil {
		t.Fatalf("bound save: %v", err)
	}
	row := state.Resources[0]
	convert := boundDraftInput(row.Resource, 0, "secret")
	convert.TargetMode = "direct"
	convert.TargetHost = "db.example"
	convert.TargetPort = 3306
	convert.JumperIDs = []int{1}
	proof, err = s.TestDraft(ctx, convert)
	if err != nil {
		t.Fatalf("direct conversion draft: %v", err)
	}
	convert.VerificationToken = proof.VerificationToken
	if _, err := s.SaveResource(convert); err == nil || !strings.Contains(err.Error(), "bound to an SSH local tunnel") {
		t.Fatalf("expected bound-to-direct conversion to be rejected, got %v", err)
	}
	cfg, _ := s.storage.Load()
	_ = cfg
	if len(s.data.Resources) != 1 || s.data.Resources[0].TargetMode != "" {
		t.Fatal("conversion attempt must preserve the bound resource")
	}
}

func TestLegacyDirectDatabaseRemainsEditable(t *testing.T) {
	s, _ := legacyDatabaseFixture(t)
	ctx := context.Background()
	old := s.data.Resources[0]
	input := ResourceInput{
		Resource: Resource{
			ID: old.ID, Name: "renamed-db", Type: old.Type, TargetMode: "direct",
			TargetHost: old.TargetHost, TargetPort: old.TargetPort, JumperRefs: old.JumperRefs,
			PolicyID: old.PolicyID, Username: old.Username, TimeoutSeconds: old.TimeoutSeconds, MaxRows: old.MaxRows,
		},
		Password:  "",
		JumperIDs: []int{1},
	}
	proof, err := s.TestDraft(ctx, input)
	if err != nil {
		t.Fatalf("legacy direct database draft test: %v", err)
	}
	input.VerificationToken = proof.VerificationToken
	state, err := s.SaveResource(input)
	if err != nil {
		t.Fatalf("legacy direct database edit: %v", err)
	}
	if len(state.Resources) != 1 || state.Resources[0].ID != old.ID || state.Resources[0].Name != "renamed-db" || state.Resources[0].TargetMode != "direct" {
		t.Fatalf("unexpected legacy edit result: %+v", state.Resources)
	}
	if !state.Resources[0].Verified {
		t.Fatal("editing the legacy direct database should preserve verification")
	}
}

func TestRebindLegacyDatabasePreservesIdentityAndRevokesAccess(t *testing.T) {
	s, v := legacyDatabaseFixture(t)
	ctx := context.Background()
	old := s.data.Resources[0]
	input := boundDraftInput(old, 1, "new-secret")
	proof, err := s.TestDraft(ctx, input)
	if err != nil {
		t.Fatalf("bound draft test: %v", err)
	}
	// Verify the draft does not mutate the stored record.
	if got := s.data.Resources[0]; got.TargetMode != "direct" || got.ID != old.ID {
		t.Fatal("draft changed stored legacy resource")
	}
	state, err := s.RebindResource(RebindInput{
		ID: old.ID, TunnelID: 1, ExpectedTargetHost: old.TargetHost, ExpectedTargetPort: old.TargetPort,
		Password: "new-secret", VerificationToken: proof.VerificationToken,
	})
	if err != nil {
		t.Fatalf("rebind: %v", err)
	}
	if len(state.Resources) != 1 {
		t.Fatalf("rebind must keep exactly one resource, got %d", len(state.Resources))
	}
	row := state.Resources[0]
	if row.ID != old.ID || row.PolicyID != old.PolicyID || row.Username != old.Username || row.Type != "mysql" {
		t.Fatalf("rebind must preserve identity and policy: %+v", row)
	}
	if row.TargetMode != "" || row.TunnelID != 1 || row.TunnelRef == "" || row.TargetHost != "" || row.TargetPort != 0 {
		t.Fatalf("rebind did not produce a bound resource: %+v", row)
	}
	if row.Enabled || !row.Verified {
		t.Fatalf("rebound resource must be verified but not allowed: enabled=%v verified=%v", row.Enabled, row.Verified)
	}
	if row.CredentialRef == "" || row.CredentialRef == old.CredentialRef {
		t.Fatalf("credential must rotate to the new route: %q", row.CredentialRef)
	}
	if secret, _ := v[s.credentialKey(row.CredentialRef)]; secret != "new-secret" {
		t.Fatalf("unexpected stored credential: %q", secret)
	}
	if _, ok := v[s.credentialKey("legacy-ref")]; ok {
		t.Fatal("old credential must be removed after successful rebind")
	}
	cfg, _ := s.storage.Load()
	_ = cfg
	// The bound resource is now listed and resolvable with the tunnel's chain.
	if err := s.CheckTunnelDeletion(1); err == nil {
		t.Fatal("rebound resource must protect its tunnel from deletion")
	}
	// The token is single use.
	if _, err := s.RebindResource(RebindInput{
		ID: old.ID, TunnelID: 1, ExpectedTargetHost: "db.example", ExpectedTargetPort: 3306,
		Password: "new-secret", VerificationToken: proof.VerificationToken,
	}); err == nil {
		t.Fatal("reused rebind token must be rejected")
	}
}

func TestRebindFailureKeepsLegacyRecord(t *testing.T) {
	s, v := legacyDatabaseFixture(t)
	ctx := context.Background()
	old := s.data.Resources[0]

	// Wrong expected record.
	if _, err := s.RebindResource(RebindInput{
		ID: old.ID, TunnelID: 1, ExpectedTargetHost: "other.example", ExpectedTargetPort: 3306,
		Password: "new-secret", VerificationToken: "token",
	}); err == nil || err.Error() != "RESOURCE_CHANGED" {
		t.Fatalf("expected RESOURCE_CHANGED, got %v", err)
	}
	// Missing verification token.
	if _, err := s.RebindResource(RebindInput{
		ID: old.ID, TunnelID: 1, ExpectedTargetHost: old.TargetHost, ExpectedTargetPort: old.TargetPort,
		Password: "new-secret",
	}); err == nil || !strings.Contains(err.Error(), "verification required") {
		t.Fatalf("expected verification requirement, got %v", err)
	}
	// Token for another tunnel must not bind this record.
	input := boundDraftInput(old, 2, "new-secret")
	proof, err := s.TestDraft(ctx, input)
	if err != nil {
		t.Fatalf("draft test: %v", err)
	}
	if _, err := s.RebindResource(RebindInput{
		ID: old.ID, TunnelID: 1, ExpectedTargetHost: old.TargetHost, ExpectedTargetPort: old.TargetPort,
		Password: "new-secret", VerificationToken: proof.VerificationToken,
	}); err == nil || err.Error() != "RESOURCE_CHANGED" {
		t.Fatalf("expected RESOURCE_CHANGED for mismatched target, got %v", err)
	}
	// Token for a different password must not be reused.
	input = boundDraftInput(old, 1, "another-secret")
	proof, err = s.TestDraft(ctx, input)
	if err != nil {
		t.Fatalf("draft test: %v", err)
	}
	if _, err := s.RebindResource(RebindInput{
		ID: old.ID, TunnelID: 1, ExpectedTargetHost: old.TargetHost, ExpectedTargetPort: old.TargetPort,
		Password: "new-secret", VerificationToken: proof.VerificationToken,
	}); err == nil || err.Error() != "RESOURCE_CHANGED" {
		t.Fatalf("expected RESOURCE_CHANGED for mismatched password, got %v", err)
	}
	if len(s.data.Resources) != 1 || s.data.Resources[0].TargetMode != "direct" || s.data.Resources[0].ID != old.ID {
		t.Fatalf("failed rebind must preserve the original record: %+v", s.data.Resources)
	}
	if secret, ok := v[s.credentialKey("legacy-ref")]; !ok || secret != "old-secret" {
		t.Fatal("failed rebind must keep the original credential")
	}
	// Non-legacy resources are rejected by the migration path.
	bound := Resource{ID: "bound-1", Name: "bound", Type: "mysql", TunnelID: 1, PolicyID: "sql-readonly", Username: "default"}
	s.mu.Lock()
	next := s.copyData()
	next.Resources = []Resource{bound}
	if err := s.save(next); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	s.mu.Unlock()
	if _, err := s.RebindResource(RebindInput{ID: "bound-1", TunnelID: 1, ExpectedTargetHost: "", ExpectedTargetPort: 0}); err == nil {
		t.Fatal("bound resources must not use the legacy migration path")
	}
}
