package gateway

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/model"
)

func decodeRebindDraft(t *testing.T, refsField string) ResourceInput {
	t.Helper()
	raw := `{
		"id":"legacy-db","name":"legacy-db","type":"mysql",
		"tunnelId":1,"policyId":"sql-readonly","username":"default",
		"timeoutSeconds":120,"maxRows":1000,"password":"new-secret"` + refsField + `
	}`
	var in ResourceInput
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		t.Fatal(err)
	}
	return in
}

func TestBoundDraftAcceptsEmptyJumperRefsShapes(t *testing.T) {
	shapes := []struct {
		name  string
		field string
	}{
		{name: "omitted", field: ""},
		{name: "null", field: `,"jumperRefs":null`},
		{name: "empty", field: `,"jumperRefs":[]`},
	}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			s, v := legacyDatabaseFixture(t)
			ctx := context.Background()
			old := s.data.Resources[0]
			input := decodeRebindDraft(t, shape.field)
			proof, err := s.TestDraft(ctx, input)
			if err != nil {
				t.Fatalf("draft test with %s jumperRefs: %v", shape.name, err)
			}
			state, err := s.RebindResource(RebindInput{
				ID: old.ID, TunnelID: 1, ExpectedTargetHost: old.TargetHost, ExpectedTargetPort: old.TargetPort,
				Password: "new-secret", VerificationToken: proof.VerificationToken,
			})
			if err != nil {
				t.Fatalf("rebind with %s jumperRefs: %v", shape.name, err)
			}
			if len(state.Resources) != 1 {
				t.Fatalf("rebind must keep one resource, got %d", len(state.Resources))
			}
			row := state.Resources[0]
			if row.ID != old.ID || row.PolicyID != old.PolicyID || row.Username != old.Username {
				t.Fatalf("rebind must preserve identity and policy: %+v", row)
			}
			if row.Enabled || !row.Verified || row.TargetMode != "" || row.TunnelID != 1 {
				t.Fatalf("unexpected rebound state: enabled=%v verified=%v mode=%q tunnel=%d", row.Enabled, row.Verified, row.TargetMode, row.TunnelID)
			}
			if secret, _ := v[s.credentialKey(row.CredentialRef)]; secret != "new-secret" {
				t.Fatalf("unexpected stored credential: %q", secret)
			}
			if _, ok := v[s.credentialKey("legacy-ref")]; ok {
				t.Fatal("old credential must be removed after successful rebind")
			}
		})
	}
}

func TestBoundSaveAcceptsEmptyJumperRefsShape(t *testing.T) {
	s, _, _ := independentFixture(t)
	ctx := context.Background()
	if _, err := s.storage.Update(func(c *conf.Config) error {
		c.Tunnels = []model.Tunnel{{ID: 1, Name: "db-tunnel", RemoteHost: "db.example", RemotePort: 3306, JumperIDs: []int{1}}}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var bound ResourceInput
	raw := `{
		"name":"bound-db","type":"mysql","tunnelId":1,"policyId":"sql-readonly",
		"username":"default","timeoutSeconds":120,"maxRows":1000,"password":"secret","jumperRefs":[]
	}`
	if err := json.Unmarshal([]byte(raw), &bound); err != nil {
		t.Fatal(err)
	}
	proof, err := s.TestDraft(ctx, bound)
	if err != nil {
		t.Fatalf("bound draft with empty jumperRefs: %v", err)
	}
	bound.VerificationToken = proof.VerificationToken
	state, err := s.SaveResource(bound)
	if err != nil {
		t.Fatalf("bound save with empty jumperRefs: %v", err)
	}
	if len(state.Resources) != 1 || !state.Resources[0].Verified || state.Resources[0].Enabled {
		t.Fatalf("unexpected bound save state: %+v", state.Resources)
	}
}

func TestRebindRejectsChangedTargetChainAccountOrPolicy(t *testing.T) {
	s, v := legacyDatabaseFixture(t)
	ctx := context.Background()
	old := s.data.Resources[0]

	// Token issued for a different tunnel must not bind this record.
	other := decodeRebindDraft(t, `,"jumperRefs":[]`)
	other.TunnelID = 2
	proof, err := s.TestDraft(ctx, other)
	if err != nil {
		t.Fatalf("draft for other tunnel: %v", err)
	}
	if _, err := s.RebindResource(RebindInput{
		ID: old.ID, TunnelID: 1, ExpectedTargetHost: old.TargetHost, ExpectedTargetPort: old.TargetPort,
		Password: "new-secret", VerificationToken: proof.VerificationToken,
	}); err == nil || err.Error() != "RESOURCE_CHANGED" {
		t.Fatalf("expected RESOURCE_CHANGED for changed chain, got %v", err)
	}

	// Token issued for a different username must not bind this record.
	otherUser := decodeRebindDraft(t, `,"jumperRefs":[]`)
	otherUser.Username = "other"
	proof, err = s.TestDraft(ctx, otherUser)
	if err != nil {
		t.Fatalf("draft for other username: %v", err)
	}
	if _, err := s.RebindResource(RebindInput{
		ID: old.ID, TunnelID: 1, ExpectedTargetHost: old.TargetHost, ExpectedTargetPort: old.TargetPort,
		Password: "new-secret", VerificationToken: proof.VerificationToken,
	}); err == nil || err.Error() != "RESOURCE_CHANGED" {
		t.Fatalf("expected RESOURCE_CHANGED for changed account, got %v", err)
	}

	// Token issued for a different policy must not bind this record.
	otherPolicy := decodeRebindDraft(t, `,"jumperRefs":[]`)
	otherPolicy.PolicyID = "sql-readwrite"
	if proof, err = s.TestDraft(ctx, otherPolicy); err == nil {
		if _, err = s.RebindResource(RebindInput{
			ID: old.ID, TunnelID: 1, ExpectedTargetHost: old.TargetHost, ExpectedTargetPort: old.TargetPort,
			Password: "new-secret", VerificationToken: proof.VerificationToken,
		}); err == nil || err.Error() != "RESOURCE_CHANGED" {
			t.Fatalf("expected changed policy to be rejected, got %v", err)
		}
	}

	// Changed expected target is rejected before consuming the token.
	if _, err := s.RebindResource(RebindInput{
		ID: old.ID, TunnelID: 1, ExpectedTargetHost: "changed.example", ExpectedTargetPort: old.TargetPort,
		Password: "new-secret", VerificationToken: "token",
	}); err == nil || err.Error() != "RESOURCE_CHANGED" {
		t.Fatalf("expected RESOURCE_CHANGED for changed target, got %v", err)
	}

	if len(s.data.Resources) != 1 || s.data.Resources[0].TargetMode != "direct" || s.data.Resources[0].ID != old.ID {
		t.Fatalf("failed rebind must preserve the original record: %+v", s.data.Resources)
	}
	if secret, ok := v[s.credentialKey("legacy-ref")]; !ok || secret != "old-secret" {
		t.Fatal("failed rebind must keep the original credential")
	}
}

func TestRebindAllowsEmptyPasswordForCredentiallessLegacy(t *testing.T) {
	s, v := legacyDatabaseFixture(t)
	ctx := context.Background()
	s.mu.Lock()
	next := s.copyData()
	next.Resources[0].CredentialRef = ""
	next.Resources[0].CredentialRoute = ""
	if err := s.save(next); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	delete(v, s.credentialKey("legacy-ref"))
	s.mu.Unlock()

	old := s.data.Resources[0]
	input := decodeRebindDraft(t, `,"jumperRefs":[]`)
	input.Password = ""
	proof, err := s.TestDraft(ctx, input)
	if err != nil {
		t.Fatalf("credential-less legacy draft test: %v", err)
	}
	state, err := s.RebindResource(RebindInput{
		ID: old.ID, TunnelID: 1, ExpectedTargetHost: old.TargetHost, ExpectedTargetPort: old.TargetPort,
		Password: "", VerificationToken: proof.VerificationToken,
	})
	if err != nil {
		t.Fatalf("credential-less legacy rebind: %v", err)
	}
	row := state.Resources[0]
	if row.CredentialRef != "" {
		t.Fatalf("credential-less rebind must not write a credential reference: %q", row.CredentialRef)
	}
	if row.Enabled || !row.Verified || row.TunnelID != 1 {
		t.Fatalf("unexpected rebound state: %+v", row)
	}
	for key := range v {
		if strings.Contains(key, row.ID) || (row.CredentialRef != "" && strings.Contains(key, row.CredentialRef)) {
			t.Fatalf("unexpected stored credential for credential-less rebind: %q", key)
		}
	}

	// A legacy connection that does hold a credential still requires a new
	// password when its route changes.
	s2, _ := legacyDatabaseFixture(t)
	old2 := s2.data.Resources[0]
	noPassword := decodeRebindDraft(t, `,"jumperRefs":[]`)
	noPassword.Password = ""
	if _, err := s2.TestDraft(ctx, noPassword); err == nil || err.Error() != "PASSWORD_REQUIRED" {
		t.Fatalf("expected PASSWORD_REQUIRED for legacy with credential, got %v", err)
	}
	if _, err := s2.RebindResource(RebindInput{
		ID: old2.ID, TunnelID: 1, ExpectedTargetHost: old2.TargetHost, ExpectedTargetPort: old2.TargetPort,
		Password: "", VerificationToken: "token",
	}); err == nil {
		t.Fatal("rebind without password must fail for legacy with credential")
	}
}

func TestBoundDraftRejectsIndependentJumperRefs(t *testing.T) {
	s, _ := legacyDatabaseFixture(t)
	input := decodeRebindDraft(t, `,"jumperRefs":["sync-1"]`)
	if _, err := s.TestDraft(context.Background(), input); err == nil || err.Error() != "INVALID_TARGET" {
		t.Fatalf("expected INVALID_TARGET, got %v", err)
	}
}

func TestBoundDraftAndSaveRejectStaleExpectedRoute(t *testing.T) {
	s, _ := legacyDatabaseFixture(t)
	input := decodeRebindDraft(t, "")
	input.ID = ""
	input.Name = "new-db"
	input.ExpectedTunnelRoute = &BoundTunnelRoute{
		RemoteHost: "different.example", RemotePort: 3306, JumperIDs: []int{1},
	}
	if _, err := s.TestDraft(context.Background(), input); err == nil || err.Error() != "RESOURCE_CHANGED" {
		t.Fatalf("expected stale draft route to be rejected, got %v", err)
	}
	if _, err := s.SaveResource(input); err == nil || err.Error() != "RESOURCE_CHANGED" {
		t.Fatalf("expected stale save route to be rejected, got %v", err)
	}

	input.ExpectedTunnelRoute.RemoteHost = "db.example"
	proof, err := s.TestDraft(context.Background(), input)
	if err != nil {
		t.Fatalf("expected test with current route to pass, got %v", err)
	}
	input.VerificationToken = proof.VerificationToken
	if _, err := s.SaveResource(input); err != nil {
		t.Fatalf("expected save with current route to pass, got %v", err)
	}
}
