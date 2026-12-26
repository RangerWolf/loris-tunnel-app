package gateway

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"loris-tunnel/internal/conf"
)

func TestEmbeddedDefaultsAndReset(t *testing.T) {
	s, vault, _ := testService(t)
	for _, env := range []string{"dev", "beta", "prod"} {
		other, err := New(s.storage, vault, filepath.Join(t.TempDir(), "gateway.toml"), env)
		if err != nil {
			t.Fatal(err)
		}
		state, err := other.State()
		if err != nil || !state.DefaultsInitialized || state.DefaultsError != "" {
			t.Fatalf("defaults: %+v %v", state, err)
		}
		p, err := other.DefaultPolicy(context.Background(), "ssh")
		if err != nil || len(p.EnabledGroups) != 11 || !p.AllowPipeline || p.Name != "SSH Read-Only" {
			t.Fatalf("defaults: %+v %v", p, err)
		}
		sqlPolicy, err := other.DefaultPolicy(context.Background(), "sql")
		if err != nil || sqlPolicy.Name != "DB Read-Only" || len(sqlPolicy.EnabledGroups) != len(dbReadonlyGroups) {
			t.Fatalf("sql defaults: %+v %v", sqlPolicy, err)
		}
		for _, preset := range state.Policies {
			if preset.Preset && preset.Name == "" {
				t.Fatalf("preset without name: %+v", preset)
			}
		}
		other.Close()
	}
}

func TestRetryPolicyDefaultsAndLegacyConfig(t *testing.T) {
	s, vault, _ := testService(t)
	legacyPath := filepath.Join(t.TempDir(), "legacy.toml")
	raw := []byte(`version = 1
[[security_policies]]
id = "ssh-readonly"
name = "SSH read-only operations"
type = "ssh"
mode = "readonly"
[mcp]
port = 18765
`)
	if err := os.WriteFile(legacyPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	legacySvc, err := New(s.storage, vault, legacyPath, "dev")
	if err != nil {
		t.Fatal(err)
	}
	defer legacySvc.Close()
	legacyState, err := legacySvc.State()
	if err != nil || !legacyState.DefaultsInitialized {
		t.Fatalf("legacy state: %+v %v", legacyState, err)
	}
	if preset, ok := policyFor(legacyState.Policies, "ssh-readonly"); !ok || preset.Name != "SSH Read-Only" {
		t.Fatalf("legacy preset name not normalized: %+v", preset)
	}
	if raw, err := os.ReadFile(legacyPath); err != nil || !strings.Contains(string(raw), "SSH Read-Only") || strings.Contains(string(raw), "SSH read-only operations") {
		t.Fatalf("legacy preset name not persisted: %v %q", err, string(raw))
	}
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "gateway.toml")
	if err := os.WriteFile(path, []byte("version = 1\ndefaults_initialized = false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	pending, err := New(storage, vault, path, "dev")
	if err != nil {
		t.Fatal(err)
	}
	defer pending.Close()
	state, err := pending.RetryPolicyDefaults(context.Background())
	if err != nil || !state.DefaultsInitialized || len(state.Policies) != 3 {
		t.Fatalf("retry: %+v %v", state, err)
	}
}

func TestSQLDefaultsDoNotWidenSavedRules(t *testing.T) {
	s, _, _ := testService(t)
	preset, err := s.DefaultPolicy(context.Background(), "sql")
	if err != nil {
		t.Fatal(err)
	}
	if !preset.Preset {
		t.Fatal("embedded default is not marked as a preset")
	}
	if _, err = s.SavePolicy(preset); err == nil || err.Error() != "PRESET_READONLY" {
		t.Fatalf("preset save: %v", err)
	}
	custom := Policy{Name: "Select only", Type: "sql", Mode: "readonly", Rules: []string{"SELECT"}}
	state, err := s.SavePolicy(custom)
	if err != nil {
		t.Fatal(err)
	}
	var saved Policy
	for _, p := range state.Policies {
		if p.Name == custom.Name {
			saved = p
		}
	}
	if saved.ID == "" || len(saved.Rules) != 1 || saved.Rules[0] != "SELECT" {
		t.Fatalf("custom SQL policy: %+v", saved)
	}
	reset, err := s.DefaultPolicy(context.Background(), "sql")
	if err != nil || len(reset.Rules) != 4 {
		t.Fatalf("reset: %+v %v", reset, err)
	}
	state, err = s.State()
	if err != nil {
		t.Fatal(err)
	}
	presetAfter, _ := policyFor(state.Policies, "sql-readonly")
	if len(presetAfter.Rules) != 4 {
		t.Fatal("preset changed")
	}
	savedAfter, _ := policyFor(state.Policies, saved.ID)
	if len(savedAfter.Rules) != 1 || savedAfter.Rules[0] != "SELECT" {
		t.Fatal("custom policy changed")
	}
}

func TestInvalidDefaultJSON(t *testing.T) {
	for _, raw := range []string{
		`{"schema_version":2,"type":"sql","mode":"readonly","rules":["SELECT"]}`,
		`{"schema_version":1,"type":"sql","mode":"readonly","rules":["DELETE"]}`,
		`{"schema_version":1,"type":"sql","mode":"readonly","rules":["SELECT"],"unexpected":true}`,
		`{"schema_version":1,"type":"sql","mode":"readonly","rules":["SELECT"]} {}`,
	} {
		if _, err := decodePolicyDefaults("sql", []byte(raw)); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if _, err := decodePolicyDefaults("ssh", []byte(`{"schema_version":1,"type":"ssh","mode":"readonly","enabled_groups":["unknown"],"allow_pipeline":true,"allow_glob":true,"allow_stderr_merge":true}`)); err == nil {
		t.Fatal("accepted unknown SSH group")
	}
}
