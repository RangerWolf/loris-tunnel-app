package gateway

import (
	"context"
	"strings"
	"testing"

	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/model"
	"loris-tunnel/internal/testssh"
)

func TestOptionalUsernameEngines(t *testing.T) {
	policies := []Policy{{ID: "sql-readonly", Type: "sql", Mode: "readonly"}}
	for _, kind := range []string{"redis", "elasticsearch", "mongodb"} {
		r := Resource{Name: "optional-user", Type: kind, PolicyID: "sql-readonly", TimeoutSeconds: 120, MaxRows: 1000}
		if err := normalizeResource(&r, policies); err != nil {
			t.Fatalf("%s without username must be accepted: %v", kind, err)
		}
	}
	for _, kind := range []string{"mysql", "postgres", "clickhouse", "doris"} {
		r := Resource{Name: "required-user", Type: kind, PolicyID: "sql-readonly", TimeoutSeconds: 120, MaxRows: 1000}
		err := normalizeResource(&r, policies)
		if err == nil || !strings.Contains(err.Error(), "username") {
			t.Fatalf("%s without username must be rejected, got %v", kind, err)
		}
	}
}

func TestRedisWithoutUsernameDraftSaveAndRebind(t *testing.T) {
	s, _, _ := testService(t)
	jump := testssh.Start(t, "jump", func(command string) string {
		switch {
		case strings.Contains(command, "--version"):
			return "redis-cli 7.2.0"
		case strings.Contains(command, "redis-cli"):
			return "PONG\n"
		}
		return ""
	})
	jump.ID = 1
	jump.Name = "redis jump"
	jump.SyncID = "sync-1"
	if _, err := s.storage.Update(func(c *conf.Config) error {
		c.Tunnels = []model.Tunnel{{
			ID: 1, Name: "redis-tunnel", RemoteHost: "db.example", RemotePort: 6379, JumperIDs: []int{1},
		}}
		c.Jumpers = []model.Jumper{jump}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// A single Redis connection without a username or password can be tested
	// and saved without writing an empty credential reference.
	in := ResourceInput{
		Resource: Resource{
			Name: "cache", Type: "redis", TunnelID: 1, PolicyID: "sql-readonly",
			Database: "0", TimeoutSeconds: 120, MaxRows: 1000,
		},
		Password: "",
	}
	proof, err := s.TestDraft(ctx, in)
	if err != nil || proof.VerificationToken == "" {
		t.Fatalf("redis draft without username: %+v %v", proof, err)
	}
	in.VerificationToken = proof.VerificationToken
	state, err := s.SaveResource(in)
	if err != nil {
		t.Fatalf("redis save without username: %v", err)
	}
	if len(state.Resources) != 1 {
		t.Fatalf("expected one resource, got %d", len(state.Resources))
	}
	row := state.Resources[0]
	if !row.Verified || row.Enabled || row.CredentialRef != "" || row.Username != "" {
		t.Fatalf("unexpected redis save state: %+v", row)
	}

	// A legacy direct Redis record without a credential rebinds onto an SSH
	// local tunnel while keeping the blank username and credential-less shape.
	s.mu.Lock()
	legacy := Resource{
		ID: "legacy-redis", Name: "legacy-redis", Type: "redis", TargetMode: "direct",
		TargetHost: "db.example", TargetPort: 6379, JumperRefs: []string{"sync-1"},
		PolicyID: "sql-readonly", Database: "0", TimeoutSeconds: 120, MaxRows: 1000,
	}
	next := s.copyData()
	next.Resources = []Resource{legacy}
	cfg, err := s.storage.Load()
	if err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	target, chain, _, err := s.resolve(cfg, legacy)
	if err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	legacy.CredentialRoute = credentialRoute(target, chain)
	next.Resources = []Resource{legacy}
	if err := s.save(next); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	s.mu.Unlock()

	rebindInput := ResourceInput{
		Resource: Resource{
			ID: "legacy-redis", Name: "legacy-redis", Type: "redis", TunnelID: 1,
			PolicyID: "sql-readonly", Database: "0", TimeoutSeconds: 120, MaxRows: 1000,
		},
		Password: "",
	}
	proof, err = s.TestDraft(ctx, rebindInput)
	if err != nil {
		t.Fatalf("legacy redis draft: %v", err)
	}
	state, err = s.RebindResource(RebindInput{
		ID: "legacy-redis", TunnelID: 1, ExpectedTargetHost: "db.example", ExpectedTargetPort: 6379,
		Password: "", VerificationToken: proof.VerificationToken,
	})
	if err != nil {
		t.Fatalf("legacy redis rebind: %v", err)
	}
	row = state.Resources[0]
	if row.ID != "legacy-redis" || row.Username != "" || row.CredentialRef != "" || row.Enabled || !row.Verified || row.TunnelID != 1 {
		t.Fatalf("unexpected rebound redis state: %+v", row)
	}
}
