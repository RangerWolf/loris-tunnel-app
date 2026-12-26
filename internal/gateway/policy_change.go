package gateway

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/google/uuid"
	"loris-tunnel/internal/conf"
)

const (
	policyDraftTTL = 10 * time.Minute

	policyConfirmationNotice = "The gateway trusts the Agent to ask the user before submitting. The Bearer token only identifies the token holder and cannot prove user consent. Show the policy diff, risk warnings, affected server count and full names, and binding changes to the user, obtain explicit confirmation, then call submit_policy_change with confirmed=true. If the user rejects or changes the proposal, discard this draft and create a new draft."
)

// PolicyCategoryInput is the Agent-facing representation of a custom category.
// Commands must contain one command name per item; blank entries are ignored and
// duplicates are removed.
type PolicyCategoryInput struct {
	ID       string   `json:"id,omitempty"`
	Name     string   `json:"name"`
	Commands []string `json:"commands"`
}

// PolicyChangePolicy describes one policy create, copy, or update operation.
// Omitted pointer fields keep the source policy value (for copy/update) or the
// default read-only SSH preset value (for create).
type PolicyChangePolicy struct {
	Action           string                 `json:"action"`
	Ref              string                 `json:"ref,omitempty"`
	PolicyID         string                 `json:"policy_id,omitempty"`
	CopyFrom         string                 `json:"copy_from,omitempty"`
	Name             *string                `json:"name,omitempty"`
	Mode             *string                `json:"mode,omitempty"`
	EnabledGroups    *[]string              `json:"enabled_groups,omitempty"`
	CustomCategories *[]PolicyCategoryInput `json:"custom_categories,omitempty"`
	AllowPipeline    *bool                  `json:"allow_pipeline,omitempty"`
	AllowGlob        *bool                  `json:"allow_glob,omitempty"`
	AllowStderrMerge *bool                  `json:"allow_stderr_merge,omitempty"`
}

type PolicyBindingChange struct {
	ResourceID string `json:"resource_id"`
	PolicyID   string `json:"policy_id,omitempty"`
	PolicyRef  string `json:"policy_ref,omitempty"`
}

type PolicyChangeRequest struct {
	Purpose  string                `json:"purpose,omitempty"`
	Policies []PolicyChangePolicy  `json:"policies,omitempty"`
	Bindings []PolicyBindingChange `json:"bindings,omitempty"`
}

type PolicySwitchChange struct {
	Name string `json:"name"`
	From bool   `json:"from"`
	To   bool   `json:"to"`
}

type PolicyCategoryChange struct {
	ID               string   `json:"id,omitempty"`
	Name             string   `json:"name"`
	PreviousName     string   `json:"previousName,omitempty"`
	CommandsAdded    []string `json:"commandsAdded,omitempty"`
	CommandsRemoved  []string `json:"commandsRemoved,omitempty"`
	Commands         []string `json:"commands,omitempty"`
	HighRiskCommands []string `json:"highRiskCommands,omitempty"`
}

type PolicyDelta struct {
	GroupsAdded         []string               `json:"groupsAdded,omitempty"`
	GroupsRemoved       []string               `json:"groupsRemoved,omitempty"`
	SwitchesChanged     []PolicySwitchChange   `json:"switchesChanged,omitempty"`
	CategoriesAdded     []PolicyCategoryChange `json:"categoriesAdded,omitempty"`
	CategoriesRemoved   []PolicyCategoryChange `json:"categoriesRemoved,omitempty"`
	CategoriesUpdated   []PolicyCategoryChange `json:"categoriesUpdated,omitempty"`
	CategoriesReordered bool                   `json:"categoriesReordered,omitempty"`
}

type PolicyDiff struct {
	Action             string      `json:"action"`
	Ref                string      `json:"ref,omitempty"`
	PolicyID           string      `json:"policyId"`
	PolicyName         string      `json:"policyName"`
	PreviousName       string      `json:"previousName,omitempty"`
	CopyFromPolicyID   string      `json:"copyFromPolicyId,omitempty"`
	CopyFromPolicyName string      `json:"copyFromPolicyName,omitempty"`
	ResultingPolicy    Policy      `json:"resultingPolicy"`
	Delta              PolicyDelta `json:"delta"`
	VerifiedReadonly   bool        `json:"verifiedReadonly"`
	Risk               string      `json:"risk"`
	HighRiskCommands   []string    `json:"highRiskCommands,omitempty"`
	Warnings           []string    `json:"warnings,omitempty"`
}

type BindingDiff struct {
	ResourceID       string `json:"resourceId"`
	ResourceName     string `json:"resourceName"`
	FromPolicyID     string `json:"fromPolicyId"`
	FromPolicyName   string `json:"fromPolicyName"`
	ToPolicyID       string `json:"toPolicyId"`
	ToPolicyName     string `json:"toPolicyName"`
	ToPolicyPreset   bool   `json:"toPolicyPreset"`
	Changed          bool   `json:"changed"`
	ReverifyRequired bool   `json:"reverifyRequired"`
	Disabled         bool   `json:"disabled"`
	ActiveTasks      int    `json:"activeTasks"`
	Warning          string `json:"warning,omitempty"`
}

type AffectedResource struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Type             string   `json:"type"`
	PolicyID         string   `json:"policyId"`
	PolicyName       string   `json:"policyName"`
	Reasons          []string `json:"reasons"`
	ActiveTasks      int      `json:"activeTasks"`
	ReverifyRequired bool     `json:"reverifyRequired"`
	Disabled         bool     `json:"disabled"`
}

type AffectedResources struct {
	Count int                `json:"count"`
	Names []string           `json:"names"`
	Items []AffectedResource `json:"items"`
}

type PolicyChangeImpact struct {
	AffectedResources AffectedResources `json:"affectedResources"`
	ActiveTasks       int               `json:"activeTasks"`
	CancelActiveTasks bool              `json:"cancelActiveTasks"`
	ReverifyRequired  bool              `json:"reverifyRequired"`
	Notes             []string          `json:"notes,omitempty"`
}

type PolicyChangePreview struct {
	Purpose              string             `json:"purpose,omitempty"`
	Policies             []PolicyDiff       `json:"policies"`
	Bindings             []BindingDiff      `json:"bindings"`
	Impact               PolicyChangeImpact `json:"impact"`
	Warnings             []string           `json:"warnings,omitempty"`
	RequiresConfirmation bool               `json:"requiresConfirmation"`
}

type PolicyDraftResult struct {
	DraftID            string              `json:"draftId"`
	ExpiresAt          string              `json:"expiresAt"`
	Preview            PolicyChangePreview `json:"preview"`
	ConfirmationNotice string              `json:"confirmationNotice"`
}

type PolicyChangeResult struct {
	Applied        bool                `json:"applied"`
	AlreadyApplied bool                `json:"alreadyApplied,omitempty"`
	Preview        PolicyChangePreview `json:"preview"`
}

type agentPolicyResource struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	PolicyID string `json:"policyId"`
	Enabled  bool   `json:"enabled"`
	Verified bool   `json:"verified"`
	Problem  string `json:"problem,omitempty"`
}

type agentPolicySummary struct {
	Policy
	BoundCount       int    `json:"boundCount"`
	VerifiedReadonly bool   `json:"verifiedReadonly"`
	Risk             string `json:"risk"`
}

type agentPolicyList struct {
	Policies  []agentPolicySummary  `json:"policies"`
	Resources []agentPolicyResource `json:"resources"`
}

type agentPolicyDetail struct {
	Policy
	BoundCount       int                   `json:"boundCount"`
	VerifiedReadonly bool                  `json:"verifiedReadonly"`
	Risk             string                `json:"risk"`
	BoundResources   []agentPolicyResource `json:"boundResources"`
	ReadonlyGroups   []ReadonlyGroup       `json:"readonlyGroups"`
}

type policyDraft struct {
	token       string
	expires     time.Time
	revision    string
	next        persisted
	preview     PolicyChangePreview
	affectedIDs []string
}

type closedPolicyDraft struct {
	code    string
	expires time.Time
}

type completedPolicyDraft struct {
	expires time.Time
	result  PolicyChangeResult
}

func (s *Service) ensurePolicyDraftMapsLocked() {
	if s.policyDrafts == nil {
		s.policyDrafts = map[string]*policyDraft{}
	}
	if s.policyDraftClosed == nil {
		s.policyDraftClosed = map[string]closedPolicyDraft{}
	}
	if s.policyDraftResults == nil {
		s.policyDraftResults = map[string]completedPolicyDraft{}
	}
}

func (s *Service) cleanupPolicyDraftsLocked(now time.Time) {
	s.ensurePolicyDraftMapsLocked()
	for token, draft := range s.policyDrafts {
		if now.After(draft.expires) {
			delete(s.policyDrafts, token)
			s.policyDraftClosed[token] = closedPolicyDraft{code: "DRAFT_EXPIRED", expires: now.Add(policyDraftTTL)}
		}
	}
	for token, closed := range s.policyDraftClosed {
		if now.After(closed.expires) {
			delete(s.policyDraftClosed, token)
		}
	}
	for token, done := range s.policyDraftResults {
		if now.After(done.expires) {
			delete(s.policyDraftResults, token)
		}
	}
}

func (s *Service) activeTaskCountLocked(resourceID string) int {
	count := 0
	for _, active := range s.active {
		if active.resourceID == resourceID {
			count++
		}
	}
	return count
}

func policyStateRevision(data persisted) string {
	// Target host key pins are runtime trust state, not policy or binding state.
	resources := make([]Resource, len(data.Resources))
	for i, r := range data.Resources {
		r.SSHTargetHostKeys = nil
		resources[i] = r
	}
	raw, err := toml.Marshal(struct {
		Policies  []Policy   `toml:"policies"`
		Resources []Resource `toml:"resources"`
	}{data.Policies, resources})
	if err != nil {
		raw = []byte(fmt.Sprintf("%#v", data))
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func defaultSSHPolicy() Policy {
	return Policy{
		Type: "ssh", Mode: "readonly",
		EnabledGroups: defaultReadonlyGroups(),
		AllowPipeline: true, AllowGlob: true, AllowStderrMerge: true,
	}
}

func validateDraftPolicyName(name, id string, policies []Policy) error {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 100 {
		return newCodedError("POLICY_NAME_REQUIRED", "policy name is required (max 100 bytes)")
	}
	for _, p := range policies {
		if p.ID != id && strings.EqualFold(p.Name, name) {
			return newCodedError("POLICY_NAME_EXISTS", name)
		}
	}
	return nil
}

func wrapDraftPolicyError(err error) error {
	var coded *codedError
	if errors.As(err, &coded) {
		return err
	}
	return newCodedError("INVALID_POLICY", err.Error())
}

func categoriesFromInput(input []PolicyCategoryInput, keepIDs bool) []CustomCategory {
	out := make([]CustomCategory, 0, len(input))
	for _, c := range input {
		id := ""
		if keepIDs {
			id = strings.TrimSpace(c.ID)
		}
		out = append(out, CustomCategory{ID: id, Name: c.Name, Commands: slices.Clone(c.Commands)})
	}
	return out
}

func clearCategoryIDs(cats []CustomCategory) []CustomCategory {
	out := make([]CustomCategory, len(cats))
	for i, c := range cats {
		out[i] = CustomCategory{Name: c.Name, Commands: slices.Clone(c.Commands)}
	}
	return out
}

func commandsDiff(a, b []string) []string {
	var out []string
	for _, item := range a {
		if !slices.Contains(b, item) {
			out = append(out, item)
		}
	}
	return out
}

func policySettingsDelta(old, next Policy) PolicyDelta {
	var delta PolicyDelta
	oldGroups := map[string]bool{}
	for _, g := range old.EnabledGroups {
		oldGroups[g] = true
	}
	newGroups := map[string]bool{}
	for _, g := range next.EnabledGroups {
		newGroups[g] = true
	}
	for _, group := range readonlyGroups {
		if newGroups[group.ID] && !oldGroups[group.ID] {
			delta.GroupsAdded = append(delta.GroupsAdded, group.ID)
		}
		if oldGroups[group.ID] && !newGroups[group.ID] {
			delta.GroupsRemoved = append(delta.GroupsRemoved, group.ID)
		}
	}
	if old.AllowPipeline != next.AllowPipeline {
		delta.SwitchesChanged = append(delta.SwitchesChanged, PolicySwitchChange{Name: "allowPipeline", From: old.AllowPipeline, To: next.AllowPipeline})
	}
	if old.AllowGlob != next.AllowGlob {
		delta.SwitchesChanged = append(delta.SwitchesChanged, PolicySwitchChange{Name: "allowGlob", From: old.AllowGlob, To: next.AllowGlob})
	}
	if old.AllowStderrMerge != next.AllowStderrMerge {
		delta.SwitchesChanged = append(delta.SwitchesChanged, PolicySwitchChange{Name: "allowStderrMerge", From: old.AllowStderrMerge, To: next.AllowStderrMerge})
	}
	return delta
}

func policyDelta(old, next Policy) PolicyDelta {
	delta := policySettingsDelta(old, next)
	oldCats := map[string]CustomCategory{}
	for _, c := range old.CustomCategories {
		oldCats[c.ID] = c
	}
	nextCats := map[string]CustomCategory{}
	for _, c := range next.CustomCategories {
		nextCats[c.ID] = c
	}
	for _, c := range next.CustomCategories {
		prev, ok := oldCats[c.ID]
		if !ok {
			delta.CategoriesAdded = append(delta.CategoriesAdded, PolicyCategoryChange{
				ID: c.ID, Name: c.Name, Commands: slices.Clone(c.Commands), HighRiskCommands: highRiskCommandsIn(c.Commands),
			})
			continue
		}
		change := PolicyCategoryChange{ID: c.ID, Name: c.Name}
		changed := false
		if prev.Name != c.Name {
			change.PreviousName = prev.Name
			changed = true
		}
		added := commandsDiff(c.Commands, prev.Commands)
		removed := commandsDiff(prev.Commands, c.Commands)
		if len(added) > 0 {
			change.CommandsAdded = added
			change.HighRiskCommands = highRiskCommandsIn(added)
			changed = true
		}
		if len(removed) > 0 {
			change.CommandsRemoved = removed
			changed = true
		}
		if changed {
			change.Commands = slices.Clone(c.Commands)
			delta.CategoriesUpdated = append(delta.CategoriesUpdated, change)
		}
	}
	for _, c := range old.CustomCategories {
		if _, ok := nextCats[c.ID]; !ok {
			delta.CategoriesRemoved = append(delta.CategoriesRemoved, PolicyCategoryChange{
				ID: c.ID, Name: c.Name, Commands: slices.Clone(c.Commands),
			})
		}
	}
	var oldOrder, newOrder []string
	for _, c := range old.CustomCategories {
		if _, ok := nextCats[c.ID]; ok {
			oldOrder = append(oldOrder, c.ID)
		}
	}
	for _, c := range next.CustomCategories {
		if _, ok := oldCats[c.ID]; ok {
			newOrder = append(newOrder, c.ID)
		}
	}
	if !slices.Equal(oldOrder, newOrder) {
		delta.CategoriesReordered = true
	}
	return delta
}

// policyDeltaCopy compares a copied policy against its source by category name
// because a copy receives fresh category identifiers.
func policyDeltaCopy(old, next Policy) PolicyDelta {
	delta := policySettingsDelta(old, next)
	used := map[int]bool{}
	for _, c := range next.CustomCategories {
		match := -1
		for i, prev := range old.CustomCategories {
			if !used[i] && strings.EqualFold(strings.TrimSpace(prev.Name), strings.TrimSpace(c.Name)) {
				match = i
				break
			}
		}
		if match < 0 {
			delta.CategoriesAdded = append(delta.CategoriesAdded, PolicyCategoryChange{
				ID: c.ID, Name: c.Name, Commands: slices.Clone(c.Commands), HighRiskCommands: highRiskCommandsIn(c.Commands),
			})
			continue
		}
		used[match] = true
		prev := old.CustomCategories[match]
		added := commandsDiff(c.Commands, prev.Commands)
		removed := commandsDiff(prev.Commands, c.Commands)
		if len(added) > 0 || len(removed) > 0 {
			change := PolicyCategoryChange{ID: c.ID, Name: c.Name, Commands: slices.Clone(c.Commands)}
			if len(added) > 0 {
				change.CommandsAdded = added
				change.HighRiskCommands = highRiskCommandsIn(added)
			}
			if len(removed) > 0 {
				change.CommandsRemoved = removed
			}
			delta.CategoriesUpdated = append(delta.CategoriesUpdated, change)
		}
	}
	for i, prev := range old.CustomCategories {
		if !used[i] {
			delta.CategoriesRemoved = append(delta.CategoriesRemoved, PolicyCategoryChange{
				ID: prev.ID, Name: prev.Name, Commands: slices.Clone(prev.Commands),
			})
		}
	}
	return delta
}

func addedHighRiskCommands(delta PolicyDelta) []string {
	var out []string
	for _, c := range delta.CategoriesAdded {
		for _, name := range highRiskCommandsIn(c.Commands) {
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	for _, c := range delta.CategoriesUpdated {
		for _, name := range c.HighRiskCommands {
			if !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}

func dedupeStrings(items []string) []string {
	var out []string
	for _, item := range items {
		if item != "" && !slices.Contains(out, item) {
			out = append(out, item)
		}
	}
	return out
}

func buildPolicyDiff(action, ref string, next Policy, delta PolicyDelta, source *Policy) PolicyDiff {
	verified, riskMessage := policyRiskInfo(next)
	diff := PolicyDiff{
		Action: action, Ref: ref, PolicyID: next.ID, PolicyName: next.Name,
		ResultingPolicy: next, Delta: delta, VerifiedReadonly: verified, Risk: riskMessage,
		HighRiskCommands: highRiskCommandsInPolicy(next),
	}
	if source != nil {
		diff.CopyFromPolicyID = source.ID
		diff.CopyFromPolicyName = source.Name
		if action == "update" && source.Name != next.Name {
			diff.PreviousName = source.Name
		}
	}
	var warnings []string
	if len(diff.HighRiskCommands) > 0 {
		warnings = append(warnings, fmt.Sprintf("Policy authorizes high-risk command names: %s. Name-based authorization does not validate arguments and may allow arbitrary code execution, privilege escalation, or data modification.", strings.Join(diff.HighRiskCommands, ", ")))
	}
	if newHigh := addedHighRiskCommands(delta); len(newHigh) > 0 {
		warnings = append(warnings, fmt.Sprintf("Newly added high-risk command authorizations: %s.", strings.Join(newHigh, ", ")))
	}
	if action == "copy" && source != nil && isSystemPolicyID(source.ID) {
		warnings = append(warnings, "Copied from a system preset into a new custom policy; the preset itself remains unchanged and read-only.")
	}
	if action == "update" && policyHasCustomAuthorizations(next) {
		warnings = append(warnings, "This custom policy uses command-name authorization; commands may not be read-only and arguments are not validated.")
	}
	diff.Warnings = dedupeStrings(warnings)
	return diff
}

func policyNameByID(policies []Policy, id string) string {
	for _, p := range policies {
		if p.ID == id {
			return p.Name
		}
	}
	return id
}

func policyChangeAffectedResources(working persisted, updatedPolicyIDs map[string]bool, bindingChanged map[string]bool, active func(string) int) []AffectedResource {
	var affected []AffectedResource
	for _, r := range working.Resources {
		var reasons []string
		if updatedPolicyIDs[r.PolicyID] {
			reasons = append(reasons, "policy_updated")
		}
		if bindingChanged[r.ID] {
			reasons = append(reasons, "binding_changed")
		}
		if len(reasons) == 0 {
			continue
		}
		affected = append(affected, AffectedResource{
			ID: r.ID, Name: r.Name, Type: r.Type, PolicyID: r.PolicyID, PolicyName: policyNameByID(working.Policies, r.PolicyID),
			Reasons: reasons, ActiveTasks: active(r.ID), ReverifyRequired: false, Disabled: false,
		})
	}
	return affected
}

// buildPolicyDraftLocked validates the request against a working copy and
// returns the candidate persisted state without writing anything.
func (s *Service) buildPolicyDraftLocked(req PolicyChangeRequest) (persisted, PolicyChangePreview, []string, error) {
	purpose := strings.TrimSpace(req.Purpose)
	if len(purpose) > 500 {
		return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "purpose is too long (max 500 bytes)")
	}
	if len(req.Policies) == 0 && len(req.Bindings) == 0 {
		return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "at least one policy or binding change is required")
	}
	base := s.copyData()
	working := s.copyData()
	preview := PolicyChangePreview{
		Purpose: purpose, Policies: []PolicyDiff{}, Bindings: []BindingDiff{}, RequiresConfirmation: true,
	}
	newRefs := map[string]string{}
	usedRefs := map[string]bool{}
	touchedPolicies := map[string]bool{}
	updatedPolicyIDs := map[string]bool{}
	var allWarnings []string

	for _, op := range req.Policies {
		action := strings.ToLower(strings.TrimSpace(op.Action))
		switch action {
		case "create", "copy":
			if strings.TrimSpace(op.PolicyID) != "" {
				return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "policy_id must not be set for create or copy; use ref to reference a new policy in bindings")
			}
			ref := strings.TrimSpace(op.Ref)
			if ref != "" {
				if !policyRefPattern.MatchString(ref) {
					return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "invalid policy ref")
				}
				if usedRefs[ref] {
					return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "duplicate policy ref: "+ref)
				}
				usedRefs[ref] = true
			}
			var candidate Policy
			var source *Policy
			if action == "copy" {
				if strings.TrimSpace(op.CopyFrom) == "" {
					return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "copy_from is required for copy")
				}
				if strings.TrimSpace(op.PolicyID) != "" {
					return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "policy_id must not be set for copy")
				}
				src, ok := policyFor(working.Policies, strings.TrimSpace(op.CopyFrom))
				if !ok {
					return persisted{}, PolicyChangePreview{}, nil, newCodedError("POLICY_NOT_FOUND", strings.TrimSpace(op.CopyFrom))
				}
				if src.Type != "ssh" {
					return persisted{}, PolicyChangePreview{}, nil, newCodedError("POLICY_TYPE_UNSUPPORTED", "the Agent can only copy SSH policies")
				}
				if src.Mode == "unrestricted" {
					return persisted{}, PolicyChangePreview{}, nil, newCodedError("UNRESTRICTED_FORBIDDEN", "copying an unrestricted policy is not allowed for the Agent")
				}
				if src.Mode != "readonly" {
					return persisted{}, PolicyChangePreview{}, nil, newCodedError("POLICY_MODE_UNSUPPORTED", "the Agent can only copy restricted SSH policies")
				}
				candidate = clonePolicy(src)
				candidate.ID = ""
				candidate.Preset = false
				candidate.CustomCategories = clearCategoryIDs(candidate.CustomCategories)
				if op.Name != nil && strings.TrimSpace(*op.Name) != "" {
					candidate.Name = *op.Name
				} else {
					candidate.Name = strings.TrimSpace(src.Name) + " copy"
				}
				copied := src
				source = &copied
			} else {
				if strings.TrimSpace(op.CopyFrom) != "" {
					return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "copy_from is only valid for copy")
				}
				candidate = defaultSSHPolicy()
				if op.Name != nil {
					candidate.Name = *op.Name
				}
			}
			if op.Mode != nil {
				mode := strings.ToLower(strings.TrimSpace(*op.Mode))
				if mode != "readonly" {
					if mode == "unrestricted" {
						return persisted{}, PolicyChangePreview{}, nil, newCodedError("UNRESTRICTED_FORBIDDEN", "the Agent cannot create or switch to unrestricted mode")
					}
					return persisted{}, PolicyChangePreview{}, nil, newCodedError("POLICY_MODE_UNSUPPORTED", "the Agent can only manage restricted custom SSH policies")
				}
			}
			candidate.Type = "ssh"
			candidate.Mode = "readonly"
			candidate.Rules = nil
			candidate.Preset = false
			if op.EnabledGroups != nil {
				candidate.EnabledGroups = slices.Clone(*op.EnabledGroups)
			}
			if op.CustomCategories != nil {
				candidate.CustomCategories = categoriesFromInput(*op.CustomCategories, false)
			}
			if op.AllowPipeline != nil {
				candidate.AllowPipeline = *op.AllowPipeline
			}
			if op.AllowGlob != nil {
				candidate.AllowGlob = *op.AllowGlob
			}
			if op.AllowStderrMerge != nil {
				candidate.AllowStderrMerge = *op.AllowStderrMerge
			}
			candidate.ID = uuid.NewString()
			if err := validateDraftPolicyName(candidate.Name, candidate.ID, working.Policies); err != nil {
				return persisted{}, PolicyChangePreview{}, nil, err
			}
			normalized, err := normalizePolicy(candidate, working.Policies, true)
			if err != nil {
				return persisted{}, PolicyChangePreview{}, nil, wrapDraftPolicyError(err)
			}
			working.Policies = append(working.Policies, normalized)
			var delta PolicyDelta
			if source != nil {
				delta = policyDeltaCopy(*source, normalized)
			} else {
				delta = policyDelta(Policy{}, normalized)
			}
			diff := buildPolicyDiff(action, ref, normalized, delta, source)
			preview.Policies = append(preview.Policies, diff)
			if ref != "" {
				newRefs[ref] = normalized.ID
			}
			allWarnings = append(allWarnings, diff.Warnings...)

		case "update":
			id := strings.TrimSpace(op.PolicyID)
			if id == "" {
				return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "policy_id is required for update")
			}
			if strings.TrimSpace(op.Ref) != "" {
				return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "ref is only valid for create or copy")
			}
			if strings.TrimSpace(op.CopyFrom) != "" {
				return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "copy_from is only valid for copy")
			}
			if touchedPolicies[id] {
				return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "duplicate policy update: "+id)
			}
			touchedPolicies[id] = true
			idx := slices.IndexFunc(working.Policies, func(p Policy) bool { return p.ID == id })
			if idx < 0 {
				return persisted{}, PolicyChangePreview{}, nil, newCodedError("POLICY_NOT_FOUND", id)
			}
			existing := clonePolicy(working.Policies[idx])
			if isSystemPolicyID(existing.ID) {
				return persisted{}, PolicyChangePreview{}, nil, newCodedError("PRESET_READONLY", "system presets are read-only; copy the preset to a custom policy instead")
			}
			if existing.Type != "ssh" {
				return persisted{}, PolicyChangePreview{}, nil, newCodedError("POLICY_TYPE_UNSUPPORTED", "the Agent can only manage SSH policies")
			}
			if existing.Mode == "unrestricted" {
				return persisted{}, PolicyChangePreview{}, nil, newCodedError("UNRESTRICTED_FORBIDDEN", "unrestricted policies cannot be modified by the Agent")
			}
			if existing.Mode != "readonly" {
				return persisted{}, PolicyChangePreview{}, nil, newCodedError("POLICY_MODE_UNSUPPORTED", "the Agent can only manage restricted custom SSH policies")
			}
			if op.Mode != nil {
				mode := strings.ToLower(strings.TrimSpace(*op.Mode))
				if mode != "readonly" {
					if mode == "unrestricted" {
						return persisted{}, PolicyChangePreview{}, nil, newCodedError("UNRESTRICTED_FORBIDDEN", "the Agent cannot switch a policy to unrestricted mode")
					}
					return persisted{}, PolicyChangePreview{}, nil, newCodedError("POLICY_MODE_UNSUPPORTED", "the Agent can only manage restricted custom SSH policies")
				}
			}
			updated := existing
			updated.Preset = false
			if op.Name != nil {
				updated.Name = *op.Name
			}
			if op.EnabledGroups != nil {
				updated.EnabledGroups = slices.Clone(*op.EnabledGroups)
			}
			if op.AllowPipeline != nil {
				updated.AllowPipeline = *op.AllowPipeline
			}
			if op.AllowGlob != nil {
				updated.AllowGlob = *op.AllowGlob
			}
			if op.AllowStderrMerge != nil {
				updated.AllowStderrMerge = *op.AllowStderrMerge
			}
			if op.CustomCategories != nil {
				merged, err := mergeCategoriesForUpdate(existing.CustomCategories, categoriesFromInput(*op.CustomCategories, true))
				if err != nil {
					return persisted{}, PolicyChangePreview{}, nil, err
				}
				updated.CustomCategories = merged
			}
			if err := validateDraftPolicyName(updated.Name, updated.ID, working.Policies); err != nil {
				return persisted{}, PolicyChangePreview{}, nil, err
			}
			normalized, err := normalizePolicy(updated, working.Policies, false)
			if err != nil {
				return persisted{}, PolicyChangePreview{}, nil, wrapDraftPolicyError(err)
			}
			working.Policies[idx] = normalized
			delta := policyDelta(existing, normalized)
			diff := buildPolicyDiff("update", "", normalized, delta, &existing)
			preview.Policies = append(preview.Policies, diff)
			updatedPolicyIDs[normalized.ID] = true
			allWarnings = append(allWarnings, diff.Warnings...)

		default:
			return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "unknown policy action: "+op.Action)
		}
	}

	bindingChanged := map[string]bool{}
	boundOnce := map[string]bool{}
	for _, b := range req.Bindings {
		resourceID := strings.TrimSpace(b.ResourceID)
		if resourceID == "" {
			return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "resource_id is required for binding changes")
		}
		if boundOnce[resourceID] {
			return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "duplicate binding change for resource: "+resourceID)
		}
		boundOnce[resourceID] = true
		idx := resourceIndex(working.Resources, resourceID)
		if idx < 0 {
			return persisted{}, PolicyChangePreview{}, nil, newCodedError("RESOURCE_UNAVAILABLE", resourceID)
		}
		resource := working.Resources[idx]
		if resource.Type != "ssh" {
			return persisted{}, PolicyChangePreview{}, nil, newCodedError("RESOURCE_TYPE_UNSUPPORTED", "the Agent can only change SSH server bindings")
		}
		policyID := strings.TrimSpace(b.PolicyID)
		policyRef := strings.TrimSpace(b.PolicyRef)
		if (policyID == "") == (policyRef == "") {
			return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_DRAFT_REQUEST", "provide exactly one of policy_id or policy_ref")
		}
		if policyRef != "" {
			resolved, ok := newRefs[policyRef]
			if !ok {
				return persisted{}, PolicyChangePreview{}, nil, newCodedError("POLICY_NOT_FOUND", "unknown policy_ref: "+policyRef)
			}
			policyID = resolved
		}
		targetIdx := slices.IndexFunc(working.Policies, func(p Policy) bool { return p.ID == policyID })
		if targetIdx < 0 {
			return persisted{}, PolicyChangePreview{}, nil, newCodedError("POLICY_NOT_FOUND", policyID)
		}
		target := working.Policies[targetIdx]
		if target.Type != "ssh" {
			return persisted{}, PolicyChangePreview{}, nil, newCodedError("POLICY_TYPE_UNSUPPORTED", "SSH servers can only be bound to SSH policies")
		}
		if target.Mode == "unrestricted" {
			return persisted{}, PolicyChangePreview{}, nil, newCodedError("UNRESTRICTED_FORBIDDEN", "the Agent cannot bind a server to an unrestricted policy")
		}
		diff := BindingDiff{
			ResourceID: resource.ID, ResourceName: resource.Name,
			FromPolicyID: resource.PolicyID, FromPolicyName: policyNameByID(base.Policies, resource.PolicyID),
			ToPolicyID: target.ID, ToPolicyName: target.Name, ToPolicyPreset: isSystemPolicyID(target.ID),
		}
		if resource.PolicyID == target.ID {
			preview.Bindings = append(preview.Bindings, diff)
			continue
		}
		updated := resource
		updated.PolicyID = target.ID
		if err := normalizeResource(&updated, working.Policies); err != nil {
			return persisted{}, PolicyChangePreview{}, nil, newCodedError("INVALID_BINDING", err.Error())
		}
		working.Resources[idx] = updated
		diff.Changed = true
		diff.ReverifyRequired = false
		diff.Disabled = false
		diff.ActiveTasks = s.activeTaskCountLocked(resource.ID)
		diff.Warning = "Switching the policy binding applies immediately and cancels in-flight tasks on this connection. Existing verification, access state, and credentials are preserved."
		bindingChanged[resource.ID] = true
		preview.Bindings = append(preview.Bindings, diff)
		allWarnings = append(allWarnings, fmt.Sprintf("Binding of %s changes from %s to %s: %s", resource.Name, diff.FromPolicyName, target.Name, diff.Warning))
	}

	if len(preview.Policies) == 0 && len(bindingChanged) == 0 {
		return persisted{}, PolicyChangePreview{}, nil, newCodedError("NO_CHANGES", "the draft does not change any policy or binding")
	}

	affected := policyChangeAffectedResources(working, updatedPolicyIDs, bindingChanged, s.activeTaskCountLocked)
	names := make([]string, 0, len(affected))
	affectedIDs := make([]string, 0, len(affected))
	activeTotal := 0
	reverify := false
	policyUpdated := false
	bindingRebound := len(bindingChanged) > 0
	for _, item := range affected {
		names = append(names, item.Name)
		affectedIDs = append(affectedIDs, item.ID)
		activeTotal += item.ActiveTasks
		if item.ReverifyRequired {
			reverify = true
		}
		if slices.Contains(item.Reasons, "policy_updated") {
			policyUpdated = true
		}
	}
	impact := PolicyChangeImpact{
		AffectedResources: AffectedResources{Count: len(affected), Names: names, Items: affected},
		ActiveTasks:       activeTotal,
		CancelActiveTasks: len(affected) > 0,
		ReverifyRequired:  reverify,
	}
	if policyUpdated {
		impact.Notes = append(impact.Notes, "Editing a policy applies to every server bound to it; in-flight tasks on those servers will be canceled. Connection verification is retained for policy-only changes.")
	}
	if bindingRebound {
		impact.Notes = append(impact.Notes, "Switching a server's policy binding applies immediately, cancels in-flight tasks, and preserves existing verification, access state, and credentials.")
	}
	preview.Impact = impact
	preview.Warnings = dedupeStrings(allWarnings)
	return working, preview, affectedIDs, nil
}

func (s *Service) DraftPolicyChange(req PolicyChangeRequest) (PolicyDraftResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return PolicyDraftResult{}, errors.New("gateway unavailable")
	}
	if !s.data.ToolPermissions.SSH {
		return PolicyDraftResult{}, errors.New("TOOL_PERMISSION_DENIED")
	}
	now := time.Now()
	s.cleanupPolicyDraftsLocked(now)
	next, preview, affectedIDs, err := s.buildPolicyDraftLocked(req)
	if err != nil {
		return PolicyDraftResult{}, err
	}
	// A new proposal supersedes every pending confirmation.
	for token := range s.policyDrafts {
		delete(s.policyDrafts, token)
		s.policyDraftClosed[token] = closedPolicyDraft{code: "DRAFT_SUPERSEDED", expires: now.Add(policyDraftTTL)}
	}
	token := randomSecret()
	expires := now.Add(policyDraftTTL)
	s.policyDrafts[token] = &policyDraft{
		token: token, expires: expires, revision: policyStateRevision(s.data),
		next: next, preview: preview, affectedIDs: affectedIDs,
	}
	return PolicyDraftResult{
		DraftID: token, ExpiresAt: expires.Format(time.RFC3339),
		Preview: preview, ConfirmationNotice: policyConfirmationNotice,
	}, nil
}

func (s *Service) SubmitPolicyChange(draftID string, confirmed bool) (PolicyChangeResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return PolicyChangeResult{}, errors.New("gateway unavailable")
	}
	if !s.data.ToolPermissions.SSH {
		return PolicyChangeResult{}, errors.New("TOOL_PERMISSION_DENIED")
	}
	now := time.Now()
	s.cleanupPolicyDraftsLocked(now)
	token := strings.TrimSpace(draftID)
	if token == "" {
		return PolicyChangeResult{}, newCodedError("DRAFT_NOT_FOUND", "draft_id is required")
	}
	if done, ok := s.policyDraftResults[token]; ok {
		result := done.result
		result.AlreadyApplied = true
		return result, nil
	}
	if closed, ok := s.policyDraftClosed[token]; ok {
		return PolicyChangeResult{}, newCodedError(closed.code, "this policy draft is no longer valid; create a new draft and ask the user again")
	}
	draft, ok := s.policyDrafts[token]
	if !ok {
		return PolicyChangeResult{}, newCodedError("DRAFT_NOT_FOUND", "policy draft not found")
	}
	if now.After(draft.expires) {
		delete(s.policyDrafts, token)
		s.policyDraftClosed[token] = closedPolicyDraft{code: "DRAFT_EXPIRED", expires: now.Add(policyDraftTTL)}
		return PolicyChangeResult{}, newCodedError("DRAFT_EXPIRED", "policy draft expired; create a new draft and ask the user again")
	}
	if !confirmed {
		delete(s.policyDrafts, token)
		s.policyDraftClosed[token] = closedPolicyDraft{code: "CONFIRMATION_REQUIRED", expires: now.Add(policyDraftTTL)}
		return PolicyChangeResult{}, newCodedError("CONFIRMATION_REQUIRED", "explicit user confirmation is required before submitting; the draft was discarded")
	}
	if policyStateRevision(s.data) != draft.revision {
		delete(s.policyDrafts, token)
		s.policyDraftClosed[token] = closedPolicyDraft{code: "POLICY_CHANGED", expires: now.Add(policyDraftTTL)}
		return PolicyChangeResult{}, newCodedError("POLICY_CHANGED", "policies or server bindings changed after this draft was created; refresh and ask the user to confirm a new draft")
	}
	next := draft.next
	next.ToolPermissions = s.data.ToolPermissions
	next.MCP = s.data.MCP
	if err := s.save(next); err != nil {
		return PolicyChangeResult{}, newCodedError("SAVE_FAILED", err.Error())
	}
	delete(s.policyDrafts, token)
	for _, id := range draft.affectedIDs {
		s.cancelResource(id)
	}
	result := PolicyChangeResult{Applied: true, Preview: draft.preview}
	s.policyDraftResults[token] = completedPolicyDraft{expires: now.Add(policyDraftTTL), result: result}
	return result, nil
}

func (s *Service) DiscardPolicyChange(draftID string) (map[string]any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, errors.New("gateway unavailable")
	}
	if !s.data.ToolPermissions.SSH {
		return nil, errors.New("TOOL_PERMISSION_DENIED")
	}
	now := time.Now()
	s.cleanupPolicyDraftsLocked(now)
	token := strings.TrimSpace(draftID)
	if token == "" {
		return nil, newCodedError("DRAFT_NOT_FOUND", "draft_id is required")
	}
	if _, ok := s.policyDraftResults[token]; ok {
		return nil, newCodedError("DRAFT_ALREADY_SUBMITTED", "policy draft was already submitted")
	}
	if _, ok := s.policyDrafts[token]; !ok {
		if closed, ok := s.policyDraftClosed[token]; ok {
			return nil, newCodedError(closed.code, "this policy draft is no longer active")
		}
		return nil, newCodedError("DRAFT_NOT_FOUND", "policy draft not found")
	}
	delete(s.policyDrafts, token)
	s.policyDraftClosed[token] = closedPolicyDraft{code: "DRAFT_DISCARDED", expires: now.Add(policyDraftTTL)}
	return map[string]any{"discarded": true, "draftId": token}, nil
}

func (s *Service) agentPolicyResourceLocked(cfg *conf.Config, r Resource, policies []Policy) agentPolicyResource {
	isVerified, verifyProblem := s.isResourceCurrentlyVerified(cfg, r)
	problem := ""
	if !isVerified {
		problem = verifyProblem
	}
	if p, ok := policyFor(policies, r.PolicyID); !ok || p.Type != policyType(r.Type) {
		problem = "security policy is missing or incompatible"
	}
	return agentPolicyResource{
		ID: r.ID, Name: r.Name, Type: r.Type, PolicyID: r.PolicyID,
		Enabled: r.Enabled, Verified: isVerified, Problem: problem,
	}
}

func (s *Service) ListAgentPolicies() (agentPolicyList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return agentPolicyList{}, errors.New("gateway unavailable")
	}
	cfg, _ := s.storage.Load()
	out := agentPolicyList{Policies: []agentPolicySummary{}, Resources: []agentPolicyResource{}}
	policies := make([]Policy, len(s.data.Policies))
	for i, p := range s.data.Policies {
		policies[i] = markPolicyPreset(clonePolicy(p))
	}
	bound := map[string]int{}
	for _, r := range s.data.Resources {
		if !s.data.ToolPermissions.allowsResource(r.Type) {
			continue
		}
		bound[r.PolicyID]++
		out.Resources = append(out.Resources, s.agentPolicyResourceLocked(cfg, r, policies))
	}
	for _, p := range policies {
		if !s.data.ToolPermissions.allowsResource(p.Type) {
			continue
		}
		verified, risk := policyRiskInfo(p)
		out.Policies = append(out.Policies, agentPolicySummary{Policy: p, BoundCount: bound[p.ID], VerifiedReadonly: verified, Risk: risk})
	}
	return out, nil
}

func (s *Service) GetAgentPolicy(policyID string) (agentPolicyDetail, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return agentPolicyDetail{}, errors.New("gateway unavailable")
	}
	id := strings.TrimSpace(policyID)
	p, ok := policyFor(s.data.Policies, id)
	if !ok || !s.data.ToolPermissions.allowsResource(p.Type) {
		return agentPolicyDetail{}, newCodedError("POLICY_NOT_FOUND", id)
	}
	p = markPolicyPreset(clonePolicy(p))
	verified, risk := policyRiskInfo(p)
	out := agentPolicyDetail{
		Policy: p, VerifiedReadonly: verified, Risk: risk,
		BoundResources: []agentPolicyResource{}, ReadonlyGroups: slices.Clone(readonlyGroups),
	}
	cfg, _ := s.storage.Load()
	for _, r := range s.data.Resources {
		if r.PolicyID == p.ID && s.data.ToolPermissions.allowsResource(r.Type) {
			out.BoundResources = append(out.BoundResources, s.agentPolicyResourceLocked(cfg, r, s.data.Policies))
		}
	}
	out.BoundCount = len(out.BoundResources)
	return out, nil
}
