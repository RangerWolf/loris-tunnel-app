package gateway

import (
	"context"
	"slices"
	"testing"
)

func TestCustomReadonlyCommands(t *testing.T) {
	s, vault, _ := testService(t)
	preset, err := s.DefaultPolicy(context.Background(), "ssh")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := authorizedCommand(preset, "supervisorctl status"); err == nil {
		t.Fatal("not explicitly enabled")
	}
	// System presets are read-only and cannot be overwritten.
	if _, err := s.SavePolicy(preset); err == nil || err.Error() != "PRESET_READONLY" {
		t.Fatalf("preset save: %v", err)
	}
	custom := Policy{
		Name: "Legacy extra validators", Type: "ssh", Mode: "readonly",
		EnabledGroups:  slices.Clone(preset.EnabledGroups),
		CustomCommands: map[string][]string{"systemd": {"supervisorctl status"}},
		AllowPipeline:  true, AllowGlob: true, AllowStderrMerge: true,
	}
	state, err := s.SavePolicy(custom)
	if err != nil {
		t.Fatal(err)
	}
	var p Policy
	for _, candidate := range state.Policies {
		if candidate.Name == custom.Name {
			p = candidate
		}
	}
	if p.ID == "" || p.Preset {
		t.Fatalf("custom policy not created correctly: %+v", p)
	}
	for _, cmd := range []string{"supervisorctl status", "supervisorctl status | grep RUNNING"} {
		if _, err := authorizedCommand(p, cmd); err != nil {
			t.Fatal(err)
		}
	}
	for _, cmd := range []string{"supervisorctl restart nginx", "supervisorctl status nginx", "supervisorctl status | rm /tmp/file"} {
		if _, err := authorizedCommand(p, cmd); err == nil {
			t.Fatalf("allowed %s", cmd)
		}
	}
	p.EnabledGroups = []string{"system", "text_filter"}
	if _, err := authorizedCommand(p, "supervisorctl status"); err == nil {
		t.Fatal("disabled group accepted")
	}
	p.EnabledGroups = slices.Clone(preset.EnabledGroups)
	p.CustomCommands = map[string][]string{"systemd": {"rm /tmp/file"}}
	if _, err = s.SavePolicy(p); err == nil {
		t.Fatal("unsafe custom command saved")
	}
	reopened, err := New(s.storage, vault, s.path, s.environment)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	state, err = reopened.State()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := policyFor(state.Policies, p.ID)
	if !ok {
		t.Fatal("persisted custom policy missing")
	}
	if _, err := authorizedCommand(p, "supervisorctl status"); err != nil {
		t.Fatal("persisted custom command rejected", err)
	}
}
