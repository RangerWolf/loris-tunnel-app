package gateway

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/model"
)

type memoryVault map[string]string

func (v memoryVault) Get(key string) (string, error) {
	value, ok := v[key]
	if !ok {
		return "", os.ErrNotExist
	}
	return value, nil
}
func (v memoryVault) Set(key, value string) error { v[key] = value; return nil }
func (v memoryVault) Delete(key string) error     { delete(v, key); return nil }

func testService(t *testing.T) (*Service, memoryVault, ResourceInput) {
	t.Helper()
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = storage.Update(func(c *conf.Config) error {
		c.Jumpers = []model.Jumper{{ID: 1, Name: "jumper", Host: "jump.example", User: "test", AuthType: "password", Password: "jumper-secret"}}
		c.Tunnels = []model.Tunnel{{ID: 1, Name: "tunnel", RemoteHost: "target.example", RemotePort: 22, JumperIDs: []int{1}}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	vault := memoryVault{}
	s, err := New(storage, vault, filepath.Join(dir, "gateway", "gateway.toml"), "dev")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s, vault, ResourceInput{Resource: Resource{Name: "Test resource", Type: "ssh", TunnelID: 1, PolicyID: "ssh-readonly", Username: "reader", AuthType: "password"}, Password: "target-secret"}
}

func markVerified(t *testing.T, s *Service) Resource {
	t.Helper()
	cfg, err := s.storage.Load()
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.data.Resources[0]
	if err := s.vault.Set(s.credentialKey("fingerprint"), randomSecret()); err != nil {
		t.Fatal(err)
	}
	_, _, fingerprint, err := s.resolve(cfg, r)
	if err != nil {
		t.Fatal(err)
	}
	r.Fingerprint = fingerprint
	r.SSHHostKey = "SHA256:fixture"
	next := s.copyData()
	next.Resources[0] = r
	if err := s.save(next); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAuthorizationAndCredentialTransaction(t *testing.T) {
	s, vault, input := testService(t)
	state, err := s.SaveResource(input)
	if err != nil {
		t.Fatal(err)
	}
	resource := state.Resources[0]
	if resource.Enabled || resource.Verified {
		t.Fatal("new resource was authorized")
	}
	if _, err = s.SetEnabled(resource.ID, true); err == nil {
		t.Fatal("enabled without verification")
	}
	if err = s.CheckTunnelDeletion(1); err == nil {
		t.Fatal("referenced tunnel could be deleted")
	}
	r := markVerified(t, s)
	if _, err = s.SetEnabled(r.ID, true); err != nil {
		t.Fatal(err)
	}
	originalPath := s.path
	s.path = filepath.Join(originalPath, "cannot-write")
	input.ID = r.ID
	input.Password = "new-secret"
	if _, err = s.SaveResource(input); err == nil {
		t.Fatal("expected a write error")
	}
	s.path = originalPath
	if vault[s.credentialKey(r.CredentialRef)] != "target-secret" || len(vault) != 2 {
		t.Fatal("credential changed despite config failure")
	}
	state, err = s.State()
	if err != nil || !state.Resources[0].Enabled {
		t.Fatalf("original consistent authorization lost: %v", err)
	}
	_, err = s.storage.Update(func(c *conf.Config) error { c.Tunnels[0].Name = "renamed"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	state, err = s.State()
	if err != nil || !state.Resources[0].Enabled || state.Resources[0].TunnelName != "renamed" {
		t.Fatalf("rename did not preserve authorization: %v", err)
	}
	_, err = s.storage.Update(func(c *conf.Config) error { c.Jumpers[0].Password = "changed"; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.runSSH(context.Background(), r.ID, "uptime", false); err == nil || err.Error() != "RESOURCE_CHANGED" {
		t.Fatalf("pre-execution rejection: %v", err)
	}
	state, err = s.State()
	if err != nil || state.Resources[0].Enabled || state.Resources[0].Verified {
		t.Fatalf("changed connection remained authorized: %v", err)
	}
	raw, err := os.ReadFile(s.path)
	if err != nil || strings.Contains(string(raw), "target-secret") || strings.Contains(string(raw), "jumper-secret") {
		t.Fatal("credential leaked into gateway config")
	}
}

func TestSSHAllowlist(t *testing.T) {
	p := Policy{Type: "ssh", Mode: "allowlist", Rules: []string{"df -h", "uptime", "systemctl status nginx"}}
	for _, input := range []string{"df -h", "df  '-h'", "uptime", "systemctl status nginx"} {
		if _, err := authorizedCommand(p, input); err != nil {
			t.Errorf("rejected %q: %v", input, err)
		}
	}
	for _, input := range []string{"df -h /", "df -h; uptime", "df -h &", "df -h > out", "df -h | cat", "df -h $(id)", "df -h `id`", "A=1 df -h", "df \\-h", "df -h\nuptime"} {
		if _, err := authorizedCommand(p, input); err == nil {
			t.Errorf("accepted %q", input)
		}
	}
	for _, input := range []string{"bash -c uptime", "/bin/sh -c uptime", "sudo uptime", "env uptime", "python3 -c foo"} {
		if _, err := parseLiteralCommand(input); err == nil {
			t.Errorf("accepted interpreter %q", input)
		}
	}
}

type tokenTransport struct{ token string }

func (t tokenTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("Authorization", "Bearer "+t.token)
	return http.DefaultTransport.RoundTrip(req)
}

func TestMCPAuthenticationAndToolDiscovery(t *testing.T) {
	s, vault, _ := testService(t)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	state, err := s.ConfigureMCP(MCPSettings{Enabled: true, Port: port})
	if err != nil || !state.Running {
		t.Fatalf("start MCP: %v", err)
	}
	token := vault[mcpTokenKey]
	address := "127.0.0.1:" + strconv.Itoa(port)
	endpoint := "http://" + address + "/mcp"
	ctx := context.Background()
	connect := func(token string) (*mcp.ClientSession, error) {
		client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
		return client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: tokenTransport{token}}}, nil)
	}
	session, err := connect(token)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := session.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 14 {
		t.Fatalf("list tools = %v, %v", tools, err)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_resources"})
	if err != nil || result.IsError {
		t.Fatalf("list_resources = %v, %v", result, err)
	}
	_ = session.Close()
	if err = s.RotateMCPToken(); err != nil {
		t.Fatal(err)
	}
	if session, err = connect(token); err == nil {
		session.Close()
		t.Fatal("old token accepted")
	}
	token = vault[mcpTokenKey]
	config, err := s.MCPJSON()
	if err != nil || token == "" || !strings.Contains(config, "Bearer "+token) {
		t.Fatal("export did not contain the rotated credential")
	}
	session, err = connect(token)
	if err != nil {
		t.Fatal("new credential rejected", err)
	}
	_ = session.Close()
	handler := s.mcpHandler(address, token)
	for _, test := range []struct {
		host, origin, token string
		status              int
	}{
		{"wrong.example", "", token, http.StatusForbidden},
		{address, "http://wrong.example", token, http.StatusForbidden},
		{address, "", "invalid", http.StatusUnauthorized},
	} {
		req := httptest.NewRequest(http.MethodPost, endpoint, nil)
		req.Host = test.host
		if test.origin != "" {
			req.Header.Set("Origin", test.origin)
		}
		req.Header.Set("Authorization", "Bearer "+test.token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != test.status {
			t.Errorf("%+v: got %d", test, rec.Code)
		}
	}
	if _, err = s.ConfigureMCP(MCPSettings{Port: port}); err != nil {
		t.Fatal(err)
	}
	if session, err = connect(token); err == nil {
		session.Close()
		t.Fatal("disabled server accepted a connection")
	}
}

func TestDatabaseResourceTypes(t *testing.T) {
	s, _, _ := testService(t)
	for _, kind := range []string{"mysql", "clickhouse", "doris", "postgres", "redis", "elasticsearch", "mongodb"} {
		st, err := s.SaveResource(ResourceInput{Resource: Resource{Name: kind, Type: kind, TunnelID: 1, PolicyID: "sql-readonly", Username: "reader"}, Password: "secret"})
		if err != nil {
			t.Fatalf("save %s: %v", kind, err)
		}
		if len(st.Resources) > 0 {
			if _, err := s.DeleteResource(st.Resources[0].ID); err != nil {
				t.Fatalf("cleanup %s: %v", kind, err)
			}
		}
	}
	if _, err := s.SaveResource(ResourceInput{Resource: Resource{Name: "oracle", Type: "oracle", TunnelID: 1, PolicyID: "sql-readonly", Username: "reader"}}); err == nil {
		t.Fatal("accepted an unsupported database")
	}
}

func TestResourceCancellation(t *testing.T) {
	s, _, input := testService(t)
	if _, err := s.SaveResource(input); err != nil {
		t.Fatal(err)
	}
	resource := markVerified(t, s)
	if _, err := s.SetEnabled(resource.ID, true); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.active["example"] = activeRequest{resource.ID, cancel}
	if _, err := s.SetEnabled(resource.ID, false); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("in-flight operation was not canceled")
	}
}

func TestMCPTokenSharedAcrossEnvironments(t *testing.T) {
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	vault := memoryVault{
		"loris-gateway:prod:mcp": "legacy-prod-token",
		"loris-gateway:dev:mcp":  "legacy-dev-token",
	}
	devSvc, err := New(storage, vault, filepath.Join(dir, "dev", "gateway.toml"), "dev")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(devSvc.Close)
	prodSvc, err := New(storage, vault, filepath.Join(dir, "prod", "gateway.toml"), "prod")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(prodSvc.Close)

	devJSON, err := devSvc.MCPJSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(devJSON, "Bearer legacy-prod-token") {
		t.Fatalf("dev did not migrate legacy prod token: %s", devJSON)
	}
	if vault[mcpTokenKey] != "legacy-prod-token" {
		t.Fatalf("shared vault key = %q, want legacy-prod-token", vault[mcpTokenKey])
	}

	prodJSON, err := prodSvc.MCPJSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prodJSON, "Bearer legacy-prod-token") {
		t.Fatalf("prod did not use shared token: %s", prodJSON)
	}

	if err := devSvc.RotateMCPToken(); err != nil {
		t.Fatal(err)
	}
	rotated := vault[mcpTokenKey]
	if rotated == "" || rotated == "legacy-prod-token" {
		t.Fatalf("rotated token invalid: %q", rotated)
	}
	prodJSON, err = prodSvc.MCPJSON()
	if err != nil || !strings.Contains(prodJSON, "Bearer "+rotated) {
		t.Fatalf("prod did not see rotated shared token: %v %s", err, prodJSON)
	}

	// Fallback to the current environment's legacy token when no prod token exists.
	devOnlyVault := memoryVault{"loris-gateway:dev:mcp": "dev-only-token"}
	devOnlySvc, err := New(storage, devOnlyVault, filepath.Join(dir, "dev-only", "gateway.toml"), "dev")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(devOnlySvc.Close)
	devOnlyJSON, err := devOnlySvc.MCPJSON()
	if err != nil || !strings.Contains(devOnlyJSON, "Bearer dev-only-token") || devOnlyVault[mcpTokenKey] != "dev-only-token" {
		t.Fatalf("dev-only fallback failed: %v %q %s", err, devOnlyVault[mcpTokenKey], devOnlyJSON)
	}
}
