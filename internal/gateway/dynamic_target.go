package gateway

import (
	"errors"
	"net/netip"
	"slices"
	"strings"
)

const (
	sshTargetModeDynamic    = "dynamic"
	sshTargetScopeWhitelist = "whitelist"
	sshTargetScopeAny       = "any"
	maxDynamicTargetCIDRs   = 256
)

// sshTargetSummary is the agent-facing description of how an SSH connection
// chooses its destination. Fixed connections always use the same server;
// dynamic connections resolve the target at execution time.
type sshTargetSummary struct {
	SSHTargetMode  string   `json:"sshTargetMode,omitempty"`
	SSHTargetScope string   `json:"sshTargetScope,omitempty"`
	SSHTargetCIDRs []string `json:"sshTargetCidrs,omitempty"`
	TargetPort     int      `json:"targetPort,omitempty"`
}

func isDynamicSSH(r Resource) bool {
	return r.Type == "ssh" && r.SSHTargetMode == sshTargetModeDynamic
}

func summarizeSSHTarget(r Resource) sshTargetSummary {
	if r.Type != "ssh" {
		return sshTargetSummary{}
	}
	if !isDynamicSSH(r) {
		return sshTargetSummary{SSHTargetMode: "fixed", TargetPort: r.TargetPort}
	}
	out := sshTargetSummary{SSHTargetMode: sshTargetModeDynamic, SSHTargetScope: r.SSHTargetScope, TargetPort: r.TargetPort}
	if r.SSHTargetScope == sshTargetScopeWhitelist {
		out.SSHTargetCIDRs = slices.Clone(r.SSHTargetCIDRs)
	}
	return out
}

func cloneResource(r Resource) Resource {
	out := r
	out.JumperRefs = slices.Clone(r.JumperRefs)
	out.SSHTargetCIDRs = slices.Clone(r.SSHTargetCIDRs)
	if r.SSHTargetHostKeys != nil {
		out.SSHTargetHostKeys = make(map[string]string, len(r.SSHTargetHostKeys))
		for host, key := range r.SSHTargetHostKeys {
			out.SSHTargetHostKeys[host] = key
		}
	}
	return out
}

// normalizeSSHTarget validates and canonicalizes the dynamic-target fields.
// Fixed connections keep their legacy shape: all new fields stay empty.
func normalizeSSHTarget(r *Resource) error {
	switch strings.TrimSpace(r.SSHTargetMode) {
	case "", "fixed":
		r.SSHTargetMode = ""
		r.SSHTargetScope = ""
		r.SSHTargetCIDRs = nil
		r.SSHTargetHostKeys = nil
		return nil
	case sshTargetModeDynamic:
	default:
		return newCodedError("INVALID_TARGET_MODE", "invalid SSH target mode")
	}
	r.SSHTargetMode = sshTargetModeDynamic
	if r.TargetMode != "direct" || r.TargetHost != "" || r.TunnelID != 0 || r.TunnelRef != "" {
		return newCodedError("INVALID_TARGET", "dynamic targets require an independent SSH connection with jumpers")
	}
	if r.AuthType == "password" {
		return newCodedError("DYNAMIC_PASSWORD_UNSUPPORTED", "dynamic targets support SSH Key or SSH Agent authentication only")
	}
	if r.AuthType == "ssh_agent" {
		r.KeyPath = ""
		r.KeySource = ""
	}
	if r.TargetPort == 0 {
		r.TargetPort = 22
	}
	if r.TargetPort < 1 || r.TargetPort > 65535 {
		return newCodedError("INVALID_TARGET", "invalid target port")
	}
	switch strings.TrimSpace(r.SSHTargetScope) {
	case "", sshTargetScopeWhitelist:
		cidrs, err := normalizeTargetCIDRs(r.SSHTargetCIDRs)
		if err != nil {
			return err
		}
		r.SSHTargetScope = sshTargetScopeWhitelist
		r.SSHTargetCIDRs = cidrs
	case sshTargetScopeAny:
		r.SSHTargetScope = sshTargetScopeAny
		r.SSHTargetCIDRs = nil
	default:
		return newCodedError("INVALID_TARGET_SCOPE", "invalid target access scope")
	}
	return nil
}

// normalizeDynamicTargetHost accepts IP literals only. Hostnames are rejected
// so a whitelist check can never be bypassed by DNS resolution.
func normalizeDynamicTargetHost(host string) (string, bool) {
	addr, err := netip.ParseAddr(strings.TrimSpace(host))
	if err != nil || addr.Zone() != "" {
		return "", false
	}
	return addr.Unmap().String(), true
}

func parseTargetPrefix(text string) (netip.Prefix, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return netip.Prefix{}, errors.New("empty target entry")
	}
	if strings.Contains(text, "/") {
		prefix, err := netip.ParsePrefix(text)
		if err != nil || prefix.Addr().Zone() != "" {
			return netip.Prefix{}, errors.New("invalid target prefix")
		}
		return prefix.Masked(), nil
	}
	addr, err := netip.ParseAddr(text)
	if err != nil || addr.Zone() != "" {
		return netip.Prefix{}, errors.New("invalid target address")
	}
	addr = addr.Unmap()
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}

func normalizeTargetCIDRs(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, item := range raw {
		for _, part := range strings.FieldsFunc(item, func(r rune) bool { return r == '\n' || r == '\r' || r == ',' }) {
			text := strings.TrimSpace(part)
			if text == "" {
				continue
			}
			prefix, err := parseTargetPrefix(text)
			if err != nil {
				detail := text
				if len(detail) > 64 {
					detail = detail[:64]
				}
				return nil, newCodedError("INVALID_TARGET_SCOPE", "invalid IP or CIDR in whitelist: "+detail)
			}
			canonical := prefix.String()
			if seen[canonical] {
				continue
			}
			seen[canonical] = true
			out = append(out, canonical)
			if len(out) > maxDynamicTargetCIDRs {
				return nil, newCodedError("INVALID_TARGET_SCOPE", "too many whitelist entries")
			}
		}
	}
	if len(out) == 0 {
		return nil, newCodedError("INVALID_TARGET_SCOPE", "at least one IP or CIDR is required for the whitelist scope")
	}
	return out, nil
}

func targetAllowed(r Resource, host string) bool {
	if !isDynamicSSH(r) {
		return false
	}
	canonical, ok := normalizeDynamicTargetHost(host)
	if !ok {
		return false
	}
	if r.SSHTargetScope == sshTargetScopeAny {
		return true
	}
	if r.SSHTargetScope != sshTargetScopeWhitelist {
		return false
	}
	addr, err := netip.ParseAddr(canonical)
	if err != nil {
		return false
	}
	for _, entry := range r.SSHTargetCIDRs {
		prefix, err := netip.ParsePrefix(entry)
		if err == nil && prefix.Contains(addr) {
			return true
		}
	}
	return false
}

// resolveDynamicTarget validates a requested target host for runtime execution.
func resolveDynamicTarget(r Resource, host string) (string, error) {
	raw := strings.TrimSpace(host)
	if raw == "" {
		return "", newCodedError("TARGET_HOST_REQUIRED", "target_host is required for dynamic-target SSH connections")
	}
	canonical, ok := normalizeDynamicTargetHost(raw)
	if !ok {
		return "", newCodedError("INVALID_TARGET_HOST", "target_host must be an IPv4 or IPv6 address")
	}
	if !targetAllowed(r, canonical) {
		return "", newCodedError("TARGET_NOT_ALLOWED", "target_host is outside the allowed IP/CIDR list")
	}
	return canonical, nil
}

// dynamicTargetPin returns the recorded host key for a dynamic target when
// host key pinning is enabled. An empty pin means first contact (TOFU).
func dynamicTargetPin(r Resource, host string) (pin string, verify bool) {
	if !isDynamicSSH(r) || r.BypassHostVerification {
		return "", false
	}
	return r.SSHTargetHostKeys[host], true
}

func validateDynamicScope(r Resource) error {
	if !isDynamicSSH(r) {
		return nil
	}
	if r.SSHTargetScope == sshTargetScopeAny {
		return nil
	}
	if r.SSHTargetScope != sshTargetScopeWhitelist || len(r.SSHTargetCIDRs) == 0 {
		return errors.New("invalid target scope")
	}
	for _, entry := range r.SSHTargetCIDRs {
		if _, err := parseTargetPrefix(entry); err != nil {
			return errors.New("invalid target scope")
		}
	}
	return nil
}
