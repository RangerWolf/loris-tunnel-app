package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"loris-tunnel/internal/model"
)

type SSHResult struct {
	Stdout    string `json:"stdout"`
	Stderr    string `json:"stderr"`
	ExitCode  int    `json:"exitCode"`
	Truncated bool   `json:"truncated"`
}

type outputLimit struct {
	mu        sync.Mutex
	remaining int
	truncated bool
}

func (l *outputLimit) writer(out *strings.Builder) io.Writer {
	return limitedOutput{l, out}
}

type limitedOutput struct {
	limit  *outputLimit
	output *strings.Builder
}

func (w limitedOutput) Write(p []byte) (int, error) {
	w.limit.mu.Lock()
	defer w.limit.mu.Unlock()
	n := min(len(p), w.limit.remaining)
	_, _ = w.output.Write(p[:n])
	w.limit.remaining -= n
	w.limit.truncated = w.limit.truncated || n < len(p)
	return len(p), nil
}

func (s *Service) sshRequest(parent context.Context, id, command string, verify bool) (SSHResult, error) {
	return s.sshRequestTarget(parent, id, "", command, verify)
}

func (s *Service) sshRequestTarget(parent context.Context, id, targetHost, command string, verify bool) (SSHResult, error) {
	start := time.Now()
	result, err := s.runSSHTarget(parent, id, targetHost, command, verify)
	status := "success"
	if err != nil {
		status = err.Error()
	}
	slog.Info("SSH operation", "category", "Gateway", "resource_id", auditResourceID(id), "verification", verify, "dynamic_target", isDynamicTargetRequest(targetHost), "status", status, "duration", time.Since(start))
	return result, err
}

// isDynamicTargetRequest only records whether a target override was supplied;
// the address itself is not written to logs.
func isDynamicTargetRequest(targetHost string) bool {
	return strings.TrimSpace(targetHost) != ""
}

func (s *Service) runSSH(parent context.Context, id, command string, verify bool) (SSHResult, error) {
	return s.runSSHTarget(parent, id, "", command, verify)
}

func (s *Service) runSSHTarget(parent context.Context, id, targetHost, command string, verify bool) (SSHResult, error) {
	s.mu.Lock()
	index := resourceIndex(s.data.Resources, id)
	if s.closed || parent.Err() != nil || index < 0 {
		s.mu.Unlock()
		return SSHResult{}, errors.New("RESOURCE_UNAVAILABLE")
	}
	r := s.data.Resources[index]
	if r.Type != "ssh" || (!verify && !r.Enabled) {
		s.mu.Unlock()
		return SSHResult{}, errors.New("RESOURCE_DISABLED")
	}
	dynamic := isDynamicSSH(r)
	targetHost = strings.TrimSpace(targetHost)
	if dynamic {
		if verify {
			s.mu.Unlock()
			return SSHResult{}, newCodedError("TARGET_HOST_REQUIRED", "dynamic connections are verified with a temporary target through test connection")
		}
		resolvedHost, rerr := resolveDynamicTarget(r, targetHost)
		if rerr != nil {
			s.mu.Unlock()
			return SSHResult{}, rerr
		}
		targetHost = resolvedHost
	} else if targetHost != "" {
		s.mu.Unlock()
		return SSHResult{}, newCodedError("TARGET_HOST_NOT_ALLOWED", "fixed-target SSH connections do not accept target_host")
	}
	p, ok := policyFor(s.data.Policies, r.PolicyID)
	if !ok || p.Type != "ssh" {
		s.mu.Unlock()
		return SSHResult{}, errors.New("POLICY_DENIED")
	}
	var err error
	if !verify {
		command, err = authorizedCommand(p, command)
		if err != nil {
			s.mu.Unlock()
			var denied *PolicyDeniedError
			if errors.As(err, &denied) {
				return SSHResult{}, denied
			}
			return SSHResult{}, errors.New("POLICY_DENIED")
		}
	} else if _, err := s.ensureFingerprintKeyLocked(); err != nil {
		s.mu.Unlock()
		return SSHResult{}, errors.New("VAULT_UNAVAILABLE")
	}
	cfg, err := s.storage.Load()
	if err != nil {
		s.mu.Unlock()
		return SSHResult{}, errors.New("RESOURCE_CHANGED")
	}
	target, chain, fingerprint, err := s.resolve(cfg, r)
	if verify && r.CredentialRoute != "" && r.CredentialRoute != credentialRoute(target, chain) {
		s.mu.Unlock()
		return SSHResult{}, errors.New("PASSWORD_REQUIRED")
	}
	if err != nil || fingerprint == "" || (!verify && !verified(r, fingerprint)) {
		if !verify && err == nil && fingerprint != "" && !verified(r, fingerprint) {
			s.invalidateResourceLocked(r.ID)
		} else if !verify {
			delete(s.verifiedInSession, r.ID)
		}
		s.mu.Unlock()
		return SSHResult{}, errors.New("RESOURCE_CHANGED")
	}
	if dynamic {
		target.RemoteHost = targetHost
	}
	ref := r.CredentialRef
	if ref == "" {
		ref = r.ID
	}
	password := ""
	if r.AuthType == "password" || (r.AuthType == "ssh_key" && r.CredentialRef != "") {
		password, err = s.vault.Get(s.credentialKey(ref))
		if err != nil {
			s.mu.Unlock()
			return SSHResult{}, errors.New("VAULT_UNAVAILABLE")
		}
	}
	concurrent := 0
	for _, request := range s.active {
		if request.resourceID == id {
			concurrent++
		}
	}
	if len(s.active) >= 5 || concurrent >= 2 {
		s.mu.Unlock()
		return SSHResult{}, errors.New("CONCURRENCY_LIMIT")
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(r.TimeoutSeconds)*time.Second)
	reqID := uuid.NewString()
	s.active[reqID] = activeRequest{id, cancel}
	s.work.Add(1)
	go s.watchRequest(ctx, r, fingerprint, cancel)
	s.mu.Unlock()
	defer func() {
		defer s.work.Done()
		cancel()
		s.mu.Lock()
		delete(s.active, reqID)
		s.mu.Unlock()
	}()

	var identity resolvedKey
	if r.AuthType == "ssh_key" {
		mode := canonicalKeySource(r.KeySource)
		pass := password
		if mode == "jumper" {
			pass = ""
		}
		checked, rerr := s.resolveTargetKey(ctx, mode, r.KeyPath, pass, func() ([]model.Jumper, error) { return chain, nil })
		mismatch := rerr == nil && !verify && r.VerifiedKeyFingerprint != "" && (checked.Fingerprint != r.VerifiedKeyFingerprint || checked.Source != r.VerifiedKeySource)
		if rerr != nil || mismatch {
			if !verify {
				return SSHResult{}, errors.New("RESOURCE_CHANGED")
			}
			return SSHResult{}, presentSSHError(rerr, false)
		}
		identity = checked
		password = pass
		if checked.Source == "jumper" {
			expect, expectHost := "", ""
			bypassHost := r.BypassHostVerification
			if !verify {
				expect = r.VerifiedKeyFingerprint
				if dynamic {
					if pin, verifyHost := dynamicTargetPin(r, targetHost); verifyHost {
						// Let the remote script enforce the recorded target key; an
						// empty pin accepts the first presented key (TOFU).
						expectHost = pin
						bypassHost = true
					}
				} else {
					expect, expectHost = r.VerifiedKeyFingerprint, r.SSHHostKey
				}
			}
			out, rerr := s.remoteKey(ctx, chain, "exec", r.KeyPath, r.Username, target.RemoteHost, target.RemotePort, command, expect, expectHost, bypassHost, r.TimeoutSeconds)
			if rerr != nil {
				if !verify {
					return SSHResult{}, publicSSHError(ctx, rerr)
				}
				return SSHResult{}, presentSSHError(rerr, false)
			}
			if verify {
				return SSHResult{}, s.completeVerification(ctx, r, fingerprint, out.HostKey, identity)
			}
			if dynamic {
				if _, verifyHost := dynamicTargetPin(r, targetHost); verifyHost {
					if rerr := s.recordDynamicHostKey(r.ID, fingerprint, targetHost, out.HostKey); rerr != nil {
						slog.Warn("dynamic target host key not recorded", "category", "Gateway", "resource_id", auditResourceID(r.ID), "error", rerr)
					}
				}
			}
			return SSHResult{Stdout: out.Stdout, Stderr: out.Stderr, ExitCode: out.Exit, Truncated: out.Truncated}, nil
		}
	}
	pin := ""
	hopBypass := r.BypassHostVerification
	if !verify {
		if dynamic {
			if recorded, verifyHost := dynamicTargetPin(r, targetHost); verifyHost {
				// TOFU: accept and record the first host key, then pin it.
				pin = recorded
				hopBypass = true
			}
		} else {
			pin = r.SSHHostKey
		}
	}
	connectionCtx, stop := context.WithCancel(ctx)
	defer stop()
	timer := time.AfterFunc(10*time.Second, stop)
	client, closeChain, hostKey, err := s.dialPrepared(connectionCtx, chain, targetHop(target.RemoteHost, target.RemotePort, r.Username, r.AuthType, r.KeyPath, password, hopBypass), pin)
	timer.Stop()
	if err != nil {
		if !verify {
			return SSHResult{}, publicSSHError(ctx, err)
		}
		return SSHResult{}, presentSSHError(err, true)
	}
	defer closeChain()
	if verify {
		return SSHResult{}, s.completeVerification(ctx, r, fingerprint, hostKey, identity)
	}
	if dynamic {
		if _, verifyHost := dynamicTargetPin(r, targetHost); verifyHost {
			if rerr := s.recordDynamicHostKey(r.ID, fingerprint, targetHost, hostKey); rerr != nil {
				return SSHResult{}, publicSSHError(ctx, rerr)
			}
		}
	}
	outcome, err := runSession(ctx, client, command)
	if err != nil {
		return SSHResult{}, publicSSHError(ctx, err)
	}
	return SSHResult{Stdout: outcome.Stdout, Stderr: outcome.Stderr, ExitCode: outcome.Exit, Truncated: outcome.Truncated}, nil
}

// recordDynamicHostKey stores the first host key seen for a dynamic target
// (trust on first use) and rejects later key changes for the same target.
func (s *Service) recordDynamicHostKey(id, fingerprint, host, hostKey string) error {
	if hostKey == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	index := resourceIndex(s.data.Resources, id)
	if index < 0 {
		return errors.New("RESOURCE_CHANGED")
	}
	r := s.data.Resources[index]
	if !isDynamicSSH(r) || !targetAllowed(r, host) {
		return errors.New("RESOURCE_CHANGED")
	}
	cfg, err := s.storage.Load()
	if err != nil {
		return errors.New("RESOURCE_CHANGED")
	}
	if _, _, current, err := s.resolve(cfg, r); err != nil || current != fingerprint {
		return errors.New("RESOURCE_CHANGED")
	}
	if pinned := r.SSHTargetHostKeys[host]; pinned != "" {
		if pinned != hostKey {
			return newCodedError("HOST_KEY_CHANGED", "target host key changed for this dynamic target")
		}
		return nil
	}
	next := s.copyData()
	target := &next.Resources[index]
	if target.SSHTargetHostKeys == nil {
		target.SSHTargetHostKeys = map[string]string{}
	}
	target.SSHTargetHostKeys[host] = hostKey
	if err := s.save(next); err != nil {
		return err
	}
	if fingerprint != "" {
		s.verifiedInSession[r.ID] = fingerprint
	}
	return nil
}

func requestError(ctx context.Context, fallback string) error {
	switch ctx.Err() {
	case context.DeadlineExceeded:
		return errors.New("EXECUTION_TIMEOUT")
	case context.Canceled:
		return errors.New("EXECUTION_CANCELED")
	default:
		return errors.New(fallback)
	}
}

func (s *Service) TestResource(ctx context.Context, id string) (State, error) {
	s.mu.Lock()
	index := resourceIndex(s.data.Resources, id)
	database := index >= 0 && s.data.Resources[index].Type != "ssh"
	s.mu.Unlock()
	var err error
	if database {
		_, err = s.databaseRequest(ctx, id, "test_connection", "", "")
	} else {
		_, err = s.sshRequest(ctx, id, "", true)
	}
	if err != nil {
		return State{}, err
	}
	return s.State()
}

func (s *Service) CheckTunnelDeletion(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.storage.Load()
	if err != nil {
		return err
	}
	for _, tunnel := range cfg.Tunnels {
		if tunnel.ID != id {
			continue
		}
		if slices.ContainsFunc(s.data.Resources, func(r Resource) bool {
			return (r.TunnelRef != "" && r.TunnelRef == tunnel.SyncID) || (r.TunnelRef == "" && r.TunnelID == id)
		}) {
			return fmt.Errorf("tunnel is referenced by a gateway resource")
		}
	}
	return nil
}

func (s *Service) watchRequest(ctx context.Context, r Resource, fingerprint string, cancel context.CancelFunc) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cfg, err := s.storage.Load()
			if err != nil {
				cancel()
				return
			}
			_, _, current, err := s.resolve(cfg, r)
			if err != nil || current != fingerprint {
				cancel()
				return
			}
		}
	}
}

func (s *Service) completeVerification(ctx context.Context, r Resource, fingerprint, hostKey string, id resolvedKey) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.storage.Load()
	if err != nil || ctx.Err() != nil {
		return requestError(ctx, "RESOURCE_CHANGED")
	}
	_, _, current, err := s.resolve(cfg, r)
	index := resourceIndex(s.data.Resources, r.ID)
	if err != nil || current != fingerprint || index < 0 || !reflect.DeepEqual(s.data.Resources[index], r) {
		return errors.New("RESOURCE_CHANGED")
	}
	next := s.copyData()
	next.Resources[index].Fingerprint = current
	next.Resources[index].SSHHostKey = hostKey
	if r.AuthType == "ssh_key" {
		if id.Fingerprint == "" || (id.Source != "local" && id.Source != "jumper") {
			return errors.New("RESOURCE_CHANGED")
		}
		next.Resources[index].VerifiedKeySource = id.Source
		next.Resources[index].VerifiedKeyFingerprint = id.Fingerprint
	} else {
		next.Resources[index].VerifiedKeySource = ""
		next.Resources[index].VerifiedKeyFingerprint = ""
	}
	if err := s.save(next); err != nil {
		return errors.New("VERIFICATION_SAVE_FAILED")
	}
	s.verifiedInSession[r.ID] = current
	return nil
}

func auditResourceID(id string) string {
	if _, err := uuid.Parse(id); err != nil {
		return ""
	}
	return id
}
