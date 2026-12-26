package gateway

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func strPtr(value string) *string { return &value }
func boolPtr(value bool) *bool    { return &value }

func categoriesPtr(cats ...PolicyCategoryInput) *[]PolicyCategoryInput {
	return &cats
}

func groupsPtr(groups ...string) *[]string { return &groups }

func addResource(t *testing.T, s *Service, name, policyID string) ResourceView {
	t.Helper()
	state, err := s.SaveResource(ResourceInput{
		Resource: Resource{Name: name, Type: "ssh", TunnelID: 1, PolicyID: policyID, Username: "reader", AuthType: "password"},
		Password: "target-secret",
	})
	if err != nil {
		t.Fatalf("save resource %s: %v", name, err)
	}
	for _, r := range state.Resources {
		if r.Name == name {
			return r
		}
	}
	t.Fatalf("resource %s missing", name)
	return ResourceView{}
}

func markAllVerified(t *testing.T, s *Service) {
	t.Helper()
	cfg, err := s.storage.Load()
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.vault.Set(s.credentialKey("fingerprint"), randomSecret()); err != nil {
		t.Fatal(err)
	}
	next := s.copyData()
	for i, r := range next.Resources {
		_, _, fingerprint, err := s.resolve(cfg, r)
		if err != nil {
			t.Fatal(err)
		}
		next.Resources[i].Fingerprint = fingerprint
		next.Resources[i].SSHHostKey = "SHA256:fixture"
	}
	if err := s.save(next); err != nil {
		t.Fatal(err)
	}
}

func enableResource(t *testing.T, s *Service, id string) {
	t.Helper()
	if _, err := s.SetEnabled(id, true); err != nil {
		t.Fatalf("enable %s: %v", id, err)
	}
}

func errorCode(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		t.Fatal("expected an error")
	}
	return err.Error()
}

func TestPolicyChangeDraftCreateCopyAndBindings(t *testing.T) {
	s, vault, _ := testService(t)
	r1 := addResource(t, s, "server-a", "ssh-readonly")
	r2 := addResource(t, s, "server-b", "ssh-readonly")
	markAllVerified(t, s)
	enableResource(t, s, r1.ID)
	enableResource(t, s, r2.ID)
	beforeState, err := s.State()
	if err != nil {
		t.Fatal(err)
	}
	if !beforeState.Resources[0].Enabled || !beforeState.Resources[0].Verified {
		t.Fatal("fixture resources not enabled")
	}
	ctx1, cancel1 := context.WithCancel(context.Background())
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel1()
	defer cancel2()
	s.mu.Lock()
	s.active["req-a"] = activeRequest{r1.ID, cancel1}
	s.active["req-b"] = activeRequest{r2.ID, cancel2}
	s.mu.Unlock()

	request := PolicyChangeRequest{
		Purpose: "为 ADX 运维创建自定义策略并绑定两台服务器",
		Policies: []PolicyChangePolicy{{
			Action: "copy", Ref: "adx", CopyFrom: "ssh-readonly", Name: strPtr("ADX 运维"),
			CustomCategories: categoriesPtr(
				PolicyCategoryInput{Name: "其他", Commands: []string{"  curl ", "", "agentcore", "curl"}},
				PolicyCategoryInput{Name: "Flink 管理命令", Commands: []string{"flink"}},
			),
		}},
		Bindings: []PolicyBindingChange{
			{ResourceID: r1.ID, PolicyRef: "adx"},
			{ResourceID: r2.ID, PolicyRef: "adx"},
		},
	}
	draft, err := s.DraftPolicyChange(request)
	if err != nil {
		t.Fatal(err)
	}
	if draft.DraftID == "" || draft.ConfirmationNotice == "" || !strings.Contains(draft.ConfirmationNotice, "cannot prove user consent") {
		t.Fatalf("draft metadata: %+v", draft)
	}
	preview := draft.Preview
	if !preview.RequiresConfirmation || len(preview.Policies) != 1 || len(preview.Bindings) != 2 {
		t.Fatalf("preview shape: %+v", preview)
	}
	policyDiff := preview.Policies[0]
	if policyDiff.Action != "copy" || policyDiff.CopyFromPolicyID != "ssh-readonly" || policyDiff.PolicyName != "ADX 运维" || policyDiff.Ref != "adx" {
		t.Fatalf("policy diff: %+v", policyDiff)
	}
	newPolicy := policyDiff.ResultingPolicy
	if newPolicy.ID == "" || newPolicy.Preset || newPolicy.Mode != "readonly" || len(newPolicy.CustomCategories) != 2 {
		t.Fatalf("resulting policy: %+v", newPolicy)
	}
	if !slices.Equal(newPolicy.CustomCategories[0].Commands, []string{"curl", "agentcore"}) || newPolicy.CustomCategories[0].ID == "" || newPolicy.CustomCategories[1].ID == "" || newPolicy.CustomCategories[0].ID == newPolicy.CustomCategories[1].ID {
		t.Fatalf("normalized categories: %+v", newPolicy.CustomCategories)
	}
	if len(policyDiff.Delta.CategoriesAdded) != 2 || len(policyDiff.Delta.GroupsAdded) != 0 || len(policyDiff.Delta.GroupsRemoved) != 0 {
		t.Fatalf("copy delta: %+v", policyDiff.Delta)
	}
	if !slices.Contains(policyDiff.HighRiskCommands, "curl") || len(policyDiff.Warnings) == 0 || policyDiff.VerifiedReadonly {
		t.Fatalf("risk info: %+v", policyDiff)
	}
	if preview.Impact.AffectedResources.Count != 2 || !slices.Equal(preview.Impact.AffectedResources.Names, []string{"server-a", "server-b"}) {
		t.Fatalf("affected resources: %+v", preview.Impact.AffectedResources)
	}
	if preview.Impact.ActiveTasks != 2 || !preview.Impact.CancelActiveTasks || preview.Impact.ReverifyRequired || len(preview.Impact.Notes) == 0 {
		t.Fatalf("impact: %+v", preview.Impact)
	}
	for i, binding := range preview.Bindings {
		if !binding.Changed || binding.Disabled || binding.ReverifyRequired || binding.ToPolicyID != newPolicy.ID || binding.FromPolicyID != "ssh-readonly" || binding.ActiveTasks != 1 {
			t.Fatalf("binding %d: %+v", i, binding)
		}
	}
	for _, item := range preview.Impact.AffectedResources.Items {
		if !slices.Equal(item.Reasons, []string{"binding_changed"}) || item.Disabled || item.ReverifyRequired {
			t.Fatalf("affected item: %+v", item)
		}
	}
	// Drafting performs zero writes and does not cancel in-flight tasks.
	afterDraft, err := s.State()
	if err != nil {
		t.Fatal(err)
	}
	if len(afterDraft.Policies) != 3 || afterDraft.Resources[0].PolicyID != "ssh-readonly" || !afterDraft.Resources[0].Enabled || !afterDraft.Resources[1].Enabled {
		t.Fatalf("draft wrote state: %+v", afterDraft)
	}
	if ctx1.Err() != nil || ctx2.Err() != nil {
		t.Fatal("draft canceled active tasks")
	}
	// Declining discards the confirmation.
	if _, err := s.SubmitPolicyChange(draft.DraftID, false); errorCode(t, err) != "CONFIRMATION_REQUIRED" {
		t.Fatalf("unconfirmed submit: %v", err)
	}
	if _, err := s.SubmitPolicyChange(draft.DraftID, true); errorCode(t, err) != "CONFIRMATION_REQUIRED" {
		t.Fatalf("discarded draft submitted: %v", err)
	}
	// A fresh draft can be confirmed and applied.
	draft, err = s.DraftPolicyChange(request)
	if err != nil {
		t.Fatal(err)
	}
	newPolicy = draft.Preview.Policies[0].ResultingPolicy
	if newPolicy.ID == policyDiff.ResultingPolicy.ID {
		t.Fatal("a new draft must allocate fresh policy and category identifiers")
	}
	if draft.Preview.Policies[0].ResultingPolicy.CustomCategories[0].ID == policyDiff.ResultingPolicy.CustomCategories[0].ID {
		t.Fatal("a new draft must not reuse category identifiers")
	}
	result, err := s.SubmitPolicyChange(draft.DraftID, true)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Applied || result.AlreadyApplied {
		t.Fatalf("submit result: %+v", result)
	}
	if ctx1.Err() == nil || ctx2.Err() == nil {
		t.Fatal("in-flight tasks on affected servers were not canceled")
	}
	state, err := s.State()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Policies) != 4 {
		t.Fatalf("policy count after submit: %d", len(state.Policies))
	}
	saved, ok := policyFor(state.Policies, newPolicy.ID)
	if !ok || saved.Preset || len(saved.CustomCategories) != 2 || saved.CustomCategories[0].Name != "其他" || !slices.Equal(saved.CustomCategories[0].Commands, []string{"curl", "agentcore"}) {
		t.Fatalf("saved policy: %+v", saved)
	}
	preset, _ := policyFor(state.Policies, "ssh-readonly")
	if !preset.Preset || len(preset.EnabledGroups) != 11 || len(preset.CustomCategories) != 0 {
		t.Fatalf("preset changed: %+v", preset)
	}
	for i, resourceID := range []string{r1.ID, r2.ID} {
		r := state.Resources[i]
		if r.ID != resourceID || r.PolicyID != newPolicy.ID || !r.Enabled || !r.Verified || r.Fingerprint == "" {
			t.Fatalf("resource %s after binding change: %+v", resourceID, r)
		}
		if r.CredentialRef == "" {
			t.Fatalf("resource %s lost credential reference", resourceID)
		}
		if vault[s.credentialKey(r.CredentialRef)] != "target-secret" {
			t.Fatalf("resource %s credential changed", resourceID)
		}
	}
	// Repeated submission is idempotent and does not duplicate the policy.
	again, err := s.SubmitPolicyChange(draft.DraftID, true)
	if err != nil || !again.Applied || !again.AlreadyApplied {
		t.Fatalf("idempotent submit: %+v %v", again, err)
	}
	state, _ = s.State()
	if len(state.Policies) != 4 {
		t.Fatalf("repeat submit created duplicates: %d", len(state.Policies))
	}
	// Persistence round-trip.
	reopened, err := New(s.storage, vault, s.path, s.environment)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	persistedState, err := reopened.State()
	if err != nil {
		t.Fatal(err)
	}
	reloaded, ok := policyFor(persistedState.Policies, newPolicy.ID)
	if !ok || len(reloaded.CustomCategories) != 2 || reloaded.CustomCategories[1].Name != "Flink 管理命令" || !slices.Equal(reloaded.CustomCategories[1].Commands, []string{"flink"}) {
		t.Fatalf("persisted policy: %+v", reloaded)
	}
	if persistedState.Resources[0].PolicyID != newPolicy.ID || persistedState.Resources[1].PolicyID != newPolicy.ID {
		t.Fatalf("persisted bindings: %+v", persistedState.Resources)
	}
}

func TestPolicyChangeUpdateCategoriesSharedImpactAndRevisionConflict(t *testing.T) {
	s, _, _ := testService(t)
	custom := saveCustomPolicy(t, s, Policy{
		Name: "ADX 运维", Type: "ssh", Mode: "readonly",
		EnabledGroups: defaultReadonlyGroups(),
		CustomCategories: []CustomCategory{
			{Name: "其他", Commands: []string{"curl", "agentcore"}},
		},
		AllowPipeline: true, AllowGlob: true, AllowStderrMerge: true,
	})
	r1 := addResource(t, s, "server-a", custom.ID)
	r2 := addResource(t, s, "server-b", custom.ID)
	r3 := addResource(t, s, "server-c", "ssh-readonly")
	markAllVerified(t, s)
	enableResource(t, s, r1.ID)
	enableResource(t, s, r2.ID)
	ctx1, cancel1 := context.WithCancel(context.Background())
	defer cancel1()
	s.mu.Lock()
	s.active["req-a"] = activeRequest{r1.ID, cancel1}
	s.mu.Unlock()
	otherID := custom.CustomCategories[0].ID
	request := PolicyChangeRequest{
		Policies: []PolicyChangePolicy{{
			Action: "update", PolicyID: custom.ID,
			CustomCategories: categoriesPtr(
				PolicyCategoryInput{ID: otherID, Name: "其他命令", Commands: []string{"curl", "promtail"}},
				PolicyCategoryInput{Name: "Flink 管理命令", Commands: []string{"flink"}},
			),
		}},
	}
	draft, err := s.DraftPolicyChange(request)
	if err != nil {
		t.Fatal(err)
	}
	diff := draft.Preview.Policies[0]
	if diff.Action != "update" || diff.PolicyID != custom.ID {
		t.Fatalf("update diff: %+v", diff)
	}
	if len(diff.Delta.CategoriesUpdated) != 1 {
		t.Fatalf("updated categories: %+v", diff.Delta.CategoriesUpdated)
	}
	updated := diff.Delta.CategoriesUpdated[0]
	if updated.ID != otherID || updated.PreviousName != "其他" || updated.Name != "其他命令" || !slices.Equal(updated.CommandsAdded, []string{"promtail"}) || !slices.Equal(updated.CommandsRemoved, []string{"agentcore"}) {
		t.Fatalf("category delta: %+v", updated)
	}
	if len(diff.Delta.CategoriesAdded) != 1 || diff.Delta.CategoriesAdded[0].Name != "Flink 管理命令" {
		t.Fatalf("added categories: %+v", diff.Delta.CategoriesAdded)
	}
	if diff.ResultingPolicy.CustomCategories[0].ID != otherID || diff.ResultingPolicy.CustomCategories[1].ID == "" || diff.ResultingPolicy.CustomCategories[1].ID == otherID {
		t.Fatalf("category ids after update: %+v", diff.ResultingPolicy.CustomCategories)
	}
	if draft.Preview.Impact.AffectedResources.Count != 2 || !slices.Equal(draft.Preview.Impact.AffectedResources.Names, []string{"server-a", "server-b"}) {
		t.Fatalf("shared impact: %+v", draft.Preview.Impact.AffectedResources)
	}
	if draft.Preview.Impact.ReverifyRequired || draft.Preview.Impact.ActiveTasks != 1 || !draft.Preview.Impact.CancelActiveTasks {
		t.Fatalf("policy edit impact: %+v", draft.Preview.Impact)
	}
	// A third server is bound while the draft is awaiting confirmation.
	addResource(t, s, "server-d", custom.ID)
	if _, err := s.SubmitPolicyChange(draft.DraftID, true); errorCode(t, err) != "POLICY_CHANGED" {
		t.Fatalf("stale draft submit: %v", err)
	}
	state, err := s.State()
	if err != nil {
		t.Fatal(err)
	}
	unchanged, _ := policyFor(state.Policies, custom.ID)
	if len(unchanged.CustomCategories) != 1 || unchanged.CustomCategories[0].Name != "其他" || !slices.Equal(unchanged.CustomCategories[0].Commands, []string{"curl", "agentcore"}) {
		t.Fatalf("stale draft modified policy: %+v", unchanged)
	}
	if ctx1.Err() != nil {
		t.Fatal("stale draft canceled active task")
	}
	// Re-drafting shows all three bound servers and applies atomically.
	draft, err = s.DraftPolicyChange(request)
	if err != nil {
		t.Fatal(err)
	}
	if draft.Preview.Impact.AffectedResources.Count != 3 || !slices.Equal(draft.Preview.Impact.AffectedResources.Names, []string{"server-a", "server-b", "server-d"}) {
		t.Fatalf("re-draft affected: %+v", draft.Preview.Impact.AffectedResources)
	}
	result, err := s.SubmitPolicyChange(draft.DraftID, true)
	if err != nil || !result.Applied {
		t.Fatalf("confirmed re-draft: %+v %v", result, err)
	}
	if ctx1.Err() == nil {
		t.Fatal("policy edit did not cancel in-flight task on bound server")
	}
	state, _ = s.State()
	after, _ := policyFor(state.Policies, custom.ID)
	if len(after.CustomCategories) != 2 || after.CustomCategories[0].ID != otherID || after.CustomCategories[0].Name != "其他命令" || !slices.Equal(after.CustomCategories[0].Commands, []string{"curl", "promtail"}) {
		t.Fatalf("updated policy: %+v", after.CustomCategories)
	}
	if after.CustomCategories[1].Name != "Flink 管理命令" || !slices.Equal(after.CustomCategories[1].Commands, []string{"flink"}) {
		t.Fatalf("new category: %+v", after.CustomCategories[1])
	}
	// Policy-only edits keep connection verification and enablement.
	for _, r := range state.Resources {
		if r.Name == "server-a" || r.Name == "server-b" {
			if !r.Enabled || !r.Verified || r.PolicyID != custom.ID {
				t.Fatalf("policy edit reset connection verification: %+v", r)
			}
		}
	}
	// Other policies and presets are untouched.
	preset, _ := policyFor(state.Policies, "ssh-readonly")
	if !preset.Preset || len(preset.CustomCategories) != 0 || len(preset.EnabledGroups) != 11 {
		t.Fatalf("preset changed by custom policy update: %+v", preset)
	}
	if r3.PolicyID != "ssh-readonly" {
		t.Fatalf("unrelated resource binding changed: %+v", r3)
	}
}

func TestPolicyChangeRestrictionsAndValidation(t *testing.T) {
	s, _, _ := testService(t)
	server := addResource(t, s, "server-a", "ssh-readonly")
	db, err := s.SaveResource(ResourceInput{
		Resource: Resource{Name: "mysql-a", Type: "mysql", TunnelID: 1, PolicyID: "sql-readonly", Username: "reader"},
		Password: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	var mysql ResourceView
	for _, r := range db.Resources {
		if r.Name == "mysql-a" {
			mysql = r
		}
	}
	unrestricted := saveCustomPolicy(t, s, Policy{Name: "Manual unrestricted", Type: "ssh", Mode: "unrestricted"})
	allowlist := Policy{ID: "legacy-allowlist", Name: "Manual allowlist", Type: "ssh", Mode: "allowlist", Rules: []string{"uptime"}}
	s.mu.Lock()
	next := s.copyData()
	next.Policies = append(next.Policies, allowlist)
	legacyErr := s.save(next)
	s.mu.Unlock()
	if legacyErr != nil {
		t.Fatal(legacyErr)
	}
	sqlCustom := saveCustomPolicy(t, s, Policy{Name: "SQL custom", Type: "sql", Mode: "readonly", Rules: []string{"SELECT"}})
	custom := saveCustomPolicy(t, s, Policy{
		Name: "Custom base", Type: "ssh", Mode: "readonly",
		EnabledGroups: []string{"system"},
		CustomCategories: []CustomCategory{
			{Name: "其他", Commands: []string{"curl"}},
		},
	})
	otherID := custom.CustomCategories[0].ID
	before, _ := s.State()
	beforeCount := len(before.Policies)

	cases := []struct {
		name    string
		request PolicyChangeRequest
		code    string
	}{
		{"empty", PolicyChangeRequest{}, "INVALID_DRAFT_REQUEST"},
		{"copy unrestricted preset", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "copy", CopyFrom: "ssh-unrestricted", Name: strPtr("Copy")}}}, "UNRESTRICTED_FORBIDDEN"},
		{"copy unrestricted custom", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "copy", CopyFrom: unrestricted.ID, Name: strPtr("Copy")}}}, "UNRESTRICTED_FORBIDDEN"},
		{"copy allowlist custom", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "copy", CopyFrom: allowlist.ID, Name: strPtr("Copy")}}}, "POLICY_MODE_UNSUPPORTED"},
		{"copy sql preset", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "copy", CopyFrom: "sql-readonly", Name: strPtr("Copy")}}}, "POLICY_TYPE_UNSUPPORTED"},
		{"copy with unrestricted mode", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "copy", CopyFrom: "ssh-readonly", Name: strPtr("Copy"), Mode: strPtr("unrestricted")}}}, "UNRESTRICTED_FORBIDDEN"},
		{"update preset", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "update", PolicyID: "ssh-readonly", Name: strPtr("Renamed")}}}, "PRESET_READONLY"},
		{"update sql preset", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "update", PolicyID: "sql-readonly", Name: strPtr("Renamed")}}}, "PRESET_READONLY"},
		{"rename unrestricted", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "update", PolicyID: unrestricted.ID, Name: strPtr("Renamed")}}}, "UNRESTRICTED_FORBIDDEN"},
		{"update allowlist", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "update", PolicyID: allowlist.ID, Name: strPtr("Renamed")}}}, "POLICY_MODE_UNSUPPORTED"},
		{"update sql custom", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "update", PolicyID: sqlCustom.ID, Name: strPtr("Renamed")}}}, "POLICY_TYPE_UNSUPPORTED"},
		{"switch mode unrestricted", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "update", PolicyID: custom.ID, Mode: strPtr("unrestricted")}}}, "UNRESTRICTED_FORBIDDEN"},
		{"bind unrestricted", PolicyChangeRequest{Bindings: []PolicyBindingChange{{ResourceID: server.ID, PolicyID: unrestricted.ID}}}, "UNRESTRICTED_FORBIDDEN"},
		{"bind sql policy to server", PolicyChangeRequest{Bindings: []PolicyBindingChange{{ResourceID: server.ID, PolicyID: "sql-readonly"}}}, "POLICY_TYPE_UNSUPPORTED"},
		{"bind ssh policy to database", PolicyChangeRequest{Bindings: []PolicyBindingChange{{ResourceID: mysql.ID, PolicyID: custom.ID}}}, "RESOURCE_TYPE_UNSUPPORTED"},
		{"missing name", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "create"}}}, "POLICY_NAME_REQUIRED"},
		{"duplicate name", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "create", Name: strPtr("Custom base")}}}, "POLICY_NAME_EXISTS"},
		{"invalid command", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "create", Name: strPtr("Bad"), CustomCategories: categoriesPtr(PolicyCategoryInput{Name: "其他", Commands: []string{"curl -s"}})}}}, "INVALID_COMMAND_NAME"},
		{"empty category", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "create", Name: strPtr("Bad"), CustomCategories: categoriesPtr(PolicyCategoryInput{Name: "其他", Commands: []string{" ", ""}})}}}, "EMPTY_CATEGORY"},
		{"duplicate category", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "create", Name: strPtr("Bad"), CustomCategories: categoriesPtr(PolicyCategoryInput{Name: "Other", Commands: []string{"curl"}}, PolicyCategoryInput{Name: "other", Commands: []string{"flink"}})}}}, "DUPLICATE_CATEGORY_NAME"},
		{"unknown category id", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "update", PolicyID: custom.ID, CustomCategories: categoriesPtr(PolicyCategoryInput{ID: "missing-id", Name: "Other", Commands: []string{"curl"}})}}}, "CATEGORY_NOT_FOUND"},
		{"duplicate category id", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "update", PolicyID: custom.ID, CustomCategories: categoriesPtr(PolicyCategoryInput{ID: otherID, Name: "A", Commands: []string{"curl"}}, PolicyCategoryInput{ID: otherID, Name: "B", Commands: []string{"flink"}})}}}, "DUPLICATE_CATEGORY_ID"},
		{"unknown update policy", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "update", PolicyID: "missing", Name: strPtr("X")}}}, "POLICY_NOT_FOUND"},
		{"noop binding", PolicyChangeRequest{Bindings: []PolicyBindingChange{{ResourceID: server.ID, PolicyID: "ssh-readonly"}}}, "NO_CHANGES"},
		{"unknown ref", PolicyChangeRequest{Bindings: []PolicyBindingChange{{ResourceID: server.ID, PolicyRef: "missing"}}}, "POLICY_NOT_FOUND"},
		{"duplicate binding", PolicyChangeRequest{Bindings: []PolicyBindingChange{{ResourceID: server.ID, PolicyID: "ssh-readonly"}, {ResourceID: server.ID, PolicyID: custom.ID}}}, "INVALID_DRAFT_REQUEST"},
		{"unknown action", PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "delete", PolicyID: custom.ID}}}, "INVALID_DRAFT_REQUEST"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.DraftPolicyChange(tc.request)
			if got := errorCode(t, err); got != tc.code {
				t.Fatalf("got %q, want %q", got, tc.code)
			}
		})
	}
	after, _ := s.State()
	if len(after.Policies) != beforeCount {
		t.Fatalf("rejected drafts wrote policies: %d -> %d", beforeCount, len(after.Policies))
	}
	if after.Resources[0].PolicyID != "ssh-readonly" || after.Resources[1].PolicyID != "sql-readonly" {
		t.Fatalf("rejected drafts wrote bindings: %+v", after.Resources)
	}
}

func TestPolicyChangeExpirySupersedeDiscardAndSaveFailure(t *testing.T) {
	s, _, _ := testService(t)
	custom := saveCustomPolicy(t, s, Policy{
		Name: "ADX 运维", Type: "ssh", Mode: "readonly",
		EnabledGroups: []string{"system"},
	})
	updateReq := func(name string) PolicyChangeRequest {
		return PolicyChangeRequest{Policies: []PolicyChangePolicy{{Action: "update", PolicyID: custom.ID, Name: strPtr(name)}}}
	}
	// New draft supersedes old confirmation.
	first, err := s.DraftPolicyChange(updateReq("ADX 运维 v2"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.DraftPolicyChange(updateReq("ADX 运维 v3"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SubmitPolicyChange(first.DraftID, true); errorCode(t, err) != "DRAFT_SUPERSEDED" {
		t.Fatalf("superseded draft: %v", err)
	}
	state, _ := s.State()
	if p, _ := policyFor(state.Policies, custom.ID); p.Name != "ADX 运维" {
		t.Fatalf("superseded draft applied: %q", p.Name)
	}
	discarded, err := s.DiscardPolicyChange(second.DraftID)
	if err != nil || discarded["discarded"] != true {
		t.Fatalf("discard: %+v %v", discarded, err)
	}
	if _, err := s.SubmitPolicyChange(second.DraftID, true); errorCode(t, err) != "DRAFT_DISCARDED" {
		t.Fatalf("discarded draft submitted: %v", err)
	}
	if _, err := s.DiscardPolicyChange("missing"); errorCode(t, err) != "DRAFT_NOT_FOUND" {
		t.Fatalf("discard missing: %v", err)
	}
	// Expired drafts cannot be submitted.
	expiring, err := s.DraftPolicyChange(updateReq("ADX 运维 expired"))
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.policyDrafts[expiring.DraftID].expires = time.Now().Add(-time.Second)
	s.mu.Unlock()
	if _, err := s.SubmitPolicyChange(expiring.DraftID, true); errorCode(t, err) != "DRAFT_EXPIRED" {
		t.Fatalf("expired draft: %v", err)
	}
	// A failed save leaves no partial change and the draft remains retryable.
	failing, err := s.DraftPolicyChange(updateReq("ADX 运维 v4"))
	if err != nil {
		t.Fatal(err)
	}
	originalPath := s.path
	s.path = filepath.Join(originalPath, "cannot-write")
	if _, err := s.SubmitPolicyChange(failing.DraftID, true); errorCode(t, err) != "SAVE_FAILED" {
		t.Fatalf("save failure: %v", err)
	}
	s.path = originalPath
	state, err = s.State()
	if err != nil {
		t.Fatal(err)
	}
	if p, _ := policyFor(state.Policies, custom.ID); p.Name != "ADX 运维" {
		t.Fatalf("failed save partially applied: %q", p.Name)
	}
	retry, err := s.SubmitPolicyChange(failing.DraftID, true)
	if err != nil || !retry.Applied || retry.AlreadyApplied {
		t.Fatalf("retry after save failure: %+v %v", retry, err)
	}
	state, _ = s.State()
	if p, _ := policyFor(state.Policies, custom.ID); p.Name != "ADX 运维 v4" {
		t.Fatalf("retry not applied: %q", p.Name)
	}
}

func toolResultJSON(t *testing.T, result *mcp.CallToolResult) map[string]any {
	t.Helper()
	if len(result.Content) == 0 {
		t.Fatal("tool result has no content")
	}
	text, ok := result.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("unexpected content type %T", result.Content[0])
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(text.Text), &out); err != nil {
		t.Fatalf("decode tool result %q: %v", text.Text, err)
	}
	return out
}

func TestMCPPolicyToolsAndConfirmationFlow(t *testing.T) {
	s, vault, _ := testService(t)
	r1 := addResource(t, s, "server-a", "ssh-readonly")
	r2 := addResource(t, s, "server-b", "ssh-readonly")
	markAllVerified(t, s)
	enableResource(t, s, r1.ID)
	enableResource(t, s, r2.ID)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	if state, err := s.ConfigureMCP(MCPSettings{Enabled: true, Port: port}); err != nil || !state.Running {
		t.Fatalf("start MCP: %v", err)
	}
	token := vault[mcpTokenKey]
	address := "127.0.0.1:" + strconv.Itoa(port)
	endpoint := "http://" + address + "/mcp"
	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: tokenTransport{token}}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]string{}
	for _, tool := range tools.Tools {
		byName[tool.Name] = tool.Description
	}
	for _, name := range []string{"list_resources", "get_resource", "create_ssh_connection", "execute_ssh", "list_databases", "list_tables", "describe_table", "execute_query", "list_policies", "get_policy", "preflight_ssh", "draft_policy_change", "submit_policy_change", "discard_policy_change"} {
		if _, ok := byName[name]; !ok {
			t.Fatalf("missing tool %s", name)
		}
	}
	for _, name := range []string{"draft_policy_change", "submit_policy_change"} {
		desc := strings.ToLower(byName[name])
		if !strings.Contains(desc, "confirm") || !strings.Contains(desc, "token") {
			t.Fatalf("%s description missing confirmation caveat: %s", name, desc)
		}
	}
	call := func(name string, args any) map[string]any {
		t.Helper()
		params := &mcp.CallToolParams{Name: name}
		if args != nil {
			params.Arguments = args
		}
		result, err := session.CallTool(ctx, params)
		if err != nil {
			t.Fatalf("call %s: %v", name, err)
		}
		if result.IsError {
			t.Fatalf("call %s failed: %+v", name, toolResultJSON(t, result))
		}
		return toolResultJSON(t, result)
	}
	callError := func(name string, args any) map[string]any {
		t.Helper()
		result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("call %s: %v", name, err)
		}
		if !result.IsError {
			t.Fatalf("call %s unexpectedly succeeded: %+v", name, toolResultJSON(t, result))
		}
		return toolResultJSON(t, result)
	}

	listed := call("list_policies", nil)
	policies, _ := listed["policies"].([]any)
	if len(policies) != 3 {
		t.Fatalf("policies: %+v", listed)
	}
	firstPolicy, _ := policies[0].(map[string]any)
	if firstPolicy["preset"] != true || firstPolicy["id"] != "ssh-readonly" {
		t.Fatalf("preset summary: %+v", firstPolicy)
	}
	resources, _ := listed["resources"].([]any)
	if len(resources) != 2 {
		t.Fatalf("resource summaries: %+v", listed["resources"])
	}
	for _, raw := range resources {
		resource := raw.(map[string]any)
		for _, forbidden := range []string{"username", "password", "keyPath", "credentialRef", "targetHost", "jumperIds"} {
			if _, ok := resource[forbidden]; ok {
				t.Fatalf("resource summary leaked %s: %+v", forbidden, resource)
			}
		}
	}
	detail := call("get_policy", map[string]any{"policy_id": "ssh-readonly"})
	if detail["verifiedReadonly"] != true || detail["preset"] != true {
		t.Fatalf("preset detail: %+v", detail)
	}
	if groups, _ := detail["readonlyGroups"].([]any); len(groups) != 13 {
		t.Fatalf("readonly groups: %+v", detail["readonlyGroups"])
	}
	if bound, _ := detail["boundResources"].([]any); len(bound) != 2 {
		t.Fatalf("bound resources: %+v", detail["boundResources"])
	}
	preflight := call("preflight_ssh", map[string]any{"resource_id": r1.ID, "command": "uptime"})
	decision := preflight["decision"].(map[string]any)
	if decision["allowed"] != true || decision["verifiedReadonly"] != true {
		t.Fatalf("preflight allowed: %+v", preflight)
	}
	source := decision["source"].(map[string]any)
	if source["type"] != "preset" || source["groupId"] != "system" {
		t.Fatalf("preflight source: %+v", source)
	}
	preflightDenied := call("preflight_ssh", map[string]any{"resource_id": r1.ID, "command": "curl http://localhost"})
	deniedDecision := preflightDenied["decision"].(map[string]any)
	if deniedDecision["allowed"] != false || deniedDecision["code"] != "COMMAND_NOT_AUTHORIZED" {
		t.Fatalf("preflight denied: %+v", preflightDenied)
	}
	// execute_ssh denial carries the structured decision before any SSH dial.
	executeDenied := callError("execute_ssh", map[string]any{"resource_id": r2.ID, "command": "curl http://localhost"})
	if executeDenied["code"] != "POLICY_DENIED" {
		t.Fatalf("execute denial: %+v", executeDenied)
	}
	denial, _ := executeDenied["denial"].(map[string]any)
	if denial["allowed"] != false || denial["code"] != "COMMAND_NOT_AUTHORIZED" || denial["policyPreset"] != true {
		t.Fatalf("execute denial detail: %+v", executeDenied)
	}
	// Draft and confirm a policy copy with categories and binding.
	draftArgs := map[string]any{
		"purpose": "ADX 运维策略与绑定",
		"policies": []any{map[string]any{
			"action": "copy", "ref": "adx", "copy_from": "ssh-readonly", "name": "ADX 运维",
			"custom_categories": []any{
				map[string]any{"name": "其他", "commands": []any{"curl", "agentcore"}},
				map[string]any{"name": "Flink 管理命令", "commands": []any{"flink"}},
			},
		}},
		"bindings": []any{map[string]any{"resource_id": r1.ID, "policy_ref": "adx"}},
	}
	draft := call("draft_policy_change", draftArgs)
	draftID, _ := draft["draftId"].(string)
	if draftID == "" {
		t.Fatalf("draft: %+v", draft)
	}
	preview := draft["preview"].(map[string]any)
	if preview["requiresConfirmation"] != true {
		t.Fatalf("preview: %+v", preview)
	}
	impact := preview["impact"].(map[string]any)
	affected := impact["affectedResources"].(map[string]any)
	if affected["count"].(float64) != 1 || len(affected["names"].([]any)) != 1 || affected["names"].([]any)[0] != "server-a" {
		t.Fatalf("affected: %+v", affected)
	}
	// Draft performs zero writes.
	if count := len(call("list_policies", nil)["policies"].([]any)); count != 3 {
		t.Fatalf("draft wrote policies: %d", count)
	}
	unconfirmed := callError("submit_policy_change", map[string]any{"draft_id": draftID, "confirmed": false})
	if unconfirmed["code"] != "CONFIRMATION_REQUIRED" {
		t.Fatalf("unconfirmed submit: %+v", unconfirmed)
	}
	if count := len(call("list_policies", nil)["policies"].([]any)); count != 3 {
		t.Fatalf("unconfirmed submit wrote policies: %d", count)
	}
	draft = call("draft_policy_change", draftArgs)
	draftID = draft["draftId"].(string)
	submitted := call("submit_policy_change", map[string]any{"draft_id": draftID, "confirmed": true})
	if submitted["applied"] != true || submitted["alreadyApplied"] == true {
		t.Fatalf("submit: %+v", submitted)
	}
	listed = call("list_policies", nil)
	policies = listed["policies"].([]any)
	if len(policies) != 4 {
		t.Fatalf("policies after submit: %d", len(policies))
	}
	var created map[string]any
	for _, raw := range policies {
		p := raw.(map[string]any)
		if p["name"] == "ADX 运维" {
			created = p
		}
	}
	if created == nil || created["preset"] == true || created["verifiedReadonly"] != false {
		t.Fatalf("created policy: %+v", created)
	}
	createdID := created["id"].(string)
	cats, _ := created["customCategories"].([]any)
	if len(cats) != 2 || cats[0].(map[string]any)["name"] != "其他" {
		t.Fatalf("created categories: %+v", created["customCategories"])
	}
	newDetail := call("get_policy", map[string]any{"policy_id": createdID})
	if len(newDetail["boundResources"].([]any)) != 1 {
		t.Fatalf("new policy bindings: %+v", newDetail["boundResources"])
	}
	// Repeat submission is idempotent.
	again := call("submit_policy_change", map[string]any{"draft_id": draftID, "confirmed": true})
	if again["applied"] != true || again["alreadyApplied"] != true {
		t.Fatalf("repeat submit: %+v", again)
	}
	if count := len(call("list_policies", nil)["policies"].([]any)); count != 4 {
		t.Fatalf("repeat submit duplicated policy: %d", count)
	}
	// Preset protection and unrestricted protection through MCP.
	presetErr := callError("draft_policy_change", map[string]any{"policies": []any{map[string]any{"action": "update", "policy_id": "ssh-readonly", "name": "Renamed"}}})
	if presetErr["code"] != "PRESET_READONLY" {
		t.Fatalf("preset update via MCP: %+v", presetErr)
	}
	unrestrictedErr := callError("draft_policy_change", map[string]any{"policies": []any{map[string]any{"action": "copy", "copy_from": "ssh-unrestricted", "name": "Bad copy"}}})
	if unrestrictedErr["code"] != "UNRESTRICTED_FORBIDDEN" {
		t.Fatalf("unrestricted copy via MCP: %+v", unrestrictedErr)
	}
	discardErr := callError("discard_policy_change", map[string]any{"draft_id": "missing"})
	if discardErr["code"] != "DRAFT_NOT_FOUND" {
		t.Fatalf("discard missing: %+v", discardErr)
	}
	if len(s.active) != 0 {
		t.Fatal("policy tools must not start SSH operations")
	}
}
