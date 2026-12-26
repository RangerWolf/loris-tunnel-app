package gateway

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/crypto/ssh"
	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/model"
	"loris-tunnel/internal/testssh"
)

func dynamicFixture(t *testing.T) (*Service, *testssh.ExecServer, *testssh.ExecServer, ResourceInput) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	pub, _, _ := writeKey(t, filepath.Join(home, ".ssh", "dev.pem"), "")
	target := testssh.StartServer(t, "server", "", []ssh.PublicKey{pub}, nil)
	jump := testssh.StartServer(t, "jump", "jump", nil, nil)
	jump.Jumper.ID = 1
	jump.Jumper.Name = "jump"
	s, _, _ := testService(t)
	_, err := s.storage.Update(func(c *conf.Config) error {
		c.Tunnels = nil
		c.Jumpers = []model.Jumper{jump.Jumper}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	in := ResourceInput{Resource: Resource{
		Name: "dynamic", Type: "ssh", TargetMode: "direct",
		SSHTargetMode: "dynamic", SSHTargetScope: "whitelist", SSHTargetCIDRs: []string{"127.0.0.0/8"},
		TargetPort: target.Jumper.Port, PolicyID: "ssh-readonly", Username: "server",
		AuthType: "ssh_key", KeyPath: "~/.ssh/dev.pem", KeySource: "local", TimeoutSeconds: 30,
	}, JumperIDs: []int{1}}
	return s, jump, target, in
}

func withTestTarget(in ResourceInput, host string) ResourceInput {
	in.TestTargetHost = host
	return in
}

func saveVerifiedDynamic(t *testing.T, s *Service, in ResourceInput, host string) ResourceView {
	t.Helper()
	ctx := context.Background()
	draft := withTestTarget(in, host)
	proof, err := s.TestDraft(ctx, draft)
	if err != nil {
		t.Fatal(err)
	}
	draft.VerificationToken = proof.VerificationToken
	state, err := s.SaveResource(draft)
	if err != nil {
		t.Fatal(err)
	}
	row := state.Resources[len(state.Resources)-1]
	if !row.Verified || row.Enabled {
		t.Fatalf("unexpected saved state: verified=%v enabled=%v problem=%q", row.Verified, row.Enabled, row.Problem)
	}
	if _, err := s.SetEnabled(row.ID, true); err != nil {
		t.Fatal(err)
	}
	state, err = s.State()
	if err != nil {
		t.Fatal(err)
	}
	return state.Resources[len(state.Resources)-1]
}

func TestDynamicTargetDraftAndRuntime(t *testing.T) {
	s, _, target, in := dynamicFixture(t)
	ctx := context.Background()
	before, _ := os.ReadFile(s.path)

	if _, err := s.TestDraft(ctx, in); err == nil || err.Error() != "TARGET_HOST_REQUIRED" {
		t.Fatalf("missing test target: %v", err)
	}
	if _, err := s.TestDraft(ctx, withTestTarget(in, "10.0.0.1")); err == nil || err.Error() != "TARGET_NOT_ALLOWED" {
		t.Fatalf("target outside whitelist: %v", err)
	}
	if _, err := s.TestDraft(ctx, withTestTarget(in, "example.com")); err == nil || err.Error() != "INVALID_TARGET_HOST" {
		t.Fatalf("hostname test target: %v", err)
	}

	proof, err := s.TestDraft(ctx, withTestTarget(in, "127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(s.path)
	cfg, _ := s.storage.Load()
	if cfg.Jumpers[0].SyncID != "" || string(before) != string(after) {
		t.Fatal("dynamic draft changed persistent data")
	}

	save := withTestTarget(in, "127.0.0.1")
	save.VerificationToken = proof.VerificationToken
	state, err := s.SaveResource(save)
	if err != nil {
		t.Fatal(err)
	}
	r := state.Resources[0]
	if !r.Verified || r.Enabled || r.SSHHostKey != "" || r.SSHTargetMode != "dynamic" || r.SSHTargetScope != "whitelist" || len(r.SSHTargetCIDRs) != 1 || r.SSHTargetCIDRs[0] != "127.0.0.0/8" || len(r.JumperRefs) != 1 || r.ResolvedHost != "" || r.ResolvedPort != target.Jumper.Port {
		t.Fatalf("unexpected saved resource: %+v", r.Resource)
	}
	if _, err := s.SetEnabled(r.ID, true); err != nil {
		t.Fatal(err)
	}

	rows, err := s.agentResources()
	if err != nil || len(rows) != 1 || rows[0].SSHTargetMode != "dynamic" || rows[0].SSHTargetScope != "whitelist" || len(rows[0].SSHTargetCIDRs) != 1 || rows[0].TargetPort != target.Jumper.Port {
		t.Fatalf("agent resource summary: %+v %v", rows, err)
	}

	result, err := s.runSSHTarget(ctx, r.ID, "127.0.0.1", "uptime", false)
	if err != nil || result.ExitCode != 0 {
		t.Fatalf("dynamic execution: %+v %v", result, err)
	}
	if target.Execs.Load() != 1 {
		t.Fatalf("target exec count = %d", target.Execs.Load())
	}
	state, err = s.State()
	if err != nil {
		t.Fatal(err)
	}
	hostFP := ssh.FingerprintSHA256(target.HostKey)
	if got := state.Resources[0].SSHTargetHostKeys["127.0.0.1"]; got != hostFP {
		t.Fatalf("recorded host key = %q, want %q", got, hostFP)
	}

	if _, err := s.runSSHTarget(ctx, r.ID, "", "uptime", false); err == nil || err.Error() != "TARGET_HOST_REQUIRED" {
		t.Fatalf("missing runtime target: %v", err)
	}
	if _, err := s.runSSHTarget(ctx, r.ID, "10.0.0.1", "uptime", false); err == nil || err.Error() != "TARGET_NOT_ALLOWED" {
		t.Fatalf("runtime target outside whitelist: %v", err)
	}
	if _, err := s.runSSHTarget(ctx, r.ID, "not-an-ip", "uptime", false); err == nil || err.Error() != "INVALID_TARGET_HOST" {
		t.Fatalf("invalid runtime target: %v", err)
	}
	if _, err := s.runSSHTarget(ctx, r.ID, "127.0.0.1", "rm -rf /", false); err == nil || err.Error() != "POLICY_DENIED" {
		t.Fatalf("policy not enforced: %v", err)
	}
	if _, err := s.TestResource(ctx, r.ID); err == nil || err.Error() != "TARGET_HOST_REQUIRED" {
		t.Fatalf("list test for dynamic resource: %v", err)
	}

	// Persisted target host keys survive reload.
	reloaded, err := New(s.storage, s.vault, s.path, "dev")
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	reloadedState, err := reloaded.State()
	if err != nil || !reloadedState.Resources[0].VerificationPending || !reloadedState.Resources[0].Enabled || reloadedState.Resources[0].SSHTargetHostKeys["127.0.0.1"] != hostFP {
		t.Fatalf("reloaded dynamic resource before unlock: %+v %v", reloadedState.Resources, err)
	}
	reloaded.verifyResourcesForMCP()
	reloadedState, err = reloaded.State()
	if err != nil || !reloadedState.Resources[0].Verified || reloadedState.Resources[0].VerificationPending || !reloadedState.Resources[0].Enabled || reloadedState.Resources[0].SSHTargetHostKeys["127.0.0.1"] != hostFP {
		t.Fatalf("reloaded dynamic resource after verification: %+v %v", reloadedState.Resources, err)
	}

	// A changed host key for a recorded target must block execution before the command runs.
	s.mu.Lock()
	next := s.copyData()
	next.Resources[0].SSHTargetHostKeys["127.0.0.1"] = "SHA256:changed"
	if err := s.save(next); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	s.mu.Unlock()
	execs := target.Execs.Load()
	if _, err := s.runSSHTarget(ctx, r.ID, "127.0.0.1", "uptime", false); err == nil || err.Error() != "HOST_KEY_CHANGED" {
		t.Fatalf("changed host key: %v", err)
	}
	if target.Execs.Load() != execs {
		t.Fatal("command ran despite target host key mismatch")
	}
}

func TestDynamicTargetHostKeysHaveNoFixedLimit(t *testing.T) {
	s, _, target, in := dynamicFixture(t)
	ctx := context.Background()
	state, err := s.SaveResource(in)
	if err != nil {
		t.Fatal(err)
	}
	r := state.Resources[0]
	if _, err := s.SetEnabled(r.ID, true); err != nil {
		t.Fatal(err)
	}

	// Simulate a connection that already recorded far more targets than the
	// legacy 512-entry cache allowed, including an IPv6 target.
	const recorded = 10000
	s.mu.Lock()
	next := s.copyData()
	keys := make(map[string]string, recorded+1)
	for i := 0; i < recorded; i++ {
		host := "10.1." + strconv.Itoa(i>>8) + "." + strconv.Itoa(i&0xff)
		keys[host] = "SHA256:recorded-" + strconv.Itoa(i)
	}
	keys["2001:db8::1"] = "SHA256:ipv6"
	next.Resources[0].SSHTargetHostKeys = keys
	if err := s.save(next); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	s.mu.Unlock()

	// First contact with a new target is still recorded instead of being
	// rejected by a fixed entry limit.
	if _, err := s.runSSHTarget(ctx, r.ID, "127.0.0.1", "uptime", false); err != nil {
		t.Fatalf("execute with many recorded host keys: %v", err)
	}
	hostFP := ssh.FingerprintSHA256(target.HostKey)

	reloaded, err := New(s.storage, s.vault, s.path, "dev")
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Close()
	reloadedState, err := reloaded.State()
	if err != nil {
		t.Fatal(err)
	}
	got := reloadedState.Resources[0].SSHTargetHostKeys
	if len(got) != recorded+2 || got["127.0.0.1"] != hostFP || got["2001:db8::1"] != "SHA256:ipv6" {
		t.Fatalf("recorded host keys after reload: len=%d new=%q ipv6=%q", len(got), got["127.0.0.1"], got["2001:db8::1"])
	}
}

func TestDynamicDraftSaveWithoutTemporaryTarget(t *testing.T) {
	s, _, _, in := dynamicFixture(t)
	ctx := context.Background()
	proof, err := s.TestDraft(ctx, withTestTarget(in, "127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}

	// The temporary test target is not part of the access-config digest, so
	// saving does not need it again.
	save := in
	save.VerificationToken = proof.VerificationToken
	state, err := s.SaveResource(save)
	if err != nil {
		t.Fatalf("save without temporary target: %v", err)
	}
	if !state.Resources[0].Verified || state.Resources[0].SSHTargetMode != "dynamic" {
		t.Fatalf("saved resource: %+v", state.Resources[0].Resource)
	}

	// Changing the access scope after testing still invalidates the proof.
	second := in
	second.Name = "dynamic-second"
	proof, err = s.TestDraft(ctx, withTestTarget(second, "127.0.0.1"))
	if err != nil {
		t.Fatal(err)
	}
	changed := second
	changed.SSHTargetCIDRs = []string{"127.0.0.0/8", "192.0.2.0/24"}
	changed.VerificationToken = proof.VerificationToken
	if _, err := s.SaveResource(changed); err == nil || err.Error() != "RESOURCE_CHANGED" {
		t.Fatalf("changed scope after test: %v", err)
	}
}

func TestDynamicConnectionCanBeEnabledWithoutTest(t *testing.T) {
	s, _, target, in := dynamicFixture(t)
	ctx := context.Background()

	state, err := s.SaveResource(in)
	if err != nil {
		t.Fatalf("save without test: %v", err)
	}
	r := state.Resources[0]
	if !r.Verified || r.Enabled || r.Problem != "" || r.Fingerprint == "" {
		t.Fatalf("saved dynamic connection should be ready to allow: %+v", r.Resource)
	}
	state, err = s.SetEnabled(r.ID, true)
	if err != nil {
		t.Fatalf("enable without test: %v", err)
	}
	if !state.Resources[0].Enabled || !state.Resources[0].Verified {
		t.Fatalf("enabled state: %+v", state.Resources[0])
	}
	rows, err := s.agentResources()
	if err != nil || len(rows) != 1 || rows[0].ID != r.ID {
		t.Fatalf("agent resources: %+v %v", rows, err)
	}
	if _, err := s.runSSHTarget(ctx, r.ID, "127.0.0.1", "uptime", false); err != nil {
		t.Fatalf("execute without test: %v", err)
	}
	if target.Execs.Load() != 1 {
		t.Fatalf("target exec count = %d", target.Execs.Load())
	}
}

func TestLegacyUnverifiedDynamicConnectionCanBeEnabled(t *testing.T) {
	s, _, _, in := dynamicFixture(t)
	state, err := s.SaveResource(in)
	if err != nil {
		t.Fatal(err)
	}
	id := state.Resources[0].ID

	// Simulate a dynamic connection saved before testing became optional.
	s.mu.Lock()
	next := s.copyData()
	next.Resources[0].Fingerprint = ""
	next.Resources[0].Enabled = false
	if err := s.save(next); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	s.mu.Unlock()

	// Credential-free State() must not synthesize a new fingerprint in the vault.
	state, err = s.State()
	if err != nil || state.Resources[0].Verified || state.Resources[0].Fingerprint != "" {
		t.Fatalf("legacy dynamic connection after credential-free state refresh: %+v %v", state.Resources, err)
	}
	state, err = s.SetEnabled(id, true)
	if err != nil || !state.Resources[0].Enabled || !state.Resources[0].Verified || state.Resources[0].Fingerprint == "" {
		t.Fatalf("enable legacy dynamic connection: %+v %v", state.Resources, err)
	}

	// Even if the stored fingerprint is missing again, SetEnabled repairs it.
	s.mu.Lock()
	next = s.copyData()
	next.Resources[0].Fingerprint = ""
	next.Resources[0].Enabled = false
	if err := s.save(next); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	s.mu.Unlock()
	state, err = s.SetEnabled(id, true)
	if err != nil || !state.Resources[0].Enabled || !state.Resources[0].Verified {
		t.Fatalf("enable dynamic connection without stored fingerprint: %+v %v", state.Resources, err)
	}
}

func TestDynamicAnyTargetRequiresExplicitConfirmation(t *testing.T) {
	s, _, target, in := dynamicFixture(t)
	ctx := context.Background()
	anyIn := in
	anyIn.SSHTargetScope = "any"
	anyIn.SSHTargetCIDRs = nil

	unconfirmed := withTestTarget(anyIn, "127.0.0.1")
	if _, err := s.SaveResource(unconfirmed); err == nil || err.Error() != "ANY_TARGET_CONFIRMATION_REQUIRED" {
		t.Fatalf("save any target without confirmation: %v", err)
	}
	if _, err := s.TestDraft(ctx, unconfirmed); err == nil || err.Error() != "ANY_TARGET_CONFIRMATION_REQUIRED" {
		t.Fatalf("test any target without confirmation: %v", err)
	}

	confirmed := unconfirmed
	confirmed.AnyTargetConfirmed = true
	proof, err := s.TestDraft(ctx, confirmed)
	if err != nil {
		t.Fatal(err)
	}
	confirmed.VerificationToken = proof.VerificationToken
	state, err := s.SaveResource(confirmed)
	if err != nil {
		t.Fatal(err)
	}
	r := state.Resources[0]
	if !r.Verified || r.SSHTargetScope != "any" || len(r.SSHTargetCIDRs) != 0 {
		t.Fatalf("any target saved state: %+v", r.Resource)
	}
	if _, err := s.SetEnabled(r.ID, true); err != nil {
		t.Fatal(err)
	}
	rows, err := s.agentResources()
	if err != nil || len(rows) != 1 || rows[0].SSHTargetScope != "any" || len(rows[0].SSHTargetCIDRs) != 0 {
		t.Fatalf("agent any-target summary: %+v %v", rows, err)
	}
	if _, err := s.runSSHTarget(ctx, r.ID, "127.0.0.1", "uptime", false); err != nil {
		t.Fatalf("any-target execution: %v", err)
	}
	if target.Execs.Load() != 1 {
		t.Fatalf("target exec count = %d", target.Execs.Load())
	}

	// Non-login edits of an already authorized any-target connection keep verification.
	edit := confirmed
	edit.ID = r.ID
	edit.VerificationToken = ""
	edit.AnyTargetConfirmed = false
	edit.TestTargetHost = ""
	edit.TimeoutSeconds = 31
	state, err = s.SaveResource(edit)
	if err != nil || !state.Resources[0].Verified || state.Resources[0].TimeoutSeconds != 31 {
		t.Fatalf("edit existing any-target connection: %+v %v", state.Resources, err)
	}

	// Escalating an existing whitelist connection to any target requires confirmation.
	whitelist := in
	whitelist.Name = "dynamic-whitelist"
	saved := saveVerifiedDynamic(t, s, whitelist, "127.0.0.1")
	escalate := whitelist
	escalate.ID = saved.ID
	escalate.Name = saved.Name
	escalate.SSHTargetScope = "any"
	escalate.SSHTargetCIDRs = nil
	if _, err := s.SaveResource(escalate); err == nil || err.Error() != "ANY_TARGET_CONFIRMATION_REQUIRED" {
		t.Fatalf("whitelist to any without confirmation: %v", err)
	}
}

func TestDynamicTargetValidationAndCIDRNormalization(t *testing.T) {
	s, _, _, in := dynamicFixture(t)
	password := in
	password.AuthType = "password"
	password.Password = "secret"
	if _, err := s.SaveResource(password); err == nil || err.Error() != "DYNAMIC_PASSWORD_UNSUPPORTED" {
		t.Fatalf("password auth: %v", err)
	}
	empty := in
	empty.SSHTargetCIDRs = nil
	if _, err := s.SaveResource(empty); err == nil || err.Error() != "INVALID_TARGET_SCOPE" {
		t.Fatalf("empty whitelist: %v", err)
	}
	badCIDR := in
	badCIDR.SSHTargetCIDRs = []string{"10.0.0.0/33"}
	if _, err := s.SaveResource(badCIDR); err == nil || err.Error() != "INVALID_TARGET_SCOPE" {
		t.Fatalf("invalid cidr: %v", err)
	}
	hostname := in
	hostname.SSHTargetCIDRs = []string{"example.com"}
	if _, err := s.SaveResource(hostname); err == nil || err.Error() != "INVALID_TARGET_SCOPE" {
		t.Fatalf("hostname whitelist: %v", err)
	}
	withHost := in
	withHost.TargetHost = "127.0.0.1"
	if _, err := s.SaveResource(withHost); err == nil || err.Error() != "INVALID_TARGET" {
		t.Fatalf("dynamic with fixed host: %v", err)
	}
	badMode := in
	badMode.SSHTargetMode = "roaming"
	if _, err := s.SaveResource(badMode); err == nil || err.Error() != "INVALID_TARGET_MODE" {
		t.Fatalf("invalid target mode: %v", err)
	}

	cidrs, err := normalizeTargetCIDRs([]string{"192.0.2.10", "192.0.2.10/24", " 2001:db8::1 ", "2001:db8::/32", "192.0.2.10/24", ""})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"192.0.2.10/32", "192.0.2.0/24", "2001:db8::1/128", "2001:db8::/32"}
	if strings.Join(cidrs, ",") != strings.Join(want, ",") {
		t.Fatalf("normalized cidrs = %v, want %v", cidrs, want)
	}
	whitelist := Resource{Type: "ssh", SSHTargetMode: "dynamic", SSHTargetScope: "whitelist", SSHTargetCIDRs: cidrs}
	for host, allowed := range map[string]bool{
		"192.0.2.10": true, "192.0.2.200": true, "::ffff:192.0.2.5": true, "2001:db8::99": true,
		"192.0.3.1": false, "example.com": false, "10.0.0.1": false,
	} {
		if got := targetAllowed(whitelist, host); got != allowed {
			t.Errorf("targetAllowed(%q) = %v, want %v", host, got, allowed)
		}
	}
	anyTarget := Resource{Type: "ssh", SSHTargetMode: "dynamic", SSHTargetScope: "any"}
	if !targetAllowed(anyTarget, "203.0.113.9") || targetAllowed(anyTarget, "example.com") {
		t.Fatal("any-target scope must still require an IP address")
	}
}

func TestFixedTargetRejectsTargetHostAndDynamicSourceCannotBeCopied(t *testing.T) {
	ctx := context.Background()
	s, _, _, in := dynamicFixture(t)
	saved := saveVerifiedDynamic(t, s, in, "127.0.0.1")

	if _, err := s.createSSHConnection(ctx, createSSHInput{Name: "copy", Confirmed: true, SourceResourceID: saved.ID}); err == nil || err.Error() != "SOURCE_NOT_ELIGIBLE" {
		t.Fatalf("dynamic source copy: %v", err)
	}

	preflight, err := s.PreflightSSH(PreflightInput{ResourceID: saved.ID, Command: "uptime"})
	if err != nil || !preflight.Decision.Allowed || preflight.Target != nil || preflight.Resource == nil || preflight.Resource.SSHTargetMode != "dynamic" || preflight.Resource.SSHTargetScope != "whitelist" || preflight.Resource.TargetPort != in.TargetPort {
		t.Fatalf("dynamic preflight without target: %+v %v", preflight, err)
	}
	preflight, err = s.PreflightSSH(PreflightInput{ResourceID: saved.ID, TargetHost: "127.0.0.1", Command: "uptime"})
	if err != nil || preflight.Target == nil || !preflight.Target.Allowed {
		t.Fatalf("dynamic preflight allowed target: %+v %v", preflight, err)
	}
	preflight, err = s.PreflightSSH(PreflightInput{ResourceID: saved.ID, TargetHost: "10.0.0.1", Command: "uptime"})
	if err != nil || preflight.Target == nil || preflight.Target.Allowed || preflight.Target.Reason == "" {
		t.Fatalf("dynamic preflight denied target: %+v %v", preflight, err)
	}
	if _, err := s.PreflightSSH(PreflightInput{ResourceID: saved.ID, TargetHost: "not-an-ip", Command: "uptime"}); err == nil || err.Error() != "INVALID_TARGET_HOST" {
		t.Fatalf("dynamic preflight invalid target: %v", err)
	}
	if _, err := s.PreflightSSH(PreflightInput{PolicyID: "ssh-readonly", TargetHost: "127.0.0.1", Command: "uptime"}); err == nil || err.Error() != "INVALID_PREFLIGHT_REQUEST" {
		t.Fatalf("policy-only preflight with target: %v", err)
	}

	fixedSvc, _, fixedIn := independentFixture(t)
	if _, err := fixedSvc.SaveResource(fixedIn); err != nil {
		t.Fatal(err)
	}
	fixed := markVerified(t, fixedSvc)
	if _, err := fixedSvc.SetEnabled(fixed.ID, true); err != nil {
		t.Fatal(err)
	}
	if _, err := fixedSvc.runSSHTarget(ctx, fixed.ID, "127.0.0.1", "uptime", false); err == nil || err.Error() != "TARGET_HOST_NOT_ALLOWED" {
		t.Fatalf("fixed target override: %v", err)
	}
	if _, err := fixedSvc.PreflightSSH(PreflightInput{ResourceID: fixed.ID, TargetHost: "127.0.0.1", Command: "uptime"}); err == nil || err.Error() != "TARGET_HOST_NOT_ALLOWED" {
		t.Fatalf("fixed preflight target: %v", err)
	}
	preflight, err = fixedSvc.PreflightSSH(PreflightInput{ResourceID: fixed.ID, Command: "uptime"})
	if err != nil || preflight.Target != nil || preflight.Resource == nil || preflight.Resource.SSHTargetMode != "fixed" {
		t.Fatalf("fixed preflight: %+v %v", preflight, err)
	}
}

func TestMCPExecuteSSHTargetHost(t *testing.T) {
	s, _, _, in := dynamicFixture(t)
	saved := saveVerifiedDynamic(t, s, in, "127.0.0.1")
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	if _, err := s.ConfigureMCP(MCPSettings{Enabled: true, Port: port}); err != nil {
		t.Fatal(err)
	}
	token := s.vault.(memoryVault)[mcpTokenKey]
	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   "http://127.0.0.1:" + strconv.Itoa(port) + "/mcp",
		HTTPClient: &http.Client{Transport: tokenTransport{token}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()

	call := func(args map[string]any) (bool, map[string]any) {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "execute_ssh", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		payload := map[string]any{}
		if result.StructuredContent != nil {
			raw, _ := json.Marshal(result.StructuredContent)
			_ = json.Unmarshal(raw, &payload)
		} else if len(result.Content) > 0 {
			if text, ok := result.Content[0].(*mcp.TextContent); ok {
				_ = json.Unmarshal([]byte(text.Text), &payload)
			}
		}
		return result.IsError, payload
	}

	isError, payload := call(map[string]any{"resource_id": saved.ID, "command": "uptime"})
	if !isError || payload["code"] != "TARGET_HOST_REQUIRED" {
		t.Fatalf("missing target_host: %v %v", isError, payload)
	}
	isError, payload = call(map[string]any{"resource_id": saved.ID, "target_host": "10.0.0.1", "command": "uptime"})
	if !isError || payload["code"] != "TARGET_NOT_ALLOWED" {
		t.Fatalf("target_host outside whitelist: %v %v", isError, payload)
	}
	isError, payload = call(map[string]any{"resource_id": saved.ID, "target_host": "127.0.0.1", "command": "uptime"})
	if isError || payload["exitCode"] != float64(0) {
		t.Fatalf("execute_ssh with target_host: %v %v", isError, payload)
	}
	list, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_resources"})
	if err != nil || list.IsError {
		t.Fatalf("list_resources: %v %v", list, err)
	}
	raw, _ := json.Marshal(list.StructuredContent)
	if !strings.Contains(string(raw), `"sshTargetMode":"dynamic"`) || !strings.Contains(string(raw), `"sshTargetScope":"whitelist"`) || !strings.Contains(string(raw), `"127.0.0.0/8"`) {
		t.Fatalf("list_resources summary missing dynamic fields: %s", raw)
	}
	preflight, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "preflight_ssh", Arguments: map[string]any{"resource_id": saved.ID, "target_host": "10.0.0.1", "command": "uptime"}})
	if err != nil || preflight.IsError {
		t.Fatalf("preflight_ssh: %v %v", preflight, err)
	}
	raw, _ = json.Marshal(preflight.StructuredContent)
	if !strings.Contains(string(raw), `"allowed":false`) || !strings.Contains(string(raw), `"host":"10.0.0.1"`) {
		t.Fatalf("preflight target check missing: %s", raw)
	}
}
