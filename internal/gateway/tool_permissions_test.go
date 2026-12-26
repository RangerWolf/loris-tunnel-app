package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"loris-tunnel/internal/conf"
)

type stubDesktop struct {
	mu               sync.Mutex
	listTunnelsCalls int
	setRunningCalls  int
	saveTunnelCalls  int
	listProvCalls    int
	saveJumperCalls  int
	startedCh        chan struct{}
	ignoreCtxBlockCh chan struct{}
}

func (d *stubDesktop) ListTunnels(ctx context.Context, _ ListTunnelsInput) (ListTunnelsResult, error) {
	if d.startedCh != nil {
		select {
		case d.startedCh <- struct{}{}:
		default:
		}
	}
	if d.ignoreCtxBlockCh != nil {
		// Deliberately ignore ctx.Done() to test post-call revocation enforcement.
		<-d.ignoreCtxBlockCh
	}
	d.mu.Lock()
	d.listTunnelsCalls++
	d.mu.Unlock()
	return ListTunnelsResult{
		Tunnels: []DesktopTunnelSummary{{ID: 1, Name: "web", Provider: "ssh", Mode: "local", Status: "stopped"}},
		Total:   1,
	}, nil
}

func (d *stubDesktop) SetTunnelRunning(_ context.Context, in SetTunnelRunningInput) (SetTunnelRunningResult, error) {
	d.mu.Lock()
	d.setRunningCalls++
	d.mu.Unlock()
	status := "stopped"
	if in.Running {
		status = "starting"
	}
	return SetTunnelRunningResult{TunnelID: in.TunnelID, Status: status, Changed: true}, nil
}

func (d *stubDesktop) SaveTunnel(_ context.Context, in SaveTunnelInput) (SaveTunnelResult, error) {
	d.mu.Lock()
	d.saveTunnelCalls++
	d.mu.Unlock()
	id := in.TunnelID
	if id == 0 {
		id = 42
	}
	return SaveTunnelResult{TunnelID: id, Created: in.TunnelID == 0, Status: "stopped"}, nil
}

func (d *stubDesktop) ListProviders(_ context.Context, _ ListProvidersInput) (ListProvidersResult, error) {
	d.mu.Lock()
	d.listProvCalls++
	d.mu.Unlock()
	return ListProvidersResult{
		Providers: []DesktopProviderSummary{{Provider: "ssh", Configured: true, ItemCount: 1}},
		Jumpers:   []DesktopJumperSummary{{ID: 1, Name: "jump", Host: "jump.example", Port: 22, User: "ops", AuthType: "ssh_agent"}},
	}, nil
}

func (d *stubDesktop) SaveJumper(_ context.Context, in SaveJumperInput) (SaveJumperResult, error) {
	d.mu.Lock()
	d.saveJumperCalls++
	d.mu.Unlock()
	id := in.JumperID
	if id == 0 {
		id = 7
	}
	return SaveJumperResult{JumperID: id, Created: in.JumperID == 0}, nil
}

// B05: Independent truth table over all 128 combinations of the 7 booleans.
func TestToolPermissions128Combinations(t *testing.T) {
	allTools := []string{
		"list_tunnels", "set_tunnel_running", "save_tunnel",
		"list_providers", "save_jumper",
		"list_resources", "get_resource", "list_policies", "get_policy",
		"create_ssh_connection", "preflight_ssh", "execute_ssh",
		"draft_policy_change", "submit_policy_change", "discard_policy_change",
		"list_databases", "list_tables", "describe_table", "execute_query",
	}
	for mask := 0; mask < 128; mask++ {
		p := ToolPermissions{
			ViewTunnels:   mask&(1<<0) != 0,
			RunTunnels:    mask&(1<<1) != 0,
			EditTunnels:   mask&(1<<2) != 0,
			ViewProviders: mask&(1<<3) != 0,
			ManageJumpers: mask&(1<<4) != 0,
			SSH:           mask&(1<<5) != 0,
			Database:      mask&(1<<6) != 0,
		}
		want := map[string]bool{
			"list_tunnels":          p.ViewTunnels,
			"set_tunnel_running":    p.RunTunnels,
			"save_tunnel":           p.EditTunnels,
			"list_providers":        p.ViewProviders,
			"save_jumper":           p.ManageJumpers,
			"list_resources":        p.SSH || p.Database,
			"get_resource":          p.SSH || p.Database,
			"list_policies":         p.SSH || p.Database,
			"get_policy":            p.SSH || p.Database,
			"create_ssh_connection": p.SSH,
			"preflight_ssh":         p.SSH,
			"execute_ssh":           p.SSH,
			"draft_policy_change":   p.SSH,
			"submit_policy_change":  p.SSH,
			"discard_policy_change": p.SSH,
			"list_databases":        p.Database,
			"list_tables":           p.Database,
			"describe_table":        p.Database,
			"execute_query":         p.Database,
		}
		for _, name := range allTools {
			if got := p.allows(name); got != want[name] {
				t.Fatalf("mask=%07b tool=%s got=%v want=%v", mask, name, got, want[name])
			}
		}
		if p.allows("delete_jumper") || p.allows("unknown_tool") || p.allows("") {
			t.Fatalf("mask=%07b must deny delete_jumper and unknown tools", mask)
		}
	}
}

// B02, B03, B04: Fresh install, upgrade without section, shared token, explicit all-false, unknown key.
func TestToolPermissionsPersistenceAndUpgradeDefaults(t *testing.T) {
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Fresh install with empty vault -> ViewTunnels=true, SSH=true, Database=true.
	// 1. Fresh install defers vault probe until first MCP enable; then grants ViewTunnels=true for new token.
	freshPath := filepath.Join(dir, "fresh.toml")
	freshSvc, err := New(storage, memoryVault{}, freshPath, "dev")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(freshSvc.Close)
	st, err := freshSvc.State()
	if err != nil {
		t.Fatal(err)
	}
	wantPending := ToolPermissions{ViewTunnels: false, SSH: true, Database: true}
	if st.ToolPermissions != wantPending || !st.ViewTunnelsDefaultPending {
		t.Fatalf("fresh pre-enable defaults = %+v pending=%v, want %+v pending=true", st.ToolPermissions, st.ViewTunnelsDefaultPending, wantPending)
	}
	st, err = freshSvc.ConfigureMCP(MCPSettings{Enabled: true, Port: freeTestPort(t)})
	if err != nil {
		t.Fatalf("fresh ConfigureMCP enable: %v", err)
	}
	wantFresh := ToolPermissions{ViewTunnels: true, SSH: true, Database: true}
	if st.ToolPermissions != wantFresh || st.ViewTunnelsDefaultPending {
		t.Fatalf("fresh post-enable defaults = %+v pending=%v, want %+v pending=false", st.ToolPermissions, st.ViewTunnelsDefaultPending, wantFresh)
	}

	// 2. Fresh config file with existing shared MCP token in vault -> ViewTunnels stays false after first enable.
	sharedVault := memoryVault{mcpTokenKey: "existing-shared-token"}
	envSwitchPath := filepath.Join(dir, "env-switch.toml")
	envSvc, err := New(storage, sharedVault, envSwitchPath, "prod")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(envSvc.Close)
	st, _ = envSvc.State()
	wantUpgrade := ToolPermissions{SSH: true, Database: true}
	if st.ToolPermissions != wantUpgrade || !st.ViewTunnelsDefaultPending {
		t.Fatalf("shared-token pre-enable defaults = %+v pending=%v, want %+v pending=true", st.ToolPermissions, st.ViewTunnelsDefaultPending, wantUpgrade)
	}
	st, err = envSvc.ConfigureMCP(MCPSettings{Enabled: true, Port: freeTestPort(t)})
	if err != nil {
		t.Fatalf("shared-token ConfigureMCP enable: %v", err)
	}
	if st.ToolPermissions != wantUpgrade || st.ViewTunnelsDefaultPending {
		t.Fatalf("shared-token post-enable defaults = %+v pending=%v, want %+v pending=false", st.ToolPermissions, st.ViewTunnelsDefaultPending, wantUpgrade)
	}

	// 3. Upgrade from old gateway.toml without [tool_permissions] -> SSH=true, Database=true, ViewTunnels=false.
	legacyPath := filepath.Join(dir, "legacy.toml")
	legacyTOML := "version = 1\ndefaults_initialized = true\n\n[mcp]\nenabled = false\nport = 18765\n"
	if err := os.WriteFile(legacyPath, []byte(legacyTOML), 0600); err != nil {
		t.Fatal(err)
	}
	legacySvc, err := New(storage, memoryVault{}, legacyPath, "dev")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(legacySvc.Close)
	st, _ = legacySvc.State()
	if st.ToolPermissions != wantUpgrade {
		t.Fatalf("upgrade defaults = %+v, want %+v", st.ToolPermissions, wantUpgrade)
	}

	// 4. Unknown permission key rejected without mutating state.
	if _, err := legacySvc.SetToolPermission("deleteJumpers", true); err == nil || err.Error() != "UNKNOWN_TOOL_PERMISSION" {
		t.Fatalf("expected UNKNOWN_TOOL_PERMISSION, got %v", err)
	}

	// 5. Explicit all-false persists across restart and survives port change & token rotation.
	for _, key := range []string{"ssh", "database", "viewTunnels", "runTunnels", "editTunnels", "viewProviders", "manageJumpers"} {
		if _, err := legacySvc.SetToolPermission(key, false); err != nil {
			t.Fatalf("SetToolPermission(%s, false): %v", key, err)
		}
	}
	if _, err := legacySvc.ConfigureMCP(MCPSettings{Enabled: false, Port: 19999}); err != nil {
		t.Fatalf("ConfigureMCP: %v", err)
	}
	if err := legacySvc.RotateMCPToken(); err != nil {
		t.Fatalf("RotateMCPToken: %v", err)
	}
	reloaded, err := New(storage, memoryVault{}, legacyPath, "dev")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reloaded.Close)
	st, _ = reloaded.State()
	if st.ToolPermissions != (ToolPermissions{}) {
		t.Fatalf("explicit all-false did not survive reload: %+v", st.ToolPermissions)
	}
}

type bearerTransport struct {
	auth string
	base http.RoundTripper
}

func (b bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", b.auth)
	return b.base.RoundTrip(clone)
}

func freeTestPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func connectMCPTestClient(t *testing.T, svc *Service) *mcp.ClientSession {
	t.Helper()
	st, err := svc.ConfigureMCP(MCPSettings{Enabled: true, Port: freeTestPort(t)})
	if err != nil {
		t.Fatalf("ConfigureMCP: %v", err)
	}
	rawJSON, err := svc.MCPJSON()
	if err != nil {
		t.Fatalf("MCPJSON: %v", err)
	}
	var cfg struct {
		MCPServers map[string]struct {
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal([]byte(rawJSON), &cfg); err != nil {
		t.Fatal(err)
	}
	srv := cfg.MCPServers["loris-tunnel"]
	_ = st
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	transport := &mcp.StreamableClientTransport{
		Endpoint: srv.URL,
		HTTPClient: &http.Client{
			Transport: bearerTransport{auth: srv.Headers["Authorization"], base: http.DefaultTransport},
		},
	}
	session, err := client.Connect(context.Background(), transport, nil)
	if err != nil {
		t.Fatalf("MCP client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

// B06, B07, B08, B09: Real SDK discovery, direct call rejection after revocation, shared tool filtering, draft invalidation.
func TestMCPToolPermissionsDiscoveryAndDirectCallEnforcement(t *testing.T) {
	svc, _, _ := testService(t)
	desk := &stubDesktop{}
	svc.SetDesktop(desk)

	// Enable all 7 permissions -> must expose all 19 tools.
	for _, key := range []string{"viewTunnels", "runTunnels", "editTunnels", "viewProviders", "manageJumpers", "ssh", "database"} {
		if _, err := svc.SetToolPermission(key, true); err != nil {
			t.Fatal(err)
		}
	}
	session := connectMCPTestClient(t, svc)

	listNames := func() []string {
		res, err := session.ListTools(context.Background(), &mcp.ListToolsParams{})
		if err != nil {
			t.Fatalf("ListTools: %v", err)
		}
		names := make([]string, 0, len(res.Tools))
		for _, tool := range res.Tools {
			names = append(names, tool.Name)
		}
		slices.Sort(names)
		return names
	}

	all19 := []string{
		"create_ssh_connection", "describe_table", "discard_policy_change", "draft_policy_change",
		"execute_query", "execute_ssh", "get_policy", "get_resource",
		"list_databases", "list_policies", "list_providers", "list_resources",
		"list_tables", "list_tunnels", "preflight_ssh", "save_jumper",
		"save_tunnel", "set_tunnel_running", "submit_policy_change",
	}
	if got := listNames(); !slices.Equal(got, all19) {
		t.Fatalf("all-on tools = %v, want %v", got, all19)
	}

	// Call list_tunnels while enabled -> succeeds.
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_tunnels", Arguments: map[string]any{}})
	if err != nil || res.IsError {
		t.Fatalf("list_tunnels while enabled failed: err=%v res=%+v", err, res)
	}
	if desk.listTunnelsCalls != 1 {
		t.Fatalf("expected 1 list_tunnels call, got %d", desk.listTunnelsCalls)
	}

	// Revoke viewTunnels on the SAME session -> list_tunnels disappears and direct call returns TOOL_PERMISSION_DENIED.
	if _, err := svc.SetToolPermission("viewTunnels", false); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(listNames(), "list_tunnels") {
		t.Fatal("list_tunnels should not be discovered after revoking viewTunnels")
	}
	denied, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_tunnels", Arguments: map[string]any{}})
	if err != nil {
		t.Fatalf("CallTool transport error: %v", err)
	}
	if !denied.IsError {
		t.Fatal("expected TOOL_PERMISSION_DENIED error result for revoked tool")
	}
	if text, _ := json.Marshal(denied.StructuredContent); !strings.Contains(string(text), "TOOL_PERMISSION_DENIED") {
		t.Fatalf("expected TOOL_PERMISSION_DENIED, got %s", string(text))
	}
	if desk.listTunnelsCalls != 1 {
		t.Fatalf("revoked tool must not invoke desktop adapter, calls=%d", desk.listTunnelsCalls)
	}

	// B08: Disable SSH while keeping Database enabled -> SSH policies hidden, DB policies visible.
	if _, err := svc.SetToolPermission("ssh", false); err != nil {
		t.Fatal(err)
	}
	policies, err := svc.ListAgentPolicies()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range policies.Policies {
		if p.Policy.Type == "ssh" {
			t.Fatalf("SSH policy %q leaked when SSH permission disabled", p.Policy.ID)
		}
	}
	if _, err := svc.GetAgentPolicy("ssh-readonly"); err == nil {
		t.Fatal("GetAgentPolicy(ssh-readonly) must fail when SSH permission disabled")
	}

	// B09: Re-enable SSH, create policy draft, disable SSH, re-enable SSH -> old draft must be invalid.
	if _, err := svc.SetToolPermission("ssh", true); err != nil {
		t.Fatal(err)
	}
	tempName := "Temp SSH Policy"
	tempGroups := []string{"system"}
	draft, err := svc.DraftPolicyChange(PolicyChangeRequest{
		Policies: []PolicyChangePolicy{{
			Action:        "create",
			Name:          &tempName,
			EnabledGroups: &tempGroups,
		}},
	})
	if err != nil {
		t.Fatalf("DraftPolicyChange: %v", err)
	}
	if _, err := svc.SetToolPermission("ssh", false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetToolPermission("ssh", true); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SubmitPolicyChange(draft.DraftID, true); err == nil {
		t.Fatal("old draft created before SSH revocation must not be submittable")
	}

	// All-off -> 0 tools discovered, session still healthy.
	for _, key := range []string{"viewTunnels", "runTunnels", "editTunnels", "viewProviders", "manageJumpers", "ssh", "database"} {
		if _, err := svc.SetToolPermission(key, false); err != nil {
			t.Fatal(err)
		}
	}
	if got := listNames(); len(got) != 0 {
		t.Fatalf("expected 0 tools when all permissions disabled, got %v", got)
	}
}

// B01: Without desktop adapter, management tools are never published even if enabled.
func TestMCPWithoutDesktopAdapterNeverPublishesDesktopTools(t *testing.T) {
	svc, _, _ := testService(t)
	for _, key := range []string{"viewTunnels", "runTunnels", "editTunnels", "viewProviders", "manageJumpers", "ssh", "database"} {
		if _, err := svc.SetToolPermission(key, true); err != nil {
			t.Fatal(err)
		}
	}
	session := connectMCPTestClient(t, svc)
	res, err := session.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tools) != 14 {
		t.Fatalf("expected 14 non-desktop tools without adapter, got %d", len(res.Tools))
	}
	for _, tool := range res.Tools {
		switch tool.Name {
		case "list_tunnels", "set_tunnel_running", "save_tunnel", "list_providers", "save_jumper":
			t.Fatalf("desktop tool %q must not be registered without desktop adapter", tool.Name)
		}
	}
}

// B10: Concurrency & race check for simultaneous permission toggles, tool calls, and state reads.
func TestToolPermissionsConcurrentAccessRace(t *testing.T) {
	svc, _, _ := testService(t)
	svc.SetDesktop(&stubDesktop{})
	session := connectMCPTestClient(t, svc)

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < 15; j++ {
				_, _ = svc.SetToolPermission("viewTunnels", (id+j)%2 == 0)
				_, _ = svc.State()
			}
		}(i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 15; j++ {
				_, _ = session.ListTools(context.Background(), &mcp.ListToolsParams{})
				_, _ = session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_tunnels", Arguments: map[string]any{}})
			}
		}()
	}
	wg.Wait()
}

type failingVault struct {
	err error
}

func (f failingVault) Get(string) (string, error)    { return "", f.err }
func (f failingVault) Set(string, string) error      { return f.err }
func (f failingVault) Delete(string) error           { return f.err }

// P1 #1: Vault read error on missing gateway.toml must NOT default ViewTunnels=true.
func TestToolPermissionsVaultReadErrorDoesNotGrantViewTunnels(t *testing.T) {
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := New(storage, failingVault{err: errors.New("Keychain read failed (-128)")}, filepath.Join(dir, "missing.toml"), "prod")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	st, err := svc.State()
	if err != nil {
		t.Fatal(err)
	}
	if st.ToolPermissions.ViewTunnels {
		t.Fatalf("vault read error must keep ViewTunnels=false, got %+v", st.ToolPermissions)
	}
	if !st.ToolPermissions.SSH || !st.ToolPermissions.Database {
		t.Fatalf("expected SSH and Database true on uncertain vault, got %+v", st.ToolPermissions)
	}
}

// P1 #2: In-flight read call that ignores ctx cancellation must still be rejected after revocation.
func TestMCPInFlightCallRevokedBeforeResponseReturnsDenied(t *testing.T) {
	svc, _, _ := testService(t)
	started := make(chan struct{}, 1)
	release := make(chan struct{})
	desk := &stubDesktop{startedCh: started, ignoreCtxBlockCh: release}
	svc.SetDesktop(desk)
	if _, err := svc.SetToolPermission("viewTunnels", true); err != nil {
		t.Fatal(err)
	}
	session := connectMCPTestClient(t, svc)

	type callOutcome struct {
		res *mcp.CallToolResult
		err error
	}
	done := make(chan callOutcome, 1)
	go func() {
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: "list_tunnels", Arguments: map[string]any{}})
		done <- callOutcome{res: res, err: err}
	}()

	<-started
	if _, err := svc.SetToolPermission("viewTunnels", false); err != nil {
		t.Fatal(err)
	}
	close(release)

	out := <-done
	if out.err != nil {
		t.Fatalf("unexpected transport error: %v", out.err)
	}
	if !out.res.IsError {
		t.Fatalf("expected TOOL_PERMISSION_DENIED after revocation, got data: %+v", out.res.StructuredContent)
	}
	raw, _ := json.Marshal(out.res.StructuredContent)
	if !strings.Contains(string(raw), "TOOL_PERMISSION_DENIED") {
		t.Fatalf("expected TOOL_PERMISSION_DENIED, got %s", string(raw))
	}
}

// Align frontend/src/utils/mcp-tool-reference.json against real SDK ListTools schemas.
func TestMCPToolReferenceMatchesSDKSchemas(t *testing.T) {
	refBytes, err := os.ReadFile(filepath.Join("..", "..", "frontend", "src", "utils", "mcp-tool-reference.json"))
	if err != nil {
		t.Fatalf("read mcp-tool-reference.json: %v", err)
	}
	var ref map[string]struct {
		Params []struct {
			Name     string `json:"name"`
			Type     string `json:"type"`
			Required bool   `json:"required"`
		} `json:"params"`
	}
	if err := json.Unmarshal(refBytes, &ref); err != nil {
		t.Fatalf("parse mcp-tool-reference.json: %v", err)
	}

	svc, _, _ := testService(t)
	svc.SetDesktop(&stubDesktop{})
	for _, key := range []string{"viewTunnels", "runTunnels", "editTunnels", "viewProviders", "manageJumpers", "ssh", "database"} {
		if _, err := svc.SetToolPermission(key, true); err != nil {
			t.Fatal(err)
		}
	}
	session := connectMCPTestClient(t, svc)
	res, err := session.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}

	if len(res.Tools) != len(ref) {
		t.Fatalf("tool count mismatch: SDK=%d reference=%d", len(res.Tools), len(ref))
	}
	for _, tool := range res.Tools {
		entry, ok := ref[tool.Name]
		if !ok {
			t.Fatalf("SDK tool %q missing from mcp-tool-reference.json", tool.Name)
		}
		schemaBytes, err := json.Marshal(tool.InputSchema)
		if err != nil {
			t.Fatalf("marshal schema for %s: %v", tool.Name, err)
		}
		var schema struct {
			Properties map[string]struct {
				Type any `json:"type"`
			} `json:"properties"`
			Required []string `json:"required"`
		}
		if err := json.Unmarshal(schemaBytes, &schema); err != nil {
			t.Fatalf("parse schema for %s: %v", tool.Name, err)
		}
		reqSet := map[string]bool{}
		for _, r := range schema.Required {
			reqSet[r] = true
		}
		if len(entry.Params) != len(schema.Properties) {
			t.Fatalf("tool %s param count mismatch: reference=%d schema=%d", tool.Name, len(entry.Params), len(schema.Properties))
		}
		for _, p := range entry.Params {
			prop, exists := schema.Properties[p.Name]
			if !exists {
				t.Fatalf("tool %s reference param %q not in SDK schema", tool.Name, p.Name)
			}
			if p.Required != reqSet[p.Name] {
				t.Fatalf("tool %s param %q required mismatch: reference=%v schema=%v", tool.Name, p.Name, p.Required, reqSet[p.Name])
			}
			var types []string
			switch tv := prop.Type.(type) {
			case string:
				types = []string{tv}
			case []any:
				for _, item := range tv {
					if s, ok := item.(string); ok {
						types = append(types, s)
					}
				}
			}
			if len(types) > 0 && !slices.Contains(types, p.Type) {
				t.Fatalf("tool %s param %q type mismatch: reference=%q schema=%v", tool.Name, p.Name, p.Type, types)
			}
		}
	}
}
