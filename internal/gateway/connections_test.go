package gateway

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/model"
	"loris-tunnel/internal/testssh"
)

func independentFixture(t *testing.T) (*Service, memoryVault, ResourceInput) {
	t.Helper()
	s, v, in := testService(t)
	jump := testssh.Start(t, "jump", func(command string) string {
		if strings.Contains(command, "--version") {
			return "mysql  Ver 8.0.39"
		}
		if strings.Contains(command, "--host=db.example") {
			return "one\n1\n"
		}
		return ""
	})
	jump.ID = 1
	jump.Name = "test jump"
	target := testssh.Start(t, "server", func(string) string { return "ok" })
	_, err := s.storage.Update(func(c *conf.Config) error {
		c.Tunnels = nil
		c.Jumpers = []model.Jumper{jump}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	in.TunnelID = 0
	in.JumperIDs = []int{1}
	in.TargetMode = "direct"
	in.TargetHost = target.Host
	in.TargetPort = target.Port
	in.Username = "server"
	in.Password = "server"
	return s, v, in
}

func TestIndependentDraftLifecycle(t *testing.T) {
	s, v, in := independentFixture(t)
	ctx := context.Background()
	before, _ := os.ReadFile(s.path)
	result, err := s.TestDraft(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(s.path)
	cfg, _ := s.storage.Load()
	if len(v) != 0 || cfg.Jumpers[0].SyncID != "" || string(before) != string(after) {
		t.Fatal("draft changed persistent data")
	}
	in.VerificationToken = result.VerificationToken
	state, err := s.SaveResource(in)
	if err != nil {
		t.Fatal(err)
	}
	r := state.Resources[0]
	if !r.Verified || r.Enabled || len(r.JumperRefs) != 1 || r.JumperRefs[0] == "" {
		t.Fatal("unexpected saved state")
	}
	if _, err = s.SaveResource(in); err == nil {
		t.Fatal("accepted duplicate")
	}
	if err = s.CheckJumperDeletion(1); err == nil {
		t.Fatal("jumper unprotected")
	}
	if _, err = s.SetEnabled(r.ID, true); err != nil {
		t.Fatal(err)
	}
	if rows, e := s.agentResources(); e != nil || len(rows) != 1 {
		t.Fatal("connection not exposed")
	}
	if _, err = s.runSSH(ctx, r.ID, "uptime", false); err != nil {
		t.Fatal(err)
	}
	if _, err = s.runSSH(ctx, r.ID, "not-approved", false); err == nil {
		t.Fatal("policy ignored")
	}
	_, err = s.storage.Update(func(c *conf.Config) error { c.Jumpers[0].SyncID = "replacement"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if rows, e := s.agentResources(); e != nil || len(rows) != 0 {
		t.Fatal("reused numeric ID retained access")
	}
}

func TestDatabaseDraftAndDetection(t *testing.T) {
	s, v, in := independentFixture(t)
	if _, err := s.storage.Update(func(c *conf.Config) error {
		c.Tunnels = []model.Tunnel{
			{ID: 1, Name: "db-tunnel", RemoteHost: "db.example", RemotePort: 3306, JumperIDs: []int{1}},
			{ID: 2, Name: "other-tunnel", RemoteHost: "other.example", RemotePort: 3306, JumperIDs: []int{1}},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	in.TunnelID = 1
	in.JumperIDs = nil
	in.TargetMode = ""
	in.TargetHost = ""
	in.TargetPort = 0
	in.Type = "mysql"
	in.PolicyID = "sql-readonly"
	in.Username = "default"
	in.AuthType = ""
	in.Password = "db-secret"
	ctx := context.Background()
	report, err := s.DetectCLI(ctx, CLISelection{Type: in.Type, TunnelID: 1})
	if err != nil || report.Status != "cliFound" || report.Version != "8.0.39" {
		t.Fatalf("detect: %+v %v", report, err)
	}
	for _, mode := range []string{"expired", "modified", "valid"} {
		result, err := s.TestDraft(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		draft := in
		draft.VerificationToken = result.VerificationToken
		if mode == "expired" {
			p := s.draftVerifications[draft.VerificationToken]
			p.expires = time.Now().Add(-time.Minute)
			s.draftVerifications[draft.VerificationToken] = p
		}
		if mode == "modified" {
			draft.Password = "changed"
		}
		state, e := s.SaveResource(draft)
		if mode != "valid" {
			if e == nil || len(v) != 0 {
				t.Fatal("invalid proof accepted")
			}
			if _, e = s.SaveResource(draft); e == nil {
				t.Fatal("proof replay")
			}
			continue
		}
		if e != nil || !state.Resources[0].Verified {
			t.Fatalf("database save: %v", e)
		}
		raw, _ := json.Marshal(state)
		if strings.Contains(string(raw), in.Password) {
			t.Fatal("secret in state")
		}
		in.ID = state.Resources[0].ID
		in.Password = ""
		in.Database = "otherdb"
		if _, err = s.TestDraft(ctx, in); err == nil || err.Error() != "PASSWORD_REQUIRED" {
			t.Fatal("reused password for changed target")
		}
	}
}

func TestLegacyConversion(t *testing.T) {
	s, _, in := testService(t)
	state, err := s.SaveResource(in)
	if err != nil {
		t.Fatal(err)
	}
	row := state.Resources[0]
	in.ID = row.ID
	in.TunnelID = 0
	in.TargetMode = "direct"
	in.TargetHost = row.ResolvedHost
	in.TargetPort = row.ResolvedPort
	in.JumperIDs = row.JumperIDs
	state, err = s.SaveResource(in)
	if err != nil || state.Resources[0].ID != row.ID || state.Resources[0].Verified || s.CheckTunnelDeletion(1) != nil {
		t.Fatalf("conversion failed: %v", err)
	}
}

func TestDirectRouteGuards(t *testing.T) {
	s, _, in := independentFixture(t)
	for _, host := range []string{"127.0.0.256", "10.0.0.0/24", "-option", "a..b", "host:22"} {
		if validTarget(host, 22) {
			t.Errorf("accepted %q", host)
		}
	}
	for _, ids := range [][]int{nil, {1, 1}, {9}} {
		bad := in
		bad.JumperIDs = ids
		if _, err := s.SaveResource(bad); err == nil {
			t.Fatal("invalid jump chain accepted")
		}
	}
	in.Enabled = true
	in.Fingerprint = "injected"
	state, err := s.SaveResource(in)
	if err != nil {
		t.Fatal(err)
	}
	row := state.Resources[0]
	if row.Enabled || row.Verified {
		t.Fatal("trusted input authorization")
	}
	in.ID = row.ID
	in.Password = ""
	in.JumperRefs = row.JumperRefs
	if _, err = s.TestDraft(context.Background(), in); err != nil {
		t.Fatal("unchanged credentials", err)
	}
	_, err = s.storage.Update(func(c *conf.Config) error { c.Jumpers[0].Host = "changed.invalid"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.TestDraft(context.Background(), in); err == nil || err.Error() != "PASSWORD_REQUIRED" {
		t.Fatal("reused credentials for repointed jumper", err)
	}
	if _, err = s.SaveResource(in); err == nil {
		t.Fatal("saved stale password after route change")
	}
}

func TestIndependentMultiHop(t *testing.T) {
	s, _, in := independentFixture(t)
	_, err := s.storage.Update(func(c *conf.Config) error {
		second := c.Jumpers[0]
		second.ID = 2
		second.Name = "another jump"
		c.Jumpers = append(c.Jumpers, second)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	in.JumperIDs = []int{2, 1}
	proof, err := s.TestDraft(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	in.VerificationToken = proof.VerificationToken
	state, err := s.SaveResource(in)
	if err != nil {
		t.Fatal(err)
	}
	row := state.Resources[0]
	if !row.Verified || len(row.JumperIDs) != 2 || row.JumperIDs[0] != 2 || row.JumperIDs[1] != 1 {
		t.Fatal("jump order lost")
	}
}

func TestSaveResourcePreservesVerificationOnNonLoginEdits(t *testing.T) {
	s, _, in := independentFixture(t)
	ctx := context.Background()
	proof, err := s.TestDraft(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	in.VerificationToken = proof.VerificationToken
	state, err := s.SaveResource(in)
	if err != nil || !state.Resources[0].Verified {
		t.Fatalf("initial save: %+v %v", state.Resources, err)
	}
	state, err = s.SetEnabled(state.Resources[0].ID, true)
	if err != nil || !state.Resources[0].Enabled {
		t.Fatalf("enable: %v", err)
	}
	customState, err := s.SavePolicy(Policy{Name: "Ops Policy", Type: "ssh", Mode: "readonly", EnabledGroups: []string{"system"}})
	if err != nil {
		t.Fatal(err)
	}
	var customPolicyID string
	for _, p := range customState.Policies {
		if p.Name == "Ops Policy" {
			customPolicyID = p.ID
		}
	}
	row := state.Resources[0]

	// Editing name, policy, and timeout without changing login/PEM/route must keep verified & enabled.
	edit := in
	edit.ID = row.ID
	edit.JumperRefs = row.JumperRefs
	edit.Password = ""
	edit.VerificationToken = ""
	edit.Name = "Renamed Server"
	edit.PolicyID = customPolicyID
	edit.TimeoutSeconds = 90
	state, err = s.SaveResource(edit)
	if err != nil {
		t.Fatalf("non-login edit failed: %v", err)
	}
	updated := state.Resources[0]
	if updated.Name != "Renamed Server" || updated.PolicyID != customPolicyID || updated.TimeoutSeconds != 90 {
		t.Fatalf("non-login fields not saved: %+v", updated)
	}
	if !updated.Verified || !updated.Enabled {
		t.Fatalf("non-login edit lost verification or access: %+v", updated)
	}

	// Changing a login-related field (username) without re-testing must clear verification and disable access.
	loginEdit := edit
	loginEdit.Username = "other-user"
	loginEdit.Password = "secret"
	state, err = s.SaveResource(loginEdit)
	if err != nil {
		t.Fatalf("login edit failed: %v", err)
	}
	if state.Resources[0].Verified || state.Resources[0].Enabled {
		t.Fatalf("login edit kept verification or access: %+v", state.Resources[0])
	}
}

func TestTunnelBoundDatabaseLifecycle(t *testing.T) {
	s, v, _ := testService(t)
	jump := testssh.Start(t, "jump", func(command string) string {
		if strings.Contains(command, "--version") {
			return "mysql  Ver 8.0.39"
		}
		if strings.Contains(command, "--host=db.internal") {
			return "one\n1\n"
		}
		return ""
	})
	jump.ID = 1
	jump.Name = "prod-jump"
	needsCreds := model.Jumper{ID: 2, Name: "missing-cred-jump", Host: "missing.example", Port: 22, User: "ops", NeedsCredentials: true}
	_, err := s.storage.Update(func(c *conf.Config) error {
		c.Jumpers = []model.Jumper{jump, needsCreds}
		c.Tunnels = []model.Tunnel{
			{ID: 1, Name: "prod-mysql", Provider: model.ProviderSSH, Mode: "local", RemoteHost: "db.internal", RemotePort: 3306, JumperIDs: []int{1}},
			{ID: 2, Name: "broken-db", Provider: model.ProviderSSH, Mode: "local", RemoteHost: "db2.internal", RemotePort: 3306, JumperIDs: []int{2}},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	st, err := s.State()
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Tunnels) != 1 {
		t.Fatalf("expected only valid tunnel option, got %+v", st.Tunnels)
	}
	opt := st.Tunnels[0]
	if opt.ID != 1 || opt.RemoteHost != "db.internal" || opt.RemotePort != 3306 || len(opt.JumperIDs) != 1 || opt.JumperIDs[0] != 1 || len(opt.JumperNames) != 1 || opt.JumperNames[0] != "prod-jump" {
		t.Fatalf("unexpected tunnel option metadata: %+v", opt)
	}

	ctx := context.Background()
	report, err := s.DetectCLI(ctx, CLISelection{Type: "mysql", TunnelID: 1})
	if err != nil || report.Status != "cliFound" || report.Version != "8.0.39" {
		t.Fatalf("detect via tunnel failed: %+v %v", report, err)
	}

	cfgBefore, _ := s.storage.Load()
	in := ResourceInput{
		Resource: Resource{
			Name:     "prod-mysql",
			Type:     "mysql",
			TunnelID: 1,
			PolicyID: "sql-readonly",
			Username: "reader",
		},
		Password: "db-password",
	}
	proof, err := s.TestDraft(ctx, in)
	if err != nil || proof.VerificationToken == "" {
		t.Fatalf("draft test failed: %+v %v", proof, err)
	}
	cfgAfterDraft, _ := s.storage.Load()
	if len(v) != 0 || cfgBefore.Tunnels[0].SyncID != "" || cfgAfterDraft.Tunnels[0].SyncID != "" {
		t.Fatal("draft test mutated config or vault")
	}

	// Tunnel-bound database connections must enforce CLIPath filename matching too.
	badCLI := in
	badCLI.CLIPath = "/bin/sh"
	if _, err = s.SaveResource(badCLI); err == nil {
		t.Fatal("accepted invalid CLIPath on tunnel-bound database")
	}

	// Tunnel referencing a jumper with NeedsCredentials must be rejected.
	badTunnel := in
	badTunnel.TunnelID = 2
	if _, err = s.SaveResource(badTunnel); err == nil {
		t.Fatal("accepted tunnel with NeedsCredentials jumper")
	}

	in.VerificationToken = proof.VerificationToken
	st, err = s.SaveResource(in)
	if err != nil {
		t.Fatalf("save tunnel-bound database failed: %v", err)
	}
	r := st.Resources[0]
	if !r.Verified || r.Enabled || r.TunnelID != 1 {
		t.Fatalf("unexpected saved resource: %+v", r)
	}
	cfgAfterSave, _ := s.storage.Load()
	if cfgAfterSave.Tunnels[0].SyncID == "" {
		t.Fatal("expected tunnel SyncID to be populated on save")
	}
	st, err = s.SetEnabled(r.ID, true)
	if err != nil || !st.Resources[0].Enabled {
		t.Fatalf("enable failed: %v", err)
	}
}

func TestDetectCLICacheReuseForceAndEviction(t *testing.T) {
	s, _, _ := testService(t)
	execs := 0
	dbShouldFail := false
	jump := testssh.Start(t, "jump", func(command string) string {
		if strings.Contains(command, "--version") {
			execs++
			return "mysql  Ver 8.0.39"
		}
		if strings.Contains(command, "--host=db.internal") {
			if dbShouldFail {
				return ""
			}
			return "one\n1\n"
		}
		return ""
	})
	jump.ID = 1
	jump.Name = "cache-jump"
	_, err := s.storage.Update(func(c *conf.Config) error {
		c.Jumpers = []model.Jumper{jump}
		c.Tunnels = []model.Tunnel{
			{ID: 1, Name: "db-1", Provider: model.ProviderSSH, Mode: "local", RemoteHost: "db.internal", RemotePort: 3306, JumperIDs: []int{1}},
			{ID: 2, Name: "db-2", Provider: model.ProviderSSH, Mode: "local", RemoteHost: "db2.internal", RemotePort: 3306, JumperIDs: []int{1}},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// First detect hits SSH and caches cliFound.
	report, err := s.DetectCLI(ctx, CLISelection{Type: "mysql", TunnelID: 1})
	if err != nil || report.Status != "cliFound" || report.Version != "8.0.39" {
		t.Fatalf("first detect: %+v %v", report, err)
	}
	firstExecs := execs
	if firstExecs == 0 {
		t.Fatal("expected SSH execs on first detect")
	}

	// Second detect on another tunnel sharing the same jumper reuses the cache with zero SSH execs.
	report, err = s.DetectCLI(ctx, CLISelection{Type: "mysql", TunnelID: 2})
	if err != nil || report.Status != "cliFound" || report.Version != "8.0.39" {
		t.Fatalf("cached detect: %+v %v", report, err)
	}
	if execs != firstExecs {
		t.Fatalf("expected cache hit without SSH execs, got %d vs %d", execs, firstExecs)
	}

	// Force refresh bypasses cache and re-runs SSH detection.
	report, err = s.DetectCLI(ctx, CLISelection{Type: "mysql", TunnelID: 1, Force: true})
	if err != nil || report.Status != "cliFound" {
		t.Fatalf("forced detect: %+v %v", report, err)
	}
	afterForceExecs := execs
	if afterForceExecs <= firstExecs {
		t.Fatalf("expected forced detect to bypass cache, execs stayed %d", execs)
	}

	// A failed database connection test invalidates the cache so the next detect re-probes.
	dbShouldFail = true
	_, err = s.TestDraft(ctx, ResourceInput{
		Resource: Resource{Name: "db-1", Type: "mysql", TunnelID: 1, PolicyID: "sql-readonly", Username: "reader"},
		Password: "secret",
	})
	if err == nil {
		t.Fatal("expected TestDraft to fail")
	}
	report, err = s.DetectCLI(ctx, CLISelection{Type: "mysql", TunnelID: 1})
	if err != nil || report.Status != "cliFound" {
		t.Fatalf("detect after eviction: %+v %v", report, err)
	}
	if execs <= afterForceExecs {
		t.Fatalf("expected cache eviction after connection failure, execs stayed %d", execs)
	}
}

func TestDatabaseEmptyPasswordLifecycle(t *testing.T) {
	s, v, in := independentFixture(t)
	if _, err := s.storage.Update(func(c *conf.Config) error {
		c.Tunnels = []model.Tunnel{
			{ID: 1, Name: "db-tunnel", RemoteHost: "db.example", RemotePort: 3306, JumperIDs: []int{1}},
			{ID: 2, Name: "db-tunnel-2", RemoteHost: "db.example", RemotePort: 3307, JumperIDs: []int{1}},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	in.TunnelID = 1
	in.JumperIDs = nil
	in.TargetMode = ""
	in.TargetHost = ""
	in.TargetPort = 0
	in.Type = "mysql"
	in.PolicyID = "sql-readonly"
	in.Username = "default"
	in.AuthType = ""
	in.Password = ""
	ctx := context.Background()

	proof, err := s.TestDraft(ctx, in)
	if err != nil || proof.VerificationToken == "" {
		t.Fatalf("empty password draft test failed: %+v %v", proof, err)
	}
	in.VerificationToken = proof.VerificationToken
	state, err := s.SaveResource(in)
	if err != nil || !state.Resources[0].Verified {
		t.Fatalf("save empty password database failed: %v", err)
	}
	r := state.Resources[0]
	if r.CredentialRef != "" {
		t.Fatalf("expected empty CredentialRef, got %q", r.CredentialRef)
	}
	// Vault should only contain the fingerprint key, not a database password.
	if len(v) != 1 {
		t.Fatalf("unexpected vault entries: %d", len(v))
	}
	if _, err = s.SetEnabled(r.ID, true); err != nil {
		t.Fatalf("enable failed: %v", err)
	}
	if _, err = s.databaseRequest(ctx, r.ID, "execute", "SELECT 1", ""); err != nil {
		t.Fatalf("execute with empty password failed: %v", err)
	}
	// Editing a passwordless database connection without entering a password must still work.
	in.ID = r.ID
	in.VerificationToken = ""
	in.Database = "otherdb"
	in.Password = ""
	if _, err = s.TestDraft(ctx, in); err != nil {
		t.Fatalf("draft test after target change on passwordless db failed: %v", err)
	}
}

func TestDetectCLIOnlyChecksExistence(t *testing.T) {
	s, _, _ := testService(t)
	execs := 0
	jump := testssh.Start(t, "jump", func(command string) string {
		execs++
		if strings.Contains(command, "curl") && strings.Contains(command, "--version") {
			return "curl 8.5.0 (x86_64-pc-linux-gnu)"
		}
		if strings.Contains(command, "clickhouse-client") && strings.Contains(command, "--version") {
			return "ClickHouse client version 27.1.1.407 (official build)."
		}
		return ""
	})
	jump.ID = 1
	jump.Name = "ck-jump"
	_, err := s.storage.Update(func(c *conf.Config) error {
		c.Jumpers = []model.Jumper{jump}
		c.Tunnels = []model.Tunnel{
			{ID: 1, Name: "adx-gcp-ck03-http", Provider: model.ProviderSSH, Mode: "local", RemoteHost: "10.0.0.1", RemotePort: 8123, JumperIDs: []int{1}},
			{ID: 2, Name: "adx-gcp-ck03-tcp", Provider: model.ProviderSSH, Mode: "local", RemoteHost: "10.0.0.1", RemotePort: 9000, JumperIDs: []int{1}},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// Port 8123 uses curl.
	report, err := s.DetectCLI(ctx, CLISelection{Type: "clickhouse", TunnelID: 1})
	if err != nil || report.Status != "cliFound" || report.Version != "8.5.0" {
		t.Fatalf("unexpected clickhouse http detect: %+v %v", report, err)
	}
	if execs != 1 {
		t.Fatalf("expected single version probe for curl, got %d execs", execs)
	}
	// Cached on second detect.
	report, err = s.DetectCLI(ctx, CLISelection{Type: "clickhouse", TunnelID: 1})
	if err != nil || report.Status != "cliFound" || execs != 1 {
		t.Fatalf("expected cached clickhouse http detect: %+v %v execs=%d", report, err, execs)
	}
	// Port 9000 uses clickhouse-client.
	report, err = s.DetectCLI(ctx, CLISelection{Type: "clickhouse", TunnelID: 2})
	if err != nil || report.Status != "cliFound" || report.Version != "27.1.1.407" {
		t.Fatalf("unexpected clickhouse native detect: %+v %v", report, err)
	}
	if execs != 2 {
		t.Fatalf("expected separate probe for clickhouse-client, got %d execs", execs)
	}
}

func TestDatabaseCLITimeoutCancelsHungSession(t *testing.T) {
	s, _, _ := testService(t)
	unblock := make(chan struct{})
	t.Cleanup(func() { close(unblock) })
	jump := testssh.Start(t, "jump", func(command string) string {
		<-unblock
		return ""
	})
	jump.ID = 1
	jump.Name = "hung-jump"
	_, err := s.storage.Update(func(c *conf.Config) error {
		c.Jumpers = []model.Jumper{jump}
		c.Tunnels = []model.Tunnel{
			{ID: 1, Name: "hung-ck", Provider: model.ProviderSSH, Mode: "local", RemoteHost: "10.0.0.1", RemotePort: 8123, JumperIDs: []int{1}},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = s.TestDraft(ctx, ResourceInput{
		Resource: Resource{Name: "hung-ck", Type: "clickhouse", TunnelID: 1, PolicyID: "sql-readonly", Username: "default"},
	})
	if err == nil || err.Error() != "EXECUTION_TIMEOUT" {
		t.Fatalf("expected EXECUTION_TIMEOUT, got %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("hung session did not cancel promptly: %v", elapsed)
	}
}
