package gateway

import (
	"slices"
	"strings"
	"testing"
)

func saveCustomPolicy(t *testing.T, s *Service, p Policy) Policy {
	t.Helper()
	state, err := s.SavePolicy(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range state.Policies {
		if candidate.Name == p.Name {
			return candidate
		}
	}
	t.Fatalf("saved policy %q not found", p.Name)
	return Policy{}
}

func TestCustomCategoryAuthorization(t *testing.T) {
	s, _, _ := testService(t)
	policy := saveCustomPolicy(t, s, Policy{
		Name: "ADX 运维", Type: "ssh", Mode: "readonly",
		EnabledGroups: []string{"system", "text_filter"},
		CustomCategories: []CustomCategory{
			{Name: "其他", Commands: []string{"curl", "agentcore"}},
			{Name: "Flink 管理命令", Commands: []string{"flink"}},
		},
		AllowPipeline: true,
	})
	if policy.Preset || policy.VerifiedReadonly() {
		t.Fatalf("custom policy marked as verified readonly: %+v", policy)
	}
	decision := evaluatePolicyCommand(policy, "curl -fsS http://127.0.0.1:8080/health")
	if !decision.Allowed || decision.Source == nil || decision.Source.Type != "custom" || decision.Source.CategoryName != "其他" || decision.Source.Command != "curl" {
		t.Fatalf("custom curl decision: %+v", decision)
	}
	if !decision.CustomAuthorized || decision.VerifiedReadonly || decision.PolicyPreset {
		t.Fatalf("custom flags: %+v", decision)
	}
	if !decision.Risk.HighRisk || decision.Risk.Level != "high" {
		t.Fatalf("curl should be high risk: %+v", decision.Risk)
	}
	if !strings.Contains(decision.PolicyRisk, "not verified read-only") {
		t.Fatalf("policy risk missing: %q", decision.PolicyRisk)
	}
	if len(decision.Stages) != 1 || !strings.Contains(decision.Stages[0].Parameters, "without parameter validation") {
		t.Fatalf("parameter scope missing: %+v", decision.Stages)
	}
	built, err := authorizedCommand(policy, "flink run -m yarn-cluster app.jar")
	if err != nil || !strings.Contains(built, "'flink'") || !strings.Contains(built, "'run'") {
		t.Fatalf("flink: %q %v", built, err)
	}
	// Preset group command still works alongside custom categories.
	presetDecision := evaluatePolicyCommand(policy, "uptime")
	if !presetDecision.Allowed || presetDecision.Source == nil || presetDecision.Source.Type != "preset" || presetDecision.Source.GroupID != "system" {
		t.Fatalf("preset group decision: %+v", presetDecision)
	}
	if presetDecision.Risk.Level != "readonly" || presetDecision.Risk.HighRisk {
		t.Fatalf("preset stage risk: %+v", presetDecision.Risk)
	}
	// Mixed pipeline reports both stages and keeps the higher risk summary.
	decision = evaluatePolicyCommand(policy, "curl -fsS http://127.0.0.1:8080/health | grep -i ok")
	if !decision.Allowed || len(decision.Stages) != 2 || decision.Stages[0].Source.Type != "custom" || decision.Stages[1].Source.Type != "preset" || !decision.CustomAuthorized || decision.Source.Type != "custom" {
		t.Fatalf("mixed pipeline decision: %+v", decision)
	}
	// Unknown commands and disallowed parameters still fail with reasons.
	decision = evaluatePolicyCommand(policy, "hdfs dfs -ls /")
	if decision.Allowed || decision.Code != "COMMAND_NOT_AUTHORIZED" || decision.Reason == "" {
		t.Fatalf("unknown command decision: %+v", decision)
	}
	decision = evaluatePolicyCommand(policy, "curl $(id)")
	if decision.Allowed || decision.Code != "INVALID_ARGUMENT" {
		t.Fatalf("command substitution decision: %+v", decision)
	}
	decision = evaluatePolicyCommand(policy, "ps -ef")
	if decision.Allowed || decision.Code != "GROUP_DISABLED" || decision.Stages[len(decision.Stages)-1].Source.GroupID != "process" {
		t.Fatalf("disabled group decision: %+v", decision)
	}
	decision = evaluatePolicyCommand(policy, "df -h /tmp; uptime")
	if decision.Allowed || decision.Code != "INVALID_COMMAND" {
		t.Fatalf("chained command decision: %+v", decision)
	}
	// Disabling the pipeline switch blocks the custom stage composition.
	policy.AllowPipeline = false
	if decision := evaluatePolicyCommand(policy, "curl http://localhost | grep ok"); decision.Allowed || decision.Code != "PIPELINE_NOT_ALLOWED" {
		t.Fatalf("pipeline switch decision: %+v", decision)
	}
}

func TestCustomCategoryPrecedenceAndHighRisk(t *testing.T) {
	s, _, _ := testService(t)
	policy := saveCustomPolicy(t, s, Policy{
		Name: "Custom precedence", Type: "ssh", Mode: "readonly",
		EnabledGroups: []string{"system"},
		CustomCategories: []CustomCategory{
			{Name: "Overrides", Commands: []string{"tail", "bash", "sudo", "flink"}},
		},
		AllowPipeline: true,
	})
	// Explicit custom authorization wins for the same command name.
	decision := evaluatePolicyCommand(policy, "tail /etc/shadow")
	if !decision.Allowed || decision.Source == nil || decision.Source.Type != "custom" || decision.Source.CategoryName != "Overrides" {
		t.Fatalf("custom override decision: %+v", decision)
	}
	if decision.Risk.HighRisk {
		t.Fatalf("tail should not be flagged high risk: %+v", decision.Risk)
	}
	// Generic interpreters and privilege tools are allowed by name and flagged as high risk.
	for _, command := range []string{"bash -c 'rm -rf /tmp/example'", "sudo rm -rf /tmp/example"} {
		decision := evaluatePolicyCommand(policy, command)
		if !decision.Allowed || decision.Source == nil || decision.Source.Type != "custom" {
			t.Fatalf("%s: %+v", command, decision)
		}
		if !decision.Risk.HighRisk || decision.Risk.Level != "high" {
			t.Fatalf("%s risk: %+v", command, decision.Risk)
		}
	}
	// A normal business CLI is custom-authorized with a generic name-based risk note.
	business := evaluatePolicyCommand(policy, "flink run app.jar")
	if !business.Allowed || business.Risk.Level != "custom" || business.Risk.HighRisk {
		t.Fatalf("flink decision: %+v", business)
	}
	// Restricted preset sudo is unaffected when sudo is not custom-authorized.
	presetPolicy := readonlyPolicy()
	presetPolicy.EnabledGroups = append(presetPolicy.EnabledGroups, "sudo_dmesg")
	if decision := evaluatePolicyCommand(presetPolicy, "sudo -n dmesg -T | grep -i error"); !decision.Allowed || decision.Source.Type != "preset" || decision.Stages[0].Source.GroupID != "sudo_dmesg" {
		t.Fatalf("preset sudo decision: %+v", decision)
	}
	if decision := evaluatePolicyCommand(presetPolicy, "sudo -n dmesg -C"); decision.Allowed || decision.Code != "PARAMETERS_NOT_ALLOWED" {
		t.Fatalf("preset sudo denial: %+v", decision)
	}
	// Custom authorization for sudo is not restricted to the sudo_dmesg group.
	customSudo := saveCustomPolicy(t, s, Policy{
		Name: "Custom sudo", Type: "ssh", Mode: "readonly",
		CustomCategories: []CustomCategory{{Name: "Admin", Commands: []string{"sudo"}}},
	})
	if decision := evaluatePolicyCommand(customSudo, "sudo -n dmesg -C"); !decision.Allowed || decision.Source.Type != "custom" || !decision.Risk.HighRisk {
		t.Fatalf("custom sudo decision: %+v", decision)
	}
}

func TestCustomCategoryRemovalRevokesAccess(t *testing.T) {
	s, _, _ := testService(t)
	policy := saveCustomPolicy(t, s, Policy{
		Name: "Removable", Type: "ssh", Mode: "readonly",
		EnabledGroups:    []string{"system"},
		CustomCategories: []CustomCategory{{Name: "其他", Commands: []string{"curl", "agentcore"}}},
	})
	if decision := evaluatePolicyCommand(policy, "agentcore status"); !decision.Allowed {
		t.Fatalf("agentcore denied before removal: %+v", decision)
	}
	policy.CustomCategories = nil
	state, err := s.SavePolicy(policy)
	if err != nil {
		t.Fatal(err)
	}
	saved, _ := policyFor(state.Policies, policy.ID)
	if decision := evaluatePolicyCommand(saved, "agentcore status"); decision.Allowed || decision.Code != "COMMAND_NOT_AUTHORIZED" {
		t.Fatalf("agentcore still allowed after removal: %+v", decision)
	}
	if decision := evaluatePolicyCommand(saved, "curl http://localhost"); decision.Allowed {
		t.Fatalf("curl still allowed after removal: %+v", decision)
	}
	// Custom policy without custom categories is still not a verified preset.
	if decision := evaluatePolicyCommand(saved, "uptime"); !decision.Allowed || decision.VerifiedReadonly || decision.PolicyPreset {
		t.Fatalf("custom policy without categories decision: %+v", decision)
	}
}

func TestPolicyDecisionModesAndPreflight(t *testing.T) {
	s, _, input := testService(t)
	state, err := s.SaveResource(input)
	if err != nil {
		t.Fatal(err)
	}
	resource := state.Resources[0]
	// Preflight evaluates the policy without connecting to the server.
	preflight, err := s.PreflightSSH(PreflightInput{ResourceID: resource.ID, Command: "uptime"})
	if err != nil {
		t.Fatal(err)
	}
	if !preflight.Decision.Allowed || !preflight.Decision.VerifiedReadonly || !preflight.Decision.PolicyPreset || preflight.Decision.Source.GroupID != "system" {
		t.Fatalf("preset preflight: %+v", preflight.Decision)
	}
	if preflight.Resource == nil || preflight.Resource.Ready || preflight.Resource.Problem != "connection verification required" {
		t.Fatalf("resource readiness: %+v", preflight.Resource)
	}
	denied, err := s.PreflightSSH(PreflightInput{ResourceID: resource.ID, Command: "curl http://localhost"})
	if err != nil {
		t.Fatal(err)
	}
	if denied.Decision.Allowed || denied.Decision.Code != "COMMAND_NOT_AUTHORIZED" {
		t.Fatalf("preset curl preflight: %+v", denied.Decision)
	}
	// Preflight and execution share the exact same judgment.
	for _, command := range []string{"uptime", "df -h /", "ps aux | grep java", "curl http://localhost", "df -h && uptime"} {
		preflight, err := s.PreflightSSH(PreflightInput{ResourceID: resource.ID, Command: command})
		if err != nil {
			t.Fatal(err)
		}
		_, execErr := authorizedCommand(mustPolicy(t, s, resource.PolicyID), command)
		if preflight.Decision.Allowed != (execErr == nil) {
			t.Fatalf("preflight/execution mismatch for %q: allowed=%v err=%v", command, preflight.Decision.Allowed, execErr)
		}
		if execErr != nil {
			var denied *PolicyDeniedError
			if !asPolicyDenied(execErr, &denied) || denied.Decision.Code != preflight.Decision.Code {
				t.Fatalf("denial code mismatch for %q: %v vs %+v", command, execErr, preflight.Decision)
			}
		}
	}
	// Policy-only preflight works for policies not bound to a resource.
	byPolicy, err := s.PreflightSSH(PreflightInput{PolicyID: "ssh-unrestricted", Command: "rm -rf /tmp/example"})
	if err != nil {
		t.Fatal(err)
	}
	if !byPolicy.Decision.Allowed || byPolicy.Decision.Source.Type != "unrestricted" || !byPolicy.Decision.Risk.HighRisk || byPolicy.Decision.VerifiedReadonly {
		t.Fatalf("unrestricted preflight: %+v", byPolicy.Decision)
	}
	allow := Policy{Type: "ssh", Mode: "allowlist", Rules: []string{"df -h", "uptime"}}
	if decision := evaluatePolicyCommand(allow, "df  '-h'"); !decision.Allowed || decision.Source.Type != "allowlist" || decision.VerifiedReadonly {
		t.Fatalf("allowlist decision: %+v", decision)
	}
	if decision := evaluatePolicyCommand(allow, "df -h /"); decision.Allowed || decision.Code != "COMMAND_NOT_AUTHORIZED" {
		t.Fatalf("allowlist denial: %+v", decision)
	}
	if decision := evaluatePolicyCommand(Policy{Type: "ssh", Mode: "bogus"}, "uptime"); decision.Allowed || decision.Code != "POLICY_INVALID" {
		t.Fatalf("invalid mode decision: %+v", decision)
	}
	if len(s.active) != 0 {
		t.Fatal("preflight must not start remote operations")
	}
}

func (p Policy) VerifiedReadonly() bool {
	verified, _ := policyRiskInfo(p)
	return verified
}

func mustPolicy(t *testing.T, s *Service, id string) Policy {
	t.Helper()
	state, err := s.State()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := policyFor(state.Policies, id)
	if !ok {
		t.Fatalf("policy %s missing", id)
	}
	return p
}

func asPolicyDenied(err error, target **PolicyDeniedError) bool {
	denied, ok := err.(*PolicyDeniedError)
	if ok {
		*target = denied
	}
	return ok
}

func TestReadonlyPolicyRiskForCustomCategories(t *testing.T) {
	preset := readonlyPolicy()
	preset.ID = "ssh-readonly"
	if verified, _ := policyRiskInfo(preset); !verified {
		t.Fatal("preset should be verified read-only")
	}
	custom := readonlyPolicy()
	custom.ID = "custom-id"
	custom.CustomCategories = []CustomCategory{{ID: "c1", Name: "其他", Commands: []string{"flink"}}}
	if verified, msg := policyRiskInfo(custom); verified || !strings.Contains(msg, "command-name") {
		t.Fatalf("custom risk: %v %q", verified, msg)
	}
	custom.CustomCategories = nil
	if verified, msg := policyRiskInfo(custom); verified || !strings.Contains(msg, "not a system preset") {
		t.Fatalf("custom without categories risk: %v %q", verified, msg)
	}
	// Legacy preset mode allowlist is not a verified read-only policy.
	legacy := Policy{ID: "ssh-readonly", Type: "ssh", Mode: "allowlist", Rules: []string{"uptime"}}
	if verified, _ := policyRiskInfo(legacy); verified {
		t.Fatal("allowlist preset marked verified readonly")
	}
}

func TestCommandAllowlistModeRejectedForNewPolicies(t *testing.T) {
	s, _, _ := testService(t)
	if _, err := s.SavePolicy(Policy{Name: "New allowlist", Type: "ssh", Mode: "allowlist", Rules: []string{"uptime"}}); errorCode(t, err) != "POLICY_MODE_UNSUPPORTED" {
		t.Fatalf("new SSH allowlist: %v", err)
	}
	if _, err := s.SavePolicy(Policy{Name: "New SQL allowlist", Type: "sql", Mode: "allowlist", Rules: []string{"SELECT"}}); errorCode(t, err) != "POLICY_MODE_UNSUPPORTED" {
		t.Fatalf("new SQL allowlist: %v", err)
	}
	custom := saveCustomPolicy(t, s, Policy{Name: "Readonly custom", Type: "ssh", Mode: "readonly", EnabledGroups: []string{"system"}})
	custom.Mode = "allowlist"
	custom.Rules = []string{"uptime"}
	if _, err := s.SavePolicy(custom); errorCode(t, err) != "POLICY_MODE_UNSUPPORTED" {
		t.Fatalf("switch to allowlist: %v", err)
	}
	// Legacy allowlist policies remain loadable, executable and editable.
	legacy := Policy{ID: "legacy-allowlist", Name: "Legacy allowlist", Type: "ssh", Mode: "allowlist", Rules: []string{"uptime"}}
	s.mu.Lock()
	next := s.copyData()
	next.Policies = append(next.Policies, legacy)
	saveErr := s.save(next)
	s.mu.Unlock()
	if saveErr != nil {
		t.Fatal(saveErr)
	}
	decision := evaluatePolicyCommand(mustPolicy(t, s, legacy.ID), "uptime")
	if !decision.Allowed || decision.Source.Type != "allowlist" {
		t.Fatalf("legacy allowlist execution: %+v", decision)
	}
	legacy.Name = "Legacy allowlist renamed"
	state, err := s.SavePolicy(legacy)
	if err != nil {
		t.Fatalf("edit legacy allowlist: %v", err)
	}
	if saved, ok := policyFor(state.Policies, legacy.ID); !ok || saved.Mode != "allowlist" || !slices.Equal(saved.Rules, []string{"uptime"}) {
		t.Fatalf("legacy allowlist not preserved: %+v", saved)
	}
	if _, err := s.DeletePolicy(legacy.ID); err != nil {
		t.Fatalf("delete legacy allowlist: %v", err)
	}
}
