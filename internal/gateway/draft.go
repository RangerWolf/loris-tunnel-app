package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/model"
)

type DraftResult struct {
	VerificationToken string `json:"verificationToken"`
	KeySource         string `json:"keySource,omitempty"`
	JumperName        string `json:"jumperName,omitempty"`
}
type draftVerification struct {
	digest         []byte
	hostKey        string
	keySource      string
	keyFingerprint string
	expires        time.Time
}
type draftSnapshot struct {
	target   model.Tunnel
	chain    []model.Jumper
	password string
	policy   Policy
	digest   []byte
}

// Called under the service lock. Never allocate sync IDs or persist draft secrets.
// requireTarget is true for TestDraft, where dynamic connections must name the
// temporary target being tested. Saving only re-derives the access-config digest,
// so it does not need the temporary target again.
func (s *Service) snapshotDraft(cfg *conf.Config, in ResourceInput, key string, requireTarget bool) (draftSnapshot, error) {
	var d draftSnapshot
	r := in.Resource
	if err := normalizeResource(&r, s.data.Policies); err != nil {
		return d, err
	}
	d.policy, _ = policyFor(s.data.Policies, r.PolicyID)
	var old Resource
	if r.ID != "" {
		i := resourceIndex(s.data.Resources, r.ID)
		if i < 0 || s.data.Resources[i].Type != r.Type {
			return d, errors.New("RESOURCE_CHANGED")
		}
		old = s.data.Resources[i]
	}
	var err error
	if r.TargetMode == "direct" {
		if r.TunnelID != 0 || r.TunnelRef != "" || len(in.JumperIDs) == 0 {
			return d, errors.New("INVALID_TARGET")
		}
		if isDynamicSSH(r) {
			rawTestHost := strings.TrimSpace(in.TestTargetHost)
			switch {
			case rawTestHost != "":
				testHost, ok := normalizeDynamicTargetHost(rawTestHost)
				if !ok {
					return d, newCodedError("INVALID_TARGET_HOST", "the test target must be an IPv4 or IPv6 address")
				}
				if !targetAllowed(r, testHost) {
					return d, newCodedError("TARGET_NOT_ALLOWED", "the test target is outside the allowed IP/CIDR list")
				}
				d.target = model.Tunnel{RemoteHost: testHost, RemotePort: r.TargetPort}
			case requireTarget:
				return d, newCodedError("TARGET_HOST_REQUIRED", "a test target IP address is required for dynamic connections")
			default:
				d.target = model.Tunnel{RemotePort: r.TargetPort}
			}
			if r.SSHTargetScope == sshTargetScopeAny && old.SSHTargetScope != sshTargetScopeAny && !in.AnyTargetConfirmed {
				return d, newCodedError("ANY_TARGET_CONFIRMATION_REQUIRED", "explicit local confirmation is required to allow any target")
			}
		} else {
			if !validTarget(r.TargetHost, r.TargetPort) {
				return d, errors.New("INVALID_TARGET")
			}
			d.target = model.Tunnel{RemoteHost: r.TargetHost, RemotePort: r.TargetPort}
		}
		d.chain, err = selectJumpers(cfg, in.JumperIDs, r.JumperRefs)
		if err != nil {
			return d, err
		}
		r.JumperRefs = nil
		for _, j := range d.chain {
			r.JumperRefs = append(r.JumperRefs, j.SyncID)
		}
	} else {
		if len(in.JumperIDs) > 0 || len(r.JumperRefs) > 0 {
			return d, errors.New("INVALID_TARGET")
		}
		// Bound resources never carry independent jumper references. JSON
		// clients may send the field as omitted, null or an empty array; treat
		// all three as the same "no references" shape before digesting.
		r.JumperRefs = nil
		r.TunnelRef = old.TunnelRef
		d.target, d.chain, err = s.resolveStructure(cfg, r)
		if err != nil || d.target.ID != r.TunnelID || !in.ExpectedTunnelRoute.matches(d.target) {
			return d, errors.New("RESOURCE_CHANGED")
		}
	}
	d.password = in.Password
	if r.Type == "ssh" && r.AuthType == "ssh_key" && canonicalKeySource(r.KeySource) == "jumper" {
		d.password = ""
	}
	needs := r.Type == "ssh" && r.AuthType == "password"
	hasSavedSecret := old.CredentialRef != "" && !in.ClearPassword && (r.Type != "ssh" || (r.AuthType == "ssh_key" && canonicalKeySource(r.KeySource) != "jumper"))
	if d.password == "" && (needs || hasSavedSecret) {
		if old.ID == "" || !sameCredentialContext(old, r) || old.CredentialRoute != credentialRoute(d.target, d.chain) {
			return d, errors.New("PASSWORD_REQUIRED")
		}
		ref := old.CredentialRef
		if ref == "" {
			ref = old.ID
		}
		d.password, err = s.vault.Get(s.credentialKey(ref))
		if err != nil || d.password == "" {
			return d, errors.New("PASSWORD_REQUIRED")
		}
	}
	mac := hmac.New(sha256.New, []byte(key))
	// Dynamic target host keys are runtime trust state, not access configuration,
	// and the temporary test target must not be required to re-derive the digest.
	digestTarget := d.target
	digestOld := old
	if isDynamicSSH(r) {
		digestTarget.RemoteHost = ""
	}
	r.SSHTargetHostKeys = nil
	digestOld.SSHTargetHostKeys = nil
	err = json.NewEncoder(mac).Encode([]any{r, digestOld, old.CredentialRef, old.Fingerprint, old.SSHHostKey, digestTarget, d.chain, d.policy, d.password})
	d.digest = mac.Sum(nil)
	return d, err
}

func (s *Service) consumeDraftVerification(cfg *conf.Config, in ResourceInput) (*draftVerification, error) {
	token := in.VerificationToken
	if token == "" {
		return nil, nil
	}
	proof, ok := s.draftVerifications[token]
	delete(s.draftVerifications, token)
	if !ok || !time.Now().Before(proof.expires) {
		return nil, errors.New("VERIFICATION_EXPIRED")
	}
	d, err := s.snapshotDraft(cfg, in, token, false)
	if err != nil || !hmac.Equal(proof.digest, d.digest) {
		return nil, errors.New("RESOURCE_CHANGED")
	}
	return &proof, nil
}

func (s *Service) beginPreview(parent context.Context, id string, timeout time.Duration) (context.Context, func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, a := range s.active {
		if a.resourceID == id {
			n++
		}
	}
	if s.closed || n >= 2 || len(s.active) >= 5 {
		return nil, nil, errors.New("CONCURRENCY_LIMIT")
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	req := randomSecret()
	s.active[req] = activeRequest{id, cancel}
	s.work.Add(1)
	return ctx, func() {
		cancel()
		s.mu.Lock()
		delete(s.active, req)
		s.mu.Unlock()
		s.work.Done()
	}, nil
}

func (s *Service) TestDraft(parent context.Context, in ResourceInput) (DraftResult, error) {
	var result DraftResult
	token := randomSecret()
	s.mu.Lock()
	err := normalizeResource(&in.Resource, s.data.Policies)
	var d draftSnapshot
	if err == nil {
		var cfg *conf.Config
		cfg, err = s.storage.Load()
		if err == nil {
			d, err = s.snapshotDraft(cfg, in, token, true)
		}
	}
	s.mu.Unlock()
	if err != nil {
		return result, err
	}
	ctx, finish, err := s.beginPreview(parent, in.ID, time.Duration(in.TimeoutSeconds)*time.Second)
	if err != nil {
		return result, err
	}
	defer finish()
	var hostKey string
	var identity resolvedKey
	if in.Type == "ssh" {
		dial, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		var e error
		hostKey, identity, e = s.proveServer(dial, in.Resource, d.target, d.chain, d.password)
		if e != nil {
			return result, e
		}
	} else {
		_, err = executeDatabase(ctx, in.Resource, d.target, d.chain, d.password, "test_connection", "", "", d.policy, s.traffic)
		if err != nil {
			s.invalidateCLICacheForResource(d.chain, in.Resource, d.target.RemotePort)
			return result, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.storage.Load()
	if err != nil {
		return result, err
	}
	current, err := s.snapshotDraft(cfg, in, token, true)
	if err != nil || ctx.Err() != nil || !hmac.Equal(current.digest, d.digest) {
		return result, requestError(ctx, "RESOURCE_CHANGED")
	}
	if s.draftVerifications == nil {
		s.draftVerifications = map[string]draftVerification{}
	}
	for k, p := range s.draftVerifications {
		if time.Now().After(p.expires) {
			delete(s.draftVerifications, k)
		}
	}
	s.draftVerifications[token] = draftVerification{digest: d.digest, hostKey: hostKey, keySource: identity.Source, keyFingerprint: identity.Fingerprint, expires: time.Now().Add(5 * time.Minute)}
	return DraftResult{VerificationToken: token, KeySource: identity.Source, JumperName: identity.JumperName}, nil
}
