package gateway

import (
	"errors"
	"strings"
)

type PreflightInput struct {
	ResourceID string `json:"resource_id,omitempty"`
	PolicyID   string `json:"policy_id,omitempty"`
	TargetHost string `json:"target_host,omitempty"`
	Command    string `json:"command"`
}

type ResourceReadiness struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Type     string `json:"type"`
	PolicyID string `json:"policyId"`
	Enabled  bool   `json:"enabled"`
	Verified bool   `json:"verified"`
	Ready    bool   `json:"ready"`
	Problem  string `json:"problem,omitempty"`
	sshTargetSummary
}

// TargetCheck reports whether a dynamic SSH connection may reach a target
// host. It never connects to the server.
type TargetCheck struct {
	Host    string `json:"host"`
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason,omitempty"`
}

type PreflightResult struct {
	Decision CommandDecision    `json:"decision"`
	Resource *ResourceReadiness `json:"resource,omitempty"`
	Target   *TargetCheck       `json:"target,omitempty"`
}

func storedVerified(r Resource) bool {
	if r.Fingerprint == "" {
		return false
	}
	if r.Type != "ssh" {
		return true
	}
	return r.SSHHostKey != "" || isDynamicSSH(r)
}

// PreflightSSH evaluates a command with the same judgment used by execution
// without connecting to or executing anything on the server.
func (s *Service) PreflightSSH(input PreflightInput) (PreflightResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return PreflightResult{}, errors.New("gateway unavailable")
	}
	resourceID := strings.TrimSpace(input.ResourceID)
	policyID := strings.TrimSpace(input.PolicyID)
	targetHost := strings.TrimSpace(input.TargetHost)
	if (resourceID == "") == (policyID == "") {
		return PreflightResult{}, newCodedError("INVALID_PREFLIGHT_REQUEST", "provide exactly one of resource_id or policy_id")
	}
	var policy Policy
	var readiness *ResourceReadiness
	var targetCheck *TargetCheck
	if resourceID != "" {
		idx := resourceIndex(s.data.Resources, resourceID)
		if idx < 0 {
			return PreflightResult{}, newCodedError("RESOURCE_UNAVAILABLE", resourceID)
		}
		r := s.data.Resources[idx]
		if r.Type != "ssh" {
			return PreflightResult{}, newCodedError("RESOURCE_TYPE_UNSUPPORTED", "preflight is only available for SSH resources")
		}
		p, ok := policyFor(s.data.Policies, r.PolicyID)
		if !ok || p.Type != "ssh" {
			return PreflightResult{}, newCodedError("POLICY_DENIED", "resource security policy is missing or incompatible")
		}
		policy = markPolicyPreset(clonePolicy(p))
		cfg, _ := s.storage.Load()
		isVerified, verifyProblem := s.isResourceCurrentlyVerified(cfg, r)
		ready := r.Enabled && isVerified
		problem := ""
		if !isVerified {
			problem = verifyProblem
		} else if !r.Enabled {
			problem = "resource is disabled"
		}
		readiness = &ResourceReadiness{
			ID: r.ID, Name: r.Name, Type: r.Type, PolicyID: r.PolicyID,
			Enabled: r.Enabled, Verified: isVerified, Ready: ready, Problem: problem,
			sshTargetSummary: summarizeSSHTarget(r),
		}
		if targetHost != "" {
			if !isDynamicSSH(r) {
				return PreflightResult{}, newCodedError("TARGET_HOST_NOT_ALLOWED", "this SSH connection has a fixed target; omit target_host")
			}
			canonical, ok := normalizeDynamicTargetHost(targetHost)
			if !ok {
				return PreflightResult{}, newCodedError("INVALID_TARGET_HOST", "target_host must be an IPv4 or IPv6 address")
			}
			allowed := targetAllowed(r, canonical)
			targetCheck = &TargetCheck{Host: canonical, Allowed: allowed}
			if !allowed {
				targetCheck.Reason = "target host is outside the allowed IP/CIDR list"
			}
		}
	} else {
		if targetHost != "" {
			return PreflightResult{}, newCodedError("INVALID_PREFLIGHT_REQUEST", "target_host requires resource_id")
		}
		p, ok := policyFor(s.data.Policies, policyID)
		if !ok {
			return PreflightResult{}, newCodedError("POLICY_NOT_FOUND", policyID)
		}
		if p.Type != "ssh" {
			return PreflightResult{}, newCodedError("POLICY_TYPE_UNSUPPORTED", "preflight is only available for SSH policies")
		}
		policy = markPolicyPreset(clonePolicy(p))
	}
	return PreflightResult{Decision: evaluatePolicyCommand(policy, input.Command), Resource: readiness, Target: targetCheck}, nil
}
