package gateway

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"loris-tunnel/internal/conf"
)

// The MCP input deliberately cannot carry a password, key path, policy override,
// host-verification bypass or an existing resource ID to overwrite.
type createSSHInput struct {
	Name             string   `json:"name"`
	Confirmed        bool     `json:"confirmed"`
	SourceResourceID string   `json:"source_resource_id,omitempty"`
	EnableAccess     bool     `json:"enable_access,omitempty"`
	TargetHost       string   `json:"target_host,omitempty"`
	TargetPort       int      `json:"target_port,omitempty"`
	Username         string   `json:"username,omitempty"`
	JumperNames      []string `json:"jumper_names,omitempty"`
}

func (s *Service) createSSHConnection(parent context.Context, in createSSHInput) (ResourceReadiness, error) {
	var empty ResourceReadiness
	if !in.Confirmed {
		return empty, errors.New("CONFIRMATION_REQUIRED")
	}
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len(in.Name) > 100 || strings.IndexFunc(in.Name, unicode.IsControl) >= 0 {
		return empty, errors.New("INVALID_NAME")
	}
	if in.SourceResourceID == "" {
		return s.createPendingSSH(parent, in)
	}
	if in.TargetHost != "" || in.TargetPort != 0 || in.Username != "" || len(in.JumperNames) != 0 {
		return empty, errors.New("SOURCE_OVERRIDES_FORBIDDEN")
	}
	ctx, finish, err := s.beginPreview(parent, in.SourceResourceID, 10*time.Second)
	if err != nil {
		return empty, err
	}
	defer finish()
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.checkCreateLocked(ctx, in.Name)
	if err != nil {
		return empty, err
	}
	index := resourceIndex(s.data.Resources, in.SourceResourceID)
	if index < 0 {
		return empty, errors.New("RESOURCE_UNAVAILABLE")
	}
	src := s.data.Resources[index]
	if src.Type != "ssh" || !src.Enabled || src.TargetMode != "direct" || isDynamicSSH(src) {
		return empty, errors.New("SOURCE_NOT_ELIGIBLE")
	}
	policy, ok := policyFor(s.data.Policies, src.PolicyID)
	if !ok || policy.Type != "ssh" || policy.Mode != "readonly" || policy.ID == "ssh-unrestricted" {
		return empty, errors.New("POLICY_DENIED")
	}
	target, chain, fp, err := s.resolve(cfg, src)
	if err != nil || !verified(src, fp) || src.CredentialRoute != credentialRoute(target, chain) {
		return empty, errors.New("RESOURCE_CHANGED")
	}
	if src.AuthType == "ssh_key" && (src.VerifiedKeyFingerprint == "" || src.VerifiedKeySource == "") {
		return empty, errors.New("RESOURCE_CHANGED")
	}
	var secret string
	if src.CredentialRef != "" {
		secret, err = s.vault.Get(s.credentialKey(src.CredentialRef))
		if err != nil || secret == "" {
			return empty, errors.New("VAULT_UNAVAILABLE")
		}
	} else if src.AuthType == "password" {
		return empty, errors.New("PASSWORD_REQUIRED")
	}

	// Perform a new login pinned to the verified host and key. Never hold the
	// service lock across network I/O or grant access using a copied proof.
	revision := policyStateRevision(s.data)
	s.mu.Unlock()
	hostKey, identity, err := s.proveServer(ctx, src, target, chain, secret)
	s.mu.Lock()
	if err != nil {
		return empty, publicSSHError(ctx, err)
	}
	if hostKey != src.SSHHostKey || policyStateRevision(s.data) != revision {
		return empty, errors.New("RESOURCE_CHANGED")
	}
	cfg, err = s.checkCreateLocked(ctx, in.Name)
	if err != nil {
		return empty, err
	}
	if _, _, current, err := s.resolve(cfg, src); err != nil || current != fp {
		return empty, errors.New("RESOURCE_CHANGED")
	}
	r := src
	r.ID, r.Name, r.Enabled = uuid.NewString(), in.Name, in.EnableAccess
	r.SSHHostKey, r.VerifiedKeySource, r.VerifiedKeyFingerprint = hostKey, identity.Source, identity.Fingerprint
	// Use a separate vault entry so editing/deleting either connection never
	// deletes the other's secret. Roll back if fingerprinting or saving fails.
	if secret != "" {
		r.CredentialRef = uuid.NewString()
		if err := s.vault.Set(s.credentialKey(r.CredentialRef), secret); err != nil {
			return empty, errors.New("VAULT_UNAVAILABLE")
		}
	}
	_, _, r.Fingerprint, err = s.resolve(cfg, r)
	if err == nil && r.Fingerprint != "" && ctx.Err() == nil {
		next := s.copyData()
		next.Resources = append(next.Resources, r)
		if s.save(next) == nil {
			return ResourceReadiness{ID: r.ID, Name: r.Name, Type: r.Type, PolicyID: r.PolicyID, Enabled: r.Enabled, Verified: true, Ready: r.Enabled}, nil
		}
	}
	if r.CredentialRef != "" {
		_ = s.vault.Delete(s.credentialKey(r.CredentialRef))
	}
	return empty, requestError(ctx, "SAVE_FAILED")
}

func (s *Service) checkCreateLocked(ctx context.Context, name string) (*conf.Config, error) {
	if s.closed || ctx.Err() != nil {
		return nil, requestError(ctx, "RESOURCE_UNAVAILABLE")
	}
	for _, existing := range s.data.Resources {
		if strings.EqualFold(existing.Name, name) {
			return nil, errors.New("DUPLICATE_NAME")
		}
	}
	cfg, err := s.storage.Load()
	if err != nil {
		return nil, errors.New("RESOURCE_UNAVAILABLE")
	}
	return cfg, nil
}

// A new destination must first be verified and authorized locally. Only
// existing, unambiguous jumpers can be selected, in the user's specified order.
func (s *Service) createPendingSSH(ctx context.Context, in createSSHInput) (ResourceReadiness, error) {
	var empty ResourceReadiness
	if in.EnableAccess {
		return empty, errors.New("LOCAL_VERIFICATION_REQUIRED")
	}
	if in.TargetPort == 0 {
		in.TargetPort = 22
	}
	in.TargetHost, in.Username = strings.TrimSpace(in.TargetHost), strings.TrimSpace(in.Username)
	if !validTarget(in.TargetHost, in.TargetPort) || in.Username == "" || strings.IndexFunc(in.Username, unicode.IsControl) >= 0 || len(in.JumperNames) == 0 {
		return empty, errors.New("INVALID_TARGET")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.checkCreateLocked(ctx, in.Name)
	if err != nil {
		return empty, err
	}
	policy, ok := policyFor(s.data.Policies, "ssh-readonly")
	if safe, _ := policyRiskInfo(policy); !ok || policy.Type != "ssh" || !safe {
		return empty, errors.New("POLICY_DENIED")
	}
	input := ResourceInput{Resource: Resource{Name: in.Name, Type: "ssh", TargetMode: "direct", TargetHost: in.TargetHost,
		TargetPort: in.TargetPort, Username: in.Username, AuthType: "ssh_agent", PolicyID: policy.ID}}
	for _, name := range in.JumperNames {
		count := 0
		for _, j := range cfg.Jumpers {
			if name != "" && j.Name == name {
				count++
				input.JumperIDs = append(input.JumperIDs, j.ID)
				input.JumperRefs = append(input.JumperRefs, j.SyncID)
			}
		}
		if count != 1 {
			return empty, errors.New("INVALID_JUMPER")
		}
	}
	if _, err := selectJumpers(cfg, input.JumperIDs, input.JumperRefs); err != nil {
		return empty, errors.New("INVALID_JUMPER")
	}
	state, err := s.saveResourceLocked(input)
	if err != nil {
		return empty, errors.New("SAVE_FAILED")
	}
	r := state.Resources[len(state.Resources)-1]
	return ResourceReadiness{ID: r.ID, Name: r.Name, Type: r.Type, PolicyID: r.PolicyID, Problem: "connection verification required"}, nil
}
