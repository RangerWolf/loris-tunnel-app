package gateway

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDesktopToolsValidationAndConfirmation(t *testing.T) {
	svc, _, _ := testService(t)
	desk := &stubDesktop{}
	svc.SetDesktop(desk)
	for _, key := range []string{"viewTunnels", "runTunnels", "editTunnels", "viewProviders", "manageJumpers"} {
		if _, err := svc.SetToolPermission(key, true); err != nil {
			t.Fatal(err)
		}
	}
	session := connectMCPTestClient(t, svc)

	call := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("CallTool(%s): %v", name, err)
		}
		return res
	}
	codeOf := func(res *mcp.CallToolResult) string {
		raw, _ := json.Marshal(res.StructuredContent)
		var out struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(raw, &out)
		return out.Code
	}

	// Write tools require confirmed=true and never call adapter when missing/false.
	for _, tc := range []struct {
		name string
		args map[string]any
	}{
		{"set_tunnel_running", map[string]any{"tunnel_id": 1, "running": true, "confirmed": false}},
		{"save_tunnel", map[string]any{"name": "t1", "provider": "ssh", "mode": "local", "confirmed": false}},
		{"save_jumper", map[string]any{"name": "j1", "host": "10.0.0.1", "user": "ops", "confirmed": false}},
	} {
		res := call(tc.name, tc.args)
		if !res.IsError || codeOf(res) != "CONFIRMATION_REQUIRED" {
			t.Fatalf("%s without confirmation: isError=%v code=%q", tc.name, res.IsError, codeOf(res))
		}
	}
	if desk.setRunningCalls != 0 || desk.saveTunnelCalls != 0 || desk.saveJumperCalls != 0 {
		t.Fatal("unconfirmed writes must not invoke desktop adapter")
	}

	// Invalid arguments rejected before invoking desktop adapter.
	if res := call("set_tunnel_running", map[string]any{"tunnel_id": 0, "running": true, "confirmed": true}); !res.IsError || codeOf(res) != "INVALID_ARGUMENT" {
		t.Fatalf("expected INVALID_ARGUMENT for tunnel_id=0, got %+v", res)
	}
	if res := call("save_tunnel", map[string]any{"name": "", "provider": "ssh", "mode": "local", "confirmed": true}); !res.IsError || codeOf(res) != "INVALID_ARGUMENT" {
		t.Fatalf("expected INVALID_ARGUMENT for empty tunnel name, got %+v", res)
	}
	if res := call("save_jumper", map[string]any{"name": "j1", "host": "", "user": "ops", "confirmed": true}); !res.IsError || codeOf(res) != "INVALID_ARGUMENT" {
		t.Fatalf("expected INVALID_ARGUMENT for empty jumper host, got %+v", res)
	}

	// Valid confirmed calls succeed and return minimal structured responses.
	if res := call("set_tunnel_running", map[string]any{"tunnel_id": 1, "running": true, "confirmed": true}); res.IsError {
		t.Fatalf("set_tunnel_running failed: %+v", res)
	}
	if res := call("save_tunnel", map[string]any{"name": "t1", "provider": "ssh", "mode": "local", "jumper_ids": []int{1}, "confirmed": true}); res.IsError {
		t.Fatalf("save_tunnel failed: %+v", res)
	}
	if res := call("save_jumper", map[string]any{"name": "j1", "host": "10.0.0.1", "user": "ops", "confirmed": true}); res.IsError {
		t.Fatalf("save_jumper failed: %+v", res)
	}
	if res := call("list_providers", map[string]any{}); res.IsError {
		t.Fatalf("list_providers failed: %+v", res)
	} else if raw, _ := json.Marshal(res.StructuredContent); !strings.Contains(string(raw), `"jumpers"`) {
		t.Fatalf("unexpected list_providers payload: %s", string(raw))
	}
}
