package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"

	"embed"
)

// The embedded files specify defaults, never new executable security rules.
// The compiled validators remain authoritative.
type policyDefaults struct {
	SchemaVersion    int                 `json:"schema_version"`
	Type             string              `json:"type"`
	Mode             string              `json:"mode"`
	EnabledGroups    []string            `json:"enabled_groups"`
	CustomCommands   map[string][]string `json:"custom_commands"`
	AllowPipeline    *bool               `json:"allow_pipeline"`
	AllowGlob        *bool               `json:"allow_glob"`
	AllowStderrMerge *bool               `json:"allow_stderr_merge"`
	Rules            []string            `json:"rules"`
}

var sqlReadOperations = []string{"SELECT", "SHOW", "DESCRIBE", "EXPLAIN"}

func decodePolicyDefaults(kind string, raw []byte) (Policy, error) {
	var d policyDefaults
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&d); err != nil {
		return Policy{}, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return Policy{}, errors.New("unexpected data after policy JSON")
	}
	if d.SchemaVersion != 1 || d.Type != kind || d.Mode != "readonly" {
		return Policy{}, errors.New("incompatible default policy")
	}
	p := Policy{Type: kind, Mode: "readonly", ID: kind + "-readonly"}
	p.Name = presetPolicyName(p.ID)
	switch kind {
	case "ssh":
		if d.EnabledGroups == nil || d.AllowPipeline == nil || d.AllowGlob == nil || d.AllowStderrMerge == nil || d.Rules != nil {
			return Policy{}, errors.New("invalid SSH default fields")
		}
		p.EnabledGroups = []string{}
		for _, group := range d.EnabledGroups {
			if !validReadonlyGroup(group) || slices.Contains(p.EnabledGroups, group) {
				return Policy{}, errors.New("unknown or duplicate SSH default group")
			}
			p.EnabledGroups = append(p.EnabledGroups, group)
		}
		if err := validateCustomCommands(d.CustomCommands); err != nil {
			return Policy{}, err
		}
		p.CustomCommands = d.CustomCommands
		p.AllowPipeline, p.AllowGlob, p.AllowStderrMerge = *d.AllowPipeline, *d.AllowGlob, *d.AllowStderrMerge
	case "sql":
		if len(d.Rules) == 0 || d.EnabledGroups != nil || d.CustomCommands != nil || d.AllowPipeline != nil || d.AllowGlob != nil || d.AllowStderrMerge != nil {
			return Policy{}, errors.New("invalid SQL default fields")
		}
		for _, op := range d.Rules {
			if !slices.Contains(sqlReadOperations, op) || slices.Contains(p.Rules, op) {
				return Policy{}, errors.New("unsupported or duplicate SQL default operation")
			}
			p.Rules = append(p.Rules, op)
		}
		p.EnabledGroups = defaultDBReadonlyGroups()
	default:
		return Policy{}, errors.New("unsupported policy type")
	}
	return p, nil
}

//go:embed policies/*-readonly.json
var builtInPolicies embed.FS

func (s *Service) loadDefaults(ctx context.Context, kinds ...string) (map[string]Policy, error) {
	out := make(map[string]Policy, len(kinds))
	for _, kind := range kinds {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if kind != "ssh" && kind != "sql" {
			return nil, errors.New("unsupported policy type")
		}
		raw, err := builtInPolicies.ReadFile("policies/" + kind + "-readonly.json")
		if err != nil {
			return nil, err
		}
		p, err := decodePolicyDefaults(kind, raw)
		if err != nil {
			return nil, fmt.Errorf("%s default policy: %w", kind, err)
		}
		out[kind] = p
	}
	return out, nil
}

func defaultPolicies(defaults map[string]Policy) []Policy {
	return []Policy{
		defaults["ssh"],
		{ID: "ssh-unrestricted", Name: presetPolicyName("ssh-unrestricted"), Type: "ssh", Mode: "unrestricted"},
		defaults["sql"],
	}
}

func mergeMissingDefaultPolicies(existing []Policy, defaults map[string]Policy) []Policy {
	have := map[string]bool{}
	for _, p := range existing {
		have[p.ID] = true
	}
	next := slices.Clone(existing)
	for _, p := range defaultPolicies(defaults) {
		if !have[p.ID] {
			next = append(next, p)
		}
	}
	return next
}

// initializeDefaults loads built-in default policies and persists any that are not present yet.
func (s *Service) initializeDefaults(ctx context.Context) error {
	if s.data.DefaultsInitialized {
		return nil
	}
	defaults, err := s.loadDefaults(ctx, "ssh", "sql")
	if err != nil {
		return err
	}
	next := s.copyData()
	next.Policies = mergeMissingDefaultPolicies(next.Policies, defaults)
	next.DefaultsInitialized = true
	if err := s.save(next); err != nil {
		return err
	}
	s.defaultsError = ""
	return nil
}

// RetryPolicyDefaults reloads default policies after a failed first-time initialization.
func (s *Service) RetryPolicyDefaults(ctx context.Context) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data.DefaultsInitialized {
		return s.stateLocked()
	}
	if err := s.initializeDefaults(ctx); err != nil {
		s.defaultsError = err.Error()
	}
	return s.stateLocked()
}

// DefaultPolicy is read-only: Reset updates an editor draft, not saved policy.
func (s *Service) DefaultPolicy(ctx context.Context, kind string) (Policy, error) {
	policies, err := s.loadDefaults(ctx, kind)
	if err != nil {
		return Policy{}, fmt.Errorf("load default policy: %w", err)
	}
	return markPolicyPreset(policies[kind]), nil
}
