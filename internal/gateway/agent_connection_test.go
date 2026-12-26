package gateway

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func verifiedSSHSource(t *testing.T) (*Service, memoryVault, Resource) {
	t.Helper()
	s, vault, in := independentFixture(t)
	proof, err := s.TestDraft(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	in.VerificationToken = proof.VerificationToken
	state, err := s.SaveResource(in)
	if err != nil {
		t.Fatal(err)
	}
	enableResource(t, s, state.Resources[0].ID)
	return s, vault, s.data.Resources[0]
}

func TestMCPCreateSSHConnection(t *testing.T) {
	s, vault, src := verifiedSSHSource(t)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	if _, err := s.ConfigureMCP(MCPSettings{Enabled: true, Port: port}); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   "http://127.0.0.1:" + strconv.Itoa(port) + "/mcp",
		HTTPClient: &http.Client{Transport: tokenTransport{vault[mcpTokenKey]}},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	call := func(name string, args map[string]any) map[string]any {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil || result.IsError {
			t.Fatalf("%s: %v %v", name, err, result)
		}
		return toolResultJSON(t, result)
	}
	created := call("create_ssh_connection", map[string]any{"source_resource_id": src.ID, "name": "second", "confirmed": true, "enable_access": true})
	id, _ := created["id"].(string)
	if id == "" || id == src.ID || created["ready"] != true || created["policyId"] != src.PolicyID {
		t.Fatalf("unexpected result: %v", created)
	}
	raw, _ := json.Marshal(created)
	for _, secret := range []string{src.CredentialRef, src.TargetHost, src.Username, src.SSHHostKey, src.Fingerprint, "keyPath", "jumperRefs"} {
		if strings.Contains(string(raw), secret) {
			t.Fatal("sensitive field in response")
		}
	}
	clone := s.data.Resources[1]
	if !sameCredentialContext(src, clone) || src.CredentialRef == clone.CredentialRef || src.Fingerprint == clone.Fingerprint || !reflect.DeepEqual(src, s.data.Resources[0]) {
		t.Fatal("source mutated or copy shares credentials or proof")
	}
	if _, err := s.DeleteResource(src.ID); err != nil {
		t.Fatal(err)
	}
	if len(call("list_resources", nil)["resources"].([]any)) != 1 {
		t.Fatal("clone lost access")
	}
	call("list_policies", nil)
	command := map[string]any{"resource_id": id, "command": "uptime"}
	if call("preflight_ssh", command)["decision"].(map[string]any)["allowed"] != true {
		t.Fatal("preflight failed")
	}
	if call("execute_ssh", command)["stdout"] != "ok" {
		t.Fatal("execution failed")
	}
}

func TestAgentConnectionChecks(t *testing.T) {
	s, vault, src := verifiedSSHSource(t)
	ctx := t.Context()
	in := createSSHInput{SourceResourceID: src.ID, Name: "second", Confirmed: true}
	for _, tc := range []struct {
		code   string
		change func(*createSSHInput)
	}{
		{"CONFIRMATION_REQUIRED", func(i *createSSHInput) { i.Confirmed = false }},
		{"INVALID_NAME", func(i *createSSHInput) { i.Name = "  " }},
		{"DUPLICATE_NAME", func(i *createSSHInput) { i.Name = strings.ToUpper(src.Name) }},
		{"SOURCE_OVERRIDES_FORBIDDEN", func(i *createSSHInput) { i.TargetHost = "new.example" }},
		{"SOURCE_OVERRIDES_FORBIDDEN", func(i *createSSHInput) { i.Username = "other" }},
		{"RESOURCE_UNAVAILABLE", func(i *createSSHInput) { i.SourceResourceID = "absent" }},
	} {
		input := in
		tc.change(&input)
		if got := createError(t, ctx, s, input); got != tc.code {
			t.Fatalf("%s: %s", tc.code, got)
		}
	}
	for _, tc := range []struct {
		code   string
		change func(*Resource)
	}{
		{"SOURCE_NOT_ELIGIBLE", func(r *Resource) { r.Enabled = false }},
		{"SOURCE_NOT_ELIGIBLE", func(r *Resource) { r.Type = "mysql" }},
		{"POLICY_DENIED", func(r *Resource) { r.PolicyID = "ssh-unrestricted" }},
		{"RESOURCE_CHANGED", func(r *Resource) { r.Fingerprint = "" }},
		{"CONNECTION_FAILED", func(r *Resource) { r.SSHHostKey = "wrong" }},
	} {
		s.data.Resources[0] = src
		tc.change(&s.data.Resources[0])
		if got := createError(t, ctx, s, in); got != tc.code {
			t.Fatalf("%s: %s", tc.code, got)
		}
	}
	s.data.Resources[0] = src
	n := len(vault)
	path := s.path
	s.path = filepath.Join(path, "invalid")
	if createError(t, ctx, s, in) != "SAVE_FAILED" || len(vault) != n || len(s.data.Resources) != 1 {
		t.Fatal("partial write")
	}
	s.path = path
	result, err := s.createSSHConnection(ctx, in)
	if err != nil || result.Enabled || !result.Verified || result.Ready {
		t.Fatalf("default access: %+v %v", result, err)
	}
}

func createError(t *testing.T, ctx context.Context, s *Service, in createSSHInput) string {
	t.Helper()
	_, err := s.createSSHConnection(ctx, in)
	return errorCode(t, err)
}

func TestAgentNewSSHDestinationRequiresLocalVerification(t *testing.T) {
	s, vault, _ := independentFixture(t)
	in := createSSHInput{Name: "new", Confirmed: true, TargetHost: "new.example", Username: "reader", JumperNames: []string{"test jump"}, EnableAccess: true}
	if createError(t, t.Context(), s, in) != "LOCAL_VERIFICATION_REQUIRED" {
		t.Fatal("allowed unverified access")
	}
	in.EnableAccess = false
	for _, names := range [][]string{{"missing"}, {"test jump", "test jump"}} {
		bad := in
		bad.JumperNames = names
		if createError(t, t.Context(), s, bad) != "INVALID_JUMPER" {
			t.Fatal("invalid jumper accepted")
		}
	}
	result, err := s.createSSHConnection(t.Context(), in)
	if err != nil || result.Ready || result.Enabled || result.Verified || len(vault) != 0 || len(s.data.Resources) != 1 {
		t.Fatalf("%+v %v", result, err)
	}
	r := s.data.Resources[0]
	if r.TargetHost != in.TargetHost || r.TargetPort != 22 || r.Username != in.Username || r.AuthType != "ssh_agent" || r.PolicyID != "ssh-readonly" || r.BypassHostVerification || r.CredentialRef != "" || r.Enabled {
		t.Fatal("unsafe defaults")
	}
	if _, err = s.SetEnabled(result.ID, true); err == nil {
		t.Fatal("enabled without verification")
	}
}

func TestAgentCopySSHKeyRequiresOriginalIdentity(t *testing.T) {
	f, _, _ := newKeyFixture(t, true, false)
	in := f.input("local")
	proof, err := f.s.TestDraft(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	in.VerificationToken = proof.VerificationToken
	state, err := f.s.SaveResource(in)
	if err != nil {
		t.Fatal(err)
	}
	source := state.Resources[0].ID
	enableResource(t, f.s, source)
	req := createSSHInput{SourceResourceID: source, Name: "key copy", Confirmed: true, EnableAccess: true}
	created, err := f.s.createSSHConnection(t.Context(), req)
	if err != nil || !created.Ready {
		t.Fatalf("copy: %+v %v", created, err)
	}
	before := len(f.auths.list())
	writeKey(t, filepath.Join(f.home, ".ssh", "dev.pem"), "")
	req.Name = "changed"
	if createError(t, t.Context(), f.s, req) != "RESOURCE_CHANGED" || len(f.auths.list()) != before || len(f.s.data.Resources) != 2 {
		t.Fatal("replacement key used or saved")
	}
}
