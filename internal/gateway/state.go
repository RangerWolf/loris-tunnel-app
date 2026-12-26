// Package gateway keeps MCP authorization local to this device.
package gateway

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/google/uuid"
	"loris-tunnel/internal/cloudsync"
	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/forward"
	"loris-tunnel/internal/model"
)

type Policy struct {
	ID               string              `json:"id" toml:"id"`
	Name             string              `json:"name" toml:"name"`
	Type             string              `json:"type" toml:"type"`
	Mode             string              `json:"mode" toml:"mode"`
	Rules            []string            `json:"rules" toml:"rules"`
	EnabledGroups    []string            `json:"enabledGroups" toml:"enabled_groups,omitempty"`
	CustomCommands   map[string][]string `json:"customCommands,omitempty" toml:"custom_commands,omitempty"`
	CustomCategories []CustomCategory    `json:"customCategories,omitempty" toml:"custom_categories,omitempty"`
	AllowPipeline    bool                `json:"allowPipeline" toml:"allow_pipeline,omitempty"`
	AllowGlob        bool                `json:"allowGlob" toml:"allow_glob,omitempty"`
	AllowStderrMerge bool                `json:"allowStderrMerge" toml:"allow_stderr_merge,omitempty"`
	Preset           bool                `json:"preset,omitempty" toml:"-"`
}

type Resource struct {
	ID                     string            `json:"id" toml:"id"`
	Name                   string            `json:"name" toml:"name"`
	GroupID                int               `json:"groupId,omitempty" toml:"group_id,omitempty"`
	Type                   string            `json:"type" toml:"type"`
	TargetMode             string            `json:"targetMode" toml:"target_mode,omitempty"`
	TargetHost             string            `json:"targetHost" toml:"target_host,omitempty"`
	TargetPort             int               `json:"targetPort" toml:"target_port,omitempty"`
	SSHTargetMode          string            `json:"sshTargetMode,omitempty" toml:"ssh_target_mode,omitempty"`
	SSHTargetScope         string            `json:"sshTargetScope,omitempty" toml:"ssh_target_scope,omitempty"`
	SSHTargetCIDRs         []string          `json:"sshTargetCidrs,omitempty" toml:"ssh_target_cidrs,omitempty"`
	SSHTargetHostKeys      map[string]string `json:"-" toml:"ssh_target_host_keys,omitempty"`
	JumperRefs             []string          `json:"jumperRefs" toml:"jumper_refs,omitempty"`
	TunnelID               int               `json:"tunnelId" toml:"tunnel_id"`
	TunnelRef              string            `json:"-" toml:"tunnel_ref"`
	PolicyID               string            `json:"policyId" toml:"policy_id"`
	Enabled                bool              `json:"enabled" toml:"enabled"`
	Username               string            `json:"username" toml:"username"`
	AuthType               string            `json:"authType" toml:"auth_type"`
	KeyPath                string            `json:"keyPath" toml:"key_path"`
	KeySource              string            `json:"keySource,omitempty" toml:"key_source,omitempty"`
	BypassHostVerification bool              `json:"bypassHostVerification,omitempty" toml:"bypass_host_verification,omitempty"`
	Database               string            `json:"database" toml:"database"`
	CLIPath                string            `json:"cliPath" toml:"cli_path,omitempty"`
	TLS                    bool              `json:"tls" toml:"tls"`
	TimeoutSeconds         int               `json:"timeoutSeconds" toml:"timeout_seconds"`
	MaxRows                int               `json:"maxRows" toml:"max_rows"`
	SSHHostKey             string            `json:"-" toml:"ssh_host_key,omitempty"`
	VerifiedKeySource      string            `json:"-" toml:"verified_key_source,omitempty"`
	VerifiedKeyFingerprint string            `json:"-" toml:"verified_key_fingerprint,omitempty"`
	Fingerprint            string            `json:"-" toml:"verified_fingerprint"`
	CredentialRoute        string            `json:"-" toml:"credential_route,omitempty"`
	CredentialRef          string            `json:"-" toml:"credential_ref,omitempty"`
}

// BoundTunnelRoute is an optional precondition on a database draft. It
// guards the interval between editing a route and testing or saving credentials.
type BoundTunnelRoute struct {
	RemoteHost string `json:"remoteHost"`
	RemotePort int    `json:"remotePort"`
	JumperIDs  []int  `json:"jumperIds"`
}

func (r *BoundTunnelRoute) matches(t model.Tunnel) bool {
	return r == nil || (r.RemoteHost == t.RemoteHost && r.RemotePort == t.RemotePort && slices.Equal(r.JumperIDs, t.JumperIDs))
}

type ResourceInput struct {
	Resource
	Password            string            `json:"password"`
	ClearPassword       bool              `json:"clearPassword,omitempty"`
	JumperIDs           []int             `json:"jumperIds"`
	VerificationToken   string            `json:"verificationToken"`
	AnyTargetConfirmed  bool              `json:"anyTargetConfirmed"`
	TestTargetHost      string            `json:"testTargetHost"`
	ExpectedTunnelRoute *BoundTunnelRoute `json:"expectedTunnelRoute,omitempty"`
}

// ResolveDuplicateInput resolves legacy duplicate database Agent bindings on a
// single SSH local tunnel by keeping one chosen resource and removing the rest.
type ResolveDuplicateInput struct {
	TunnelID    int      `json:"tunnelId"`
	KeepID      string   `json:"keepId"`
	ExpectedIDs []string `json:"expectedIds"`
}

// RebindInput migrates an existing legacy direct database connection onto an
// SSH local tunnel without deleting and recreating the resource. The caller
// must have verified the new bound configuration through TestDraft and pass
// the matching token; the resource ID and security policy are preserved and
// access stays disabled until explicitly allowed.
type RebindInput struct {
	ID                 string `json:"id"`
	TunnelID           int    `json:"tunnelId"`
	ExpectedTargetHost string `json:"expectedTargetHost"`
	ExpectedTargetPort int    `json:"expectedTargetPort"`
	Password           string `json:"password"`
	VerificationToken  string `json:"verificationToken"`
}

type ResourceView struct {
	ResolvedHost string `json:"resolvedHost"`
	ResolvedPort int    `json:"resolvedPort"`
	Resource
	JumperIDs           []int    `json:"jumperIds"`
	JumperNames         []string `json:"jumperNames"`
	TunnelName          string   `json:"tunnelName"`
	Address             string   `json:"address"`
	HasSavedPassword    bool     `json:"hasSavedPassword"`
	Verified            bool     `json:"verified"`
	VerificationPending bool     `json:"verificationPending,omitempty"`
	Problem             string   `json:"problem,omitempty"`
}

type TunnelOption struct {
	ID          int      `json:"id"`
	Name        string   `json:"name"`
	Address     string   `json:"address"`
	RemoteHost  string   `json:"remoteHost"`
	RemotePort  int      `json:"remotePort"`
	JumperIDs   []int    `json:"jumperIds"`
	JumperNames []string `json:"jumperNames"`
}

type MCPSettings struct {
	Enabled bool `json:"enabled" toml:"enabled"`
	Port    int  `json:"port" toml:"port"`
}

type persisted struct {
	ToolPermissions           ToolPermissions `toml:"tool_permissions"`
	ViewTunnelsDefaultPending bool            `toml:"view_tunnels_default_pending,omitempty"`
	Version                   int             `toml:"version"`
	Resources                 []Resource      `toml:"resources"`
	Policies                  []Policy        `toml:"security_policies"`
	MCP                       MCPSettings     `toml:"mcp"`
	DefaultsInitialized       bool            `toml:"defaults_initialized"`
}

type State struct {
	ToolPermissions           ToolPermissions `json:"toolPermissions"`
	ViewTunnelsDefaultPending bool            `json:"viewTunnelsDefaultPending,omitempty"`
	ReadonlyGroups            []ReadonlyGroup `json:"readonlyGroups"`
	DBReadonlyGroups          []ReadonlyGroup `json:"dbReadonlyGroups"`
	Resources                 []ResourceView  `json:"resources"`
	Policies                  []Policy        `json:"policies"`
	Jumpers                   []JumperOption  `json:"jumpers"`
	Tunnels                   []TunnelOption  `json:"tunnels"`
	MCP                       MCPSettings     `json:"mcp"`
	Running                   bool            `json:"running"`
	MCPStarting               bool            `json:"mcpStarting,omitempty"`
	MCPError                  string          `json:"mcpError,omitempty"`
	Environment               string          `json:"environment"`
	DefaultsInitialized       bool            `json:"defaultsInitialized"`
	DefaultsError             string          `json:"defaultsError,omitempty"`
}

type Service struct {
	desktop            Desktop
	toolCalls          map[*toolCall]struct{}
	work               sync.WaitGroup
	mu                 sync.Mutex
	storage            *conf.Storage
	vault              cloudsync.Vault
	path               string
	environment        string
	data               persisted
	defaultsError      string
	server             *mcpRuntime
	mcpStarting        bool
	mcpError           string
	mcpStartGen        uint64
	onSSHCreated       func()
	onStateChanged     func()
	verifiedInSession  map[string]string
	active             map[string]activeRequest
	closed             bool
	draftVerifications map[string]draftVerification
	cliCache           map[string]CLIReport
	policyDrafts       map[string]*policyDraft
	policyDraftClosed  map[string]closedPolicyDraft
	policyDraftResults map[string]completedPolicyDraft
	traffic            *forward.TrafficCounter
}

type activeRequest struct {
	resourceID string
	cancel     context.CancelFunc
}

// OnSSHCreated notifies the desktop when an MCP client adds a connection.
func (s *Service) OnSSHCreated(notify func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onSSHCreated = notify
}

// OnStateChanged notifies the desktop when async MCP startup/recovery finishes
// or the MCP listener exits unexpectedly.
func (s *Service) OnStateChanged(notify func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onStateChanged = notify
}

func (s *Service) notifyStateChanged() {
	s.mu.Lock()
	cb := s.onStateChanged
	s.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (s *Service) ensureFingerprintKeyLocked() (string, error) {
	if s.vault == nil {
		return "", cloudsync.ErrVaultUnavailable
	}
	key, err := s.vault.Get(s.credentialKey("fingerprint"))
	if err == nil && key != "" {
		return key, nil
	}
	if err != nil && !cloudsync.IsVaultNotFound(err) {
		return "", err
	}
	key = randomSecret()
	if err := s.vault.Set(s.credentialKey("fingerprint"), key); err != nil {
		return "", err
	}
	return key, nil
}

func New(storage *conf.Storage, vault cloudsync.Vault, path, environment string) (*Service, error) {
	s := &Service{
		storage:           storage,
		vault:             vault,
		path:              path,
		environment:       environment,
		active:            map[string]activeRequest{},
		verifiedInSession: map[string]string{},
		traffic:           &forward.TrafficCounter{},
	}
	// Fresh installs defer the viewTunnels default until first MCP enable so
	// New() never touches the OS credential store on cold startup.
	s.data = persisted{
		ToolPermissions:           ToolPermissions{ViewTunnels: false, SSH: true, Database: true},
		ViewTunnelsDefaultPending: true,
		Version:                   1,
		MCP:                       MCPSettings{Port: 18765},
	}
	var stored persisted
	meta, err := toml.DecodeFile(path, &stored)
	if err == nil {
		if stored.Version != 1 {
			return nil, fmt.Errorf("unsupported gateway config version: %d", stored.Version)
		}
		// Upgrades retain existing capabilities, never grant new ones to existing tokens.
		if !meta.IsDefined("tool_permissions") {
			stored.ToolPermissions = ToolPermissions{SSH: true, Database: true}
			stored.ViewTunnelsDefaultPending = false
		}
		s.data = stored
		if !meta.IsDefined("defaults_initialized") {
			s.data.DefaultsInitialized = true
		}
		if normalizePresetNames(s.data.Policies) {
			if err := s.save(s.data); err != nil {
				return nil, fmt.Errorf("normalize preset policy names: %w", err)
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("load gateway config: %w", err)
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := s.initializeDefaults(ctx); err != nil {
			s.defaultsError = err.Error()
		}
	}
	if s.data.MCP.Port == 0 {
		s.data.MCP.Port = 18765
	}
	return s, nil
}

func (s *Service) save(next persisted) error {
	if s.closed {
		return errors.New("gateway unavailable")
	}
	raw, err := toml.Marshal(next)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(s.path), 0700); err != nil {
		return err
	}
	if err = conf.WritePrivateAtomic(s.path, raw); err != nil {
		return err
	}
	s.data = next
	return nil
}

func (s *Service) copyData() persisted {
	next := s.data
	next.Resources = make([]Resource, len(s.data.Resources))
	for i, r := range s.data.Resources {
		next.Resources[i] = cloneResource(r)
	}
	next.Policies = make([]Policy, len(s.data.Policies))
	for i, p := range s.data.Policies {
		next.Policies[i] = clonePolicy(p)
	}
	return next
}

func (s *Service) credentialKey(id string) string {
	return "loris-gateway:" + s.environment + ":" + id
}

func eligible(t model.Tunnel) bool {
	return t.ProviderName() == model.ProviderSSH && (t.Mode == "local" || t.Mode == "") && t.RemoteHost != "" && t.RemotePort > 0 && len(t.JumperIDs) > 0
}

func resolveTunnelJumpers(cfg *conf.Config, t model.Tunnel) ([]model.Jumper, error) {
	if !eligible(t) {
		return nil, errors.New("associated SSH local tunnel is missing or invalid")
	}
	chain := make([]model.Jumper, 0, len(t.JumperIDs))
	seen := map[int]bool{}
	for _, id := range t.JumperIDs {
		if seen[id] {
			return nil, errors.New("duplicate jumper in tunnel")
		}
		seen[id] = true
		count := 0
		var selected model.Jumper
		for _, j := range cfg.Jumpers {
			if j.ID == id {
				selected = j
				count++
			}
		}
		if count != 1 || selected.NeedsCredentials {
			return nil, errors.New("associated SSH jumper is missing or requires credentials")
		}
		chain = append(chain, selected)
	}
	return chain, nil
}

func (s *Service) resolveStructure(cfg *conf.Config, r Resource) (model.Tunnel, []model.Jumper, error) {
	if r.TargetMode == "direct" {
		return s.resolveDirectStructure(cfg, r)
	}
	if r.TargetMode != "" || r.SSHTargetMode != "" || len(r.JumperRefs) != 0 || r.TargetHost != "" || r.TargetPort != 0 {
		return model.Tunnel{}, nil, errors.New("invalid connection mode")
	}
	var target model.Tunnel
	count := 0
	for _, t := range cfg.Tunnels {
		if r.TunnelRef != "" && t.SyncID == r.TunnelRef || r.TunnelRef == "" && t.ID == r.TunnelID {
			target = t
			count++
		}
	}
	if count != 1 || !eligible(target) {
		return target, nil, errors.New("associated SSH local tunnel is missing or invalid")
	}
	chain, err := resolveTunnelJumpers(cfg, target)
	if err != nil {
		return target, nil, err
	}
	return target, chain, nil
}

func (s *Service) resolve(cfg *conf.Config, r Resource) (model.Tunnel, []model.Jumper, string, error) {
	if r.TargetMode == "direct" {
		return s.resolveDirect(cfg, r)
	}
	target, chain, err := s.resolveStructure(cfg, r)
	if err != nil {
		return target, nil, "", err
	}
	// Fingerprint the security-relevant destination and identity, not UI or runtime state.
	type hop struct {
		SyncID, Host, User, AuthType, KeyPath, AgentSocketPath, Password, HostKeyAlgorithms string
		Port                                                                                int
		Bypass                                                                              bool
	}
	var hops []hop
	for _, j := range chain {
		hops = append(hops, hop{j.SyncID, j.Host, j.User, j.AuthType, j.KeyPath, j.AgentSocketPath, j.Password, j.HostKeyAlgorithms, j.Port, j.BypassHostVerification})
	}
	raw, _ := json.Marshal(struct {
		Ref, Host string
		Port      int
		Hops      []hop
	}{target.SyncID, target.RemoteHost, target.RemotePort, hops})
	key, err := s.vault.Get(s.credentialKey("fingerprint"))
	if err != nil || key == "" {
		return target, chain, "", nil
	}
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(raw)
	// Invalidate old driver-based authorizations and bind CLI selection to verification.
	if r.Type != "ssh" {
		cli, err := databaseCLIForPort(r, target.RemotePort)
		if err != nil {
			return target, chain, "", err
		}
		mac.Write([]byte("\x00jumper-cli-v1\x00" + r.Type + "\x00" + cli))
	}
	return target, chain, hex.EncodeToString(mac.Sum(nil)), nil
}

func policyFor(policies []Policy, id string) (Policy, bool) {
	for _, p := range policies {
		if p.ID == id {
			return p, true
		}
	}
	return Policy{}, false
}
func resourceIndex(resources []Resource, id string) int {
	for i, r := range resources {
		if r.ID == id {
			return i
		}
	}
	return -1
}
func policyType(kind string) string {
	if kind == "ssh" {
		return "ssh"
	}
	return "sql"
}

func (s *Service) stateLocked() (State, error) {
	cfg, err := s.storage.Load()
	if err != nil {
		return State{}, err
	}
	policies := make([]Policy, len(s.data.Policies))
	for i, p := range s.data.Policies {
		marked := markPolicyPreset(clonePolicy(p))
		if marked.Type == "sql" && len(marked.EnabledGroups) == 0 {
			marked.EnabledGroups = effectiveDBGroups(marked)
		}
		policies[i] = marked
	}
	out := State{
		ToolPermissions:           s.data.ToolPermissions,
		ViewTunnelsDefaultPending: s.data.ViewTunnelsDefaultPending,
		ReadonlyGroups:            slices.Clone(readonlyGroups),
		DBReadonlyGroups:          slices.Clone(dbReadonlyGroups),
		Resources:                 []ResourceView{},
		Policies:                  policies,
		Tunnels:                   []TunnelOption{},
		MCP:                       s.data.MCP,
		Running:                   s.server != nil,
		MCPStarting:               s.mcpStarting,
		MCPError:                  s.mcpError,
		Environment:               s.environment,
		DefaultsInitialized:       s.data.DefaultsInitialized,
		DefaultsError:             s.defaultsError,
	}
	next := s.copyData()
	changed := false
	for _, t := range cfg.Tunnels {
		if !eligible(t) {
			continue
		}
		chain, err := resolveTunnelJumpers(cfg, t)
		if err != nil {
			continue
		}
		jumperIDs := make([]int, 0, len(chain))
		jumperNames := make([]string, 0, len(chain))
		for _, j := range chain {
			jumperIDs = append(jumperIDs, j.ID)
			jumperNames = append(jumperNames, j.Name)
		}
		out.Tunnels = append(out.Tunnels, TunnelOption{
			ID:          t.ID,
			Name:        t.Name,
			Address:     net.JoinHostPort(t.RemoteHost, strconv.Itoa(t.RemotePort)),
			RemoteHost:  t.RemoteHost,
			RemotePort:  t.RemotePort,
			JumperIDs:   jumperIDs,
			JumperNames: jumperNames,
		})
	}
	for _, j := range cfg.Jumpers {
		if j.NeedsCredentials {
			continue
		}
		out.Jumpers = append(out.Jumpers, JumperOption{j.ID, j.SyncID, j.Name, net.JoinHostPort(j.Host, strconv.Itoa(j.Port))})
	}
	for i, r := range next.Resources {
		// Ordinary State() reads never touch the OS credential store.
		t, chain, e := s.resolveStructure(cfg, r)
		r.TunnelID = t.ID
		v := ResourceView{
			Resource:         r,
			TunnelName:       t.Name,
			Address:          net.JoinHostPort(t.RemoteHost, strconv.Itoa(t.RemotePort)),
			ResolvedHost:     t.RemoteHost,
			ResolvedPort:     t.RemotePort,
			HasSavedPassword: r.CredentialRef != "",
		}
		for _, j := range chain {
			v.JumperIDs = append(v.JumperIDs, j.ID)
			v.JumperNames = append(v.JumperNames, j.Name)
		}
		p, ok := policyFor(next.Policies, r.PolicyID)
		structuralProblem := ""
		if r.Type != "ssh" && !databaseAvailable(r.Type) {
			structuralProblem = "database type unavailable in CLI mode"
		} else if e != nil {
			structuralProblem = e.Error()
		} else if !ok || p.Type != policyType(r.Type) {
			structuralProblem = "security policy is missing or incompatible"
		}
		if structuralProblem != "" {
			v.Problem = structuralProblem
			v.Verified = false
			if r.Enabled || r.Fingerprint != "" {
				next.Resources[i].Enabled = false
				next.Resources[i].Fingerprint = ""
				next.Resources[i].SSHHostKey = ""
				v.Enabled = false
				v.Verified = false
				changed = true
				delete(s.verifiedInSession, r.ID)
				s.cancelResource(r.ID)
			}
		} else if r.Fingerprint == "" {
			v.Verified = false
			v.Problem = "connection verification required"
			if r.Enabled {
				next.Resources[i].Enabled = false
				v.Enabled = false
				changed = true
				s.cancelResource(r.ID)
			}
		} else if s.verifiedInSession[r.ID] == r.Fingerprint {
			v.Verified = true
		} else {
			// Stored fingerprint exists on disk but has not been cryptographically
			// re-verified in this session yet (vault not unlocked). Preserve saved
			// authorization without clearing disk state or prompting Keychain.
			v.Verified = false
			v.VerificationPending = true
		}
		out.Resources = append(out.Resources, v)
	}
	if changed {
		if err = s.save(next); err != nil {
			return State{}, err
		}
	}
	return out, nil
}

// isResourceCurrentlyVerified performs live cryptographic verification of a
// resource against the current config and vault (matching agentResources and
// execution paths). Never trusts disk Fingerprint alone.
func (s *Service) isResourceCurrentlyVerified(cfg *conf.Config, r Resource) (bool, string) {
	if cfg == nil || r.Fingerprint == "" {
		return false, "connection verification required"
	}
	_, _, current, err := s.resolve(cfg, r)
	if err != nil {
		return false, err.Error()
	}
	if !verified(r, current) {
		return false, "connection verification required"
	}
	return true, ""
}

// SuspendTunnelAuthorization pauses active requests and clears in-session
// verification cache for resources bound to tunnelID without wiping disk
// Enabled/Fingerprint fields. Used during a running tunnel restart so a
// rollback can safely preserve the original authorization.
func (s *Service) SuspendTunnelAuthorization(tunnelID int) {
	if tunnelID <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.storage.Load()
	if err != nil {
		return
	}
	var tunnel model.Tunnel
	found := false
	for _, t := range cfg.Tunnels {
		if t.ID == tunnelID {
			tunnel = t
			found = true
			break
		}
	}
	if !found {
		return
	}
	for _, r := range s.data.Resources {
		if boundTunnelMatches(r, tunnel) {
			delete(s.verifiedInSession, r.ID)
			s.cancelResource(r.ID)
		}
	}
}

// RefreshAuthorization invalidates only the resources affected by desktop
// tunnel/jumper/cloud-sync mutations without prompting the OS credential store
// when no resources have been verified in this session (e.g. MCP off).
func (s *Service) RefreshAuthorization() (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cfg, err := s.storage.Load()
	if err != nil {
		clear(s.verifiedInSession)
		s.cancelResource("")
		return s.stateLocked()
	}
	for _, r := range s.data.Resources {
		if _, _, structErr := s.resolveStructure(cfg, r); structErr != nil {
			delete(s.verifiedInSession, r.ID)
			s.cancelResource(r.ID)
			continue
		}
		cachedFP := s.verifiedInSession[r.ID]
		if cachedFP == "" {
			continue
		}
		_, _, current, resolveErr := s.resolve(cfg, r)
		if resolveErr == nil && current != "" && current == cachedFP && verified(r, current) {
			continue
		}
		if resolveErr == nil && current != "" && !verified(r, current) {
			s.invalidateResourceLocked(r.ID)
		} else {
			delete(s.verifiedInSession, r.ID)
			s.cancelResource(r.ID)
		}
	}
	return s.stateLocked()
}
func (s *Service) State() (State, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.stateLocked() }

func (s *Service) SavePolicy(input Policy) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if isSystemPolicyID(input.ID) {
		return State{}, errors.New("PRESET_READONLY")
	}
	next := s.copyData()
	creating := input.ID == ""
	existingMode := ""
	if creating {
		input.ID = uuid.NewString()
	} else {
		idx := slices.IndexFunc(next.Policies, func(p Policy) bool { return p.ID == input.ID })
		if idx < 0 {
			return State{}, errors.New("policy not found")
		}
		if next.Policies[idx].Type != input.Type {
			return State{}, errors.New("policy type cannot be changed")
		}
		existingMode = next.Policies[idx].Mode
	}
	// The command allowlist mode is a legacy mode: existing allowlist policies
	// stay editable, but new policies or mode switches cannot select it.
	if input.Mode == "allowlist" && existingMode != "allowlist" {
		return State{}, newCodedError("POLICY_MODE_UNSUPPORTED", "the command allowlist mode is no longer available; use a read-only policy with custom categories")
	}
	normalized, err := normalizePolicy(input, s.data.Policies, creating)
	if err != nil {
		return State{}, err
	}
	if creating {
		next.Policies = append(next.Policies, normalized)
	} else {
		idx := slices.IndexFunc(next.Policies, func(p Policy) bool { return p.ID == normalized.ID })
		next.Policies[idx] = normalized
	}
	if err := s.save(next); err != nil {
		return State{}, err
	}
	for _, r := range next.Resources {
		if r.PolicyID == normalized.ID {
			s.cancelResource(r.ID)
		}
	}
	return s.stateLocked()
}

func (s *Service) DeletePolicy(id string) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if isSystemPolicyID(id) {
		return State{}, errors.New("PRESET_READONLY")
	}
	for _, r := range s.data.Resources {
		if r.PolicyID == id {
			return State{}, errors.New("policy is in use")
		}
	}
	next := s.copyData()
	idx := slices.IndexFunc(next.Policies, func(p Policy) bool { return p.ID == id })
	if idx < 0 {
		return State{}, errors.New("policy not found")
	}
	next.Policies = slices.Delete(next.Policies, idx, idx+1)
	if err := s.save(next); err != nil {
		return State{}, err
	}
	return s.stateLocked()
}

func normalizeResource(r *Resource, policies []Policy) error {
	r.Name = strings.TrimSpace(r.Name)
	r.Username = strings.TrimSpace(r.Username)
	if r.GroupID < 0 {
		r.GroupID = 0
	}
	if r.Name == "" || len(r.Name) > 100 || (r.Username == "" && !databaseOptionalUsername(r.Type)) {
		return errors.New("resource name and username are required")
	}
	if r.Type != "ssh" && !databaseAvailable(r.Type) {
		return errors.New("unsupported resource type")
	}
	if r.Type != "ssh" {
		r.CLIPath = strings.TrimSpace(r.CLIPath)
		if r.CLIPath != "" && !validDatabaseCLIName(r.Type, r.CLIPath) {
			return errors.New("invalid database CLI path")
		}
		if _, err := databaseCLI(*r); err != nil {
			return err
		}
	} else {
		r.CLIPath = ""
	}
	p, ok := policyFor(policies, r.PolicyID)
	if !ok || p.Type != policyType(r.Type) {
		return errors.New("invalid security policy")
	}
	if r.Type == "ssh" && !slices.Contains([]string{"ssh_key", "ssh_agent", "password"}, r.AuthType) {
		return errors.New("invalid SSH authentication")
	}
	if r.Type == "ssh" && r.AuthType == "ssh_key" && strings.TrimSpace(r.KeyPath) == "" {
		return errors.New("SSH key path is required")
	}
	if r.Type != "ssh" || r.AuthType != "ssh_key" {
		r.KeySource = ""
	} else {
		switch strings.TrimSpace(r.KeySource) {
		case "", "auto", "local", "jumper":
			r.KeySource = strings.TrimSpace(r.KeySource)
			r.KeyPath = strings.TrimSpace(r.KeyPath)
		default:
			return errors.New("invalid key source")
		}
	}
	if r.TimeoutSeconds == 0 {
		if r.Type == "ssh" {
			r.TimeoutSeconds = 30
		} else {
			r.TimeoutSeconds = 120
		}
	}
	if r.TimeoutSeconds < 1 || r.TimeoutSeconds > 600 {
		return errors.New("timeout must be 1–600 seconds")
	}
	if r.MaxRows == 0 {
		r.MaxRows = 1000
	}
	if r.MaxRows < 1 || r.MaxRows > 10000 {
		return errors.New("max rows must be 1–10000")
	}
	r.TargetHost = strings.TrimSpace(r.TargetHost)
	if r.Type != "ssh" {
		r.SSHTargetMode = ""
		r.SSHTargetScope = ""
		r.SSHTargetCIDRs = nil
		r.SSHTargetHostKeys = nil
		return nil
	}
	return normalizeSSHTarget(r)
}

func (s *Service) SaveResource(input ResourceInput) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveResourceLocked(input)
}

func (s *Service) ClearGroup(groupID int) error {
	if groupID <= 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.copyData()
	changed := false
	for i := range next.Resources {
		if next.Resources[i].GroupID == groupID {
			next.Resources[i].GroupID = 0
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.save(next)
}

func (s *Service) saveResourceLocked(input ResourceInput) (State, error) {
	r := input.Resource
	if err := normalizeResource(&r, s.data.Policies); err != nil {
		return State{}, err
	}
	next := s.copyData()
	idx := resourceIndex(next.Resources, r.ID)
	if r.ID != "" && idx < 0 {
		return State{}, errors.New("resource not found")
	}
	for _, old := range next.Resources {
		if old.ID != r.ID && strings.EqualFold(old.Name, r.Name) {
			return State{}, errors.New("resource name already exists")
		}
	}
	if idx >= 0 && next.Resources[idx].Type != r.Type {
		return State{}, errors.New("connection type cannot change")
	}
	// New database connections must be bound to an SSH local tunnel. Existing
	// legacy direct databases remain readable and editable in place, but the
	// binding cannot be created or converted through the generic save path.
	if r.Type != "ssh" && r.TargetMode == "direct" && (idx < 0 || next.Resources[idx].TargetMode != "direct") {
		return State{}, errors.New("new database connections must be bound to an SSH local tunnel")
	}
	cfg, err := s.storage.Load()
	if err != nil {
		return State{}, err
	}
	input.Resource = r
	if isDynamicSSH(r) && r.SSHTargetScope == sshTargetScopeAny {
		previousAny := idx >= 0 && isDynamicSSH(next.Resources[idx]) && next.Resources[idx].SSHTargetScope == sshTargetScopeAny
		if !previousAny && !input.AnyTargetConfirmed {
			return State{}, newCodedError("ANY_TARGET_CONFIRMATION_REQUIRED", "explicit local confirmation is required to allow any target")
		}
	}
	proof, err := s.consumeDraftVerification(cfg, input)
	if err != nil {
		return State{}, err
	}
	if idx < 0 {
		r.ID = uuid.NewString()
	}
	if r.TargetMode == "direct" {
		cfg, err = s.prepareDirect(cfg, &r, input.JumperIDs)
		if err != nil {
			return State{}, err
		}
	} else {
		if r.TargetMode != "" || len(input.JumperIDs) > 0 || len(r.JumperRefs) > 0 || r.TargetHost != "" || r.TargetPort != 0 {
			return State{}, errors.New("INVALID_TARGET")
		}
		var selected model.Tunnel
		found := false
		for _, t := range cfg.Tunnels {
			if t.ID == r.TunnelID && eligible(t) {
				selected = t
				found = true
				break
			}
		}
		if !found {
			return State{}, errors.New("select an SSH local tunnel")
		}
		if !input.ExpectedTunnelRoute.matches(selected) {
			return State{}, errors.New("RESOURCE_CHANGED")
		}
		if _, err := resolveTunnelJumpers(cfg, selected); err != nil {
			return State{}, err
		}
		if idx >= 0 {
			old := next.Resources[idx]
			if old.TargetMode != "" || old.TunnelRef != "" && selected.SyncID != old.TunnelRef || old.TunnelRef == "" && old.TunnelID != selected.ID {
				return State{}, errors.New("RESOURCE_CHANGED")
			}
		}
		if selected.SyncID == "" {
			ref := uuid.NewString()
			cfg, err = s.storage.Update(func(c *conf.Config) error {
				for i, t := range c.Tunnels {
					if t.ID == selected.ID && eligible(t) {
						if !input.ExpectedTunnelRoute.matches(t) {
							return errors.New("RESOURCE_CHANGED")
						}
						if t.SyncID == "" {
							c.Tunnels[i].SyncID = ref
						}
						return nil
					}
				}
				return errors.New("tunnel changed; select again")
			})
			if err != nil {
				return State{}, err
			}
			for _, t := range cfg.Tunnels {
				if t.ID == selected.ID {
					selected = t
					break
				}
			}
		}
		r.TunnelRef = selected.SyncID
		if r.Type != "ssh" {
			if err := ensureSingleBoundDatabase(next.Resources, selected, r.ID); err != nil {
				return State{}, err
			}
		}
	}
	target, chain, err := s.resolveStructure(cfg, r)
	if err != nil {
		return State{}, err
	}
	r.CredentialRoute = credentialRoute(target, chain)
	r.Enabled = false
	r.Fingerprint = ""
	r.SSHHostKey = ""
	r.VerifiedKeySource = ""
	r.VerifiedKeyFingerprint = ""
	var previousRef string
	var oldResource Resource
	identityUnchanged := false
	if idx >= 0 {
		oldResource = next.Resources[idx]
		if isDynamicSSH(r) && isDynamicSSH(oldResource) {
			// Target host key pins are runtime trust state; keep them across edits.
			r.SSHTargetHostKeys = cloneResource(oldResource).SSHTargetHostKeys
		}
		previousRef = oldResource.CredentialRef
		if previousRef == "" && oldResource.Type == "ssh" && oldResource.AuthType == "password" {
			previousRef = r.ID
		}
		identityUnchanged = input.Password == "" && !input.ClearPassword && sameCredentialContext(oldResource, r) && oldResource.CredentialRoute == r.CredentialRoute
	}
	r.CredentialRef = previousRef
	if r.Type == "ssh" && r.AuthType == "ssh_agent" {
		r.CredentialRef = ""
	} else if input.ClearPassword && input.Password == "" {
		r.CredentialRef = ""
	} else if idx >= 0 && (r.Type != "ssh" || (r.Type == "ssh" && r.AuthType == "ssh_key")) {
		r.CredentialRef = oldResource.CredentialRef
	}
	if idx >= 0 {
		if !sameCredentialContext(oldResource, r) || oldResource.CredentialRoute != r.CredentialRoute {
			r.CredentialRef = ""
			if input.Password == "" && ((r.Type == "ssh" && r.AuthType == "password") || (r.Type != "ssh" && oldResource.CredentialRef != "" && !input.ClearPassword)) {
				return State{}, errors.New("password required for changed target")
			}
		}
	}
	if r.Type == "ssh" && r.AuthType == "ssh_key" && canonicalKeySource(r.KeySource) == "jumper" {
		input.Password = ""
		r.CredentialRef = ""
	}
	needsPassword := (r.Type == "ssh" && r.AuthType == "password") || (r.Type != "ssh" && r.CredentialRef != "")
	if needsPassword && input.Password == "" {
		if previousRef == "" {
			return State{}, errors.New("PASSWORD_REQUIRED")
		}
		if !identityUnchanged || oldResource.Fingerprint == "" {
			existing, e := s.vault.Get(s.credentialKey(previousRef))
			if e != nil {
				if cloudsync.IsVaultDenied(e) {
					return State{}, errors.New("VAULT_DENIED")
				}
				if cloudsync.IsVaultUnavailable(e) {
					return State{}, errors.New("VAULT_UNAVAILABLE")
				}
				return State{}, errors.New("password is required")
			}
			if existing == "" {
				return State{}, errors.New("password is required")
			}
		}
	}
	if input.Password != "" && (r.Type != "ssh" || r.AuthType != "ssh_agent") {
		r.CredentialRef = uuid.NewString()
		if err = s.vault.Set(s.credentialKey(r.CredentialRef), input.Password); err != nil {
			return State{}, errors.New("save credential failed")
		}
	}
	if proof != nil {
		if r.Type == "ssh" && r.AuthType == "ssh_key" {
			mode := canonicalKeySource(r.KeySource)
			pass := input.Password
			if mode == "jumper" {
				pass = ""
			}
			chainCopy := slices.Clone(chain)
			path := r.KeyPath
			timeout := time.Duration(r.TimeoutSeconds) * time.Second
			wantSrc, wantFP := proof.keySource, proof.keyFingerprint
			revision := policyStateRevision(s.data)
			s.mu.Unlock()
			checkCtx, cancel := context.WithTimeout(context.Background(), timeout)
			id, kerr := s.resolveTargetKey(checkCtx, mode, path, pass, func() ([]model.Jumper, error) { return chainCopy, nil })
			cancel()
			s.mu.Lock()
			if kerr != nil || policyStateRevision(s.data) != revision || wantFP == "" || id.Source != wantSrc || id.Fingerprint != wantFP {
				if r.CredentialRef != "" && r.CredentialRef != previousRef {
					_ = s.vault.Delete(s.credentialKey(r.CredentialRef))
				}
				return State{}, errors.New("RESOURCE_CHANGED")
			}
		}
		if _, err = s.ensureFingerprintKeyLocked(); err == nil {
			_, _, r.Fingerprint, err = s.resolve(cfg, r)
		}
		if err != nil || r.Fingerprint == "" {
			if r.CredentialRef != "" && r.CredentialRef != previousRef {
				_ = s.vault.Delete(s.credentialKey(r.CredentialRef))
			}
			return State{}, errors.New("VERIFICATION_SAVE_FAILED")
		}
		if !isDynamicSSH(r) {
			// Dynamic connections verify each target host independently at execution time.
			r.SSHHostKey = proof.hostKey
		}
		if r.Type == "ssh" && r.AuthType == "ssh_key" {
			r.VerifiedKeySource = proof.keySource
			r.VerifiedKeyFingerprint = proof.keyFingerprint
		}
		if identityUnchanged && oldResource.Enabled {
			r.Enabled = true
		}
	}
	verifiedNow := r.Fingerprint != ""
	if isDynamicSSH(r) && !verifiedNow {
		// Dynamic connections have no fixed target to test; the access
		// configuration is fingerprinted directly so they can be allowed
		// without a temporary test target. Each target host key is verified at
		// execution time.
		if identityUnchanged && oldResource.Fingerprint != "" {
			r.Enabled = oldResource.Enabled
			r.Fingerprint = oldResource.Fingerprint
			r.VerifiedKeySource = oldResource.VerifiedKeySource
			r.VerifiedKeyFingerprint = oldResource.VerifiedKeyFingerprint
			verifiedNow = s.verifiedInSession[oldResource.ID] != "" && s.verifiedInSession[oldResource.ID] == oldResource.Fingerprint
		} else {
			if _, err = s.ensureFingerprintKeyLocked(); err == nil {
				_, _, r.Fingerprint, err = s.resolve(cfg, r)
			}
			if err != nil || r.Fingerprint == "" {
				if r.CredentialRef != "" && r.CredentialRef != previousRef {
					_ = s.vault.Delete(s.credentialKey(r.CredentialRef))
				}
				return State{}, errors.New("VERIFICATION_SAVE_FAILED")
			}
			verifiedNow = true
			if identityUnchanged {
				if oldResource.Enabled {
					r.Enabled = true
				}
				r.VerifiedKeySource = oldResource.VerifiedKeySource
				r.VerifiedKeyFingerprint = oldResource.VerifiedKeyFingerprint
			}
		}
	} else if !verifiedNow && identityUnchanged && oldResource.Fingerprint != "" {
		// Pure metadata edits (name, policy, timeout, maxRows) do not affect
		// the connection identity or fingerprint. Preserve saved authorization
		// without touching the OS credential store, and never promote an
		// unverified session record into verifiedInSession.
		r.Enabled = oldResource.Enabled
		r.Fingerprint = oldResource.Fingerprint
		r.SSHHostKey = oldResource.SSHHostKey
		r.VerifiedKeySource = oldResource.VerifiedKeySource
		r.VerifiedKeyFingerprint = oldResource.VerifiedKeyFingerprint
		verifiedNow = s.verifiedInSession[oldResource.ID] != "" && s.verifiedInSession[oldResource.ID] == oldResource.Fingerprint
	}
	if idx < 0 {
		next.Resources = append(next.Resources, r)
	} else {
		next.Resources[idx] = r
	}
	if err = s.save(next); err != nil {
		if r.CredentialRef != "" && r.CredentialRef != previousRef {
			_ = s.vault.Delete(s.credentialKey(r.CredentialRef))
		}
		return State{}, err
	}
	if verifiedNow && r.Fingerprint != "" {
		s.verifiedInSession[r.ID] = r.Fingerprint
	} else if !identityUnchanged || r.Fingerprint == "" {
		delete(s.verifiedInSession, r.ID)
	}
	if !identityUnchanged || oldResource.PolicyID != r.PolicyID || !r.Enabled {
		s.cancelResource(r.ID)
	}
	if previousRef != "" && r.CredentialRef != previousRef {
		_ = s.vault.Delete(s.credentialKey(previousRef))
	}
	return s.stateLocked()
}

// RebindResource migrates a legacy direct database connection onto an SSH
// local tunnel in place. It never deletes the old record before the new
// binding is fully validated, keeps the resource ID and policy, rotates the
// stored credential to the new route and leaves access disabled.
func (s *Service) RebindResource(in RebindInput) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.copyData()
	idx := resourceIndex(next.Resources, in.ID)
	if idx < 0 {
		return State{}, errors.New("resource not found")
	}
	old := next.Resources[idx]
	if old.Type == "ssh" || old.TargetMode != "direct" {
		return State{}, errors.New("only legacy direct database connections can be rebound")
	}
	if old.TargetHost != strings.TrimSpace(in.ExpectedTargetHost) || old.TargetPort != in.ExpectedTargetPort {
		return State{}, errors.New("RESOURCE_CHANGED")
	}
	if in.TunnelID <= 0 {
		return State{}, errors.New("select an SSH local tunnel")
	}
	if strings.TrimSpace(in.VerificationToken) == "" {
		return State{}, errors.New("connection verification required")
	}
	r := old
	r.TargetMode = ""
	r.TargetHost = ""
	r.TargetPort = 0
	r.TunnelID = in.TunnelID
	r.TunnelRef = ""
	r.SSHTargetMode = ""
	r.SSHTargetScope = ""
	r.SSHTargetCIDRs = nil
	r.SSHTargetHostKeys = nil
	r.JumperRefs = nil
	r.Enabled = false
	r.Fingerprint = ""
	r.SSHHostKey = ""
	r.VerifiedKeySource = ""
	r.VerifiedKeyFingerprint = ""
	r.CredentialRoute = ""
	if err := normalizeResource(&r, next.Policies); err != nil {
		return State{}, err
	}
	if r.PolicyID != old.PolicyID {
		return State{}, errors.New("invalid security policy")
	}
	p, ok := policyFor(next.Policies, r.PolicyID)
	if !ok || p.Type != policyType(r.Type) {
		return State{}, errors.New("invalid security policy")
	}
	if r.Type != "ssh" && !databaseAvailable(r.Type) {
		return State{}, errors.New("unsupported resource type")
	}
	cfg, err := s.storage.Load()
	if err != nil {
		return State{}, err
	}
	input := ResourceInput{Resource: r, Password: in.Password, VerificationToken: in.VerificationToken}
	proof, err := s.consumeDraftVerification(cfg, input)
	if err != nil {
		return State{}, err
	}
	if proof == nil {
		return State{}, errors.New("connection verification required")
	}
	var selected model.Tunnel
	found := false
	for _, t := range cfg.Tunnels {
		if t.ID == r.TunnelID && eligible(t) {
			selected = t
			found = true
			break
		}
	}
	if !found {
		return State{}, errors.New("select an SSH local tunnel")
	}
	if err := ensureSingleBoundDatabase(next.Resources, selected, old.ID); err != nil {
		return State{}, err
	}
	if _, err := resolveTunnelJumpers(cfg, selected); err != nil {
		return State{}, err
	}
	if selected.SyncID == "" {
		ref := uuid.NewString()
		cfg, err = s.storage.Update(func(c *conf.Config) error {
			for i, t := range c.Tunnels {
				if t.ID == selected.ID && eligible(t) {
					if t.SyncID == "" {
						c.Tunnels[i].SyncID = ref
					}
					return nil
				}
			}
			return errors.New("tunnel changed; select again")
		})
		if err != nil {
			return State{}, err
		}
		for _, t := range cfg.Tunnels {
			if t.ID == selected.ID {
				selected = t
				break
			}
		}
	}
	r.TunnelRef = selected.SyncID
	target, chain, err := s.resolveStructure(cfg, r)
	if err != nil {
		return State{}, err
	}
	if in.Password == "" && old.CredentialRef != "" {
		// A legacy connection that already stored a credential must re-enter
		// it when its route changes; an empty value never implies reusing the
		// old secret for a different destination.
		return State{}, errors.New("PASSWORD_REQUIRED")
	}
	previousRef := old.CredentialRef
	if in.Password == "" {
		// Legacy connections saved without a credential (e.g. MySQL with an
		// empty password or MongoDB without auth) stay credential-less after
		// rebinding instead of writing an empty secret reference.
		r.CredentialRef = ""
	} else {
		r.CredentialRef = uuid.NewString()
		if err = s.vault.Set(s.credentialKey(r.CredentialRef), in.Password); err != nil {
			return State{}, errors.New("save credential failed")
		}
	}
	cleanup := func() {
		if r.CredentialRef != "" {
			_ = s.vault.Delete(s.credentialKey(r.CredentialRef))
		}
	}
	r.CredentialRoute = credentialRoute(target, chain)
	if _, setErr := s.ensureFingerprintKeyLocked(); setErr != nil {
		cleanup()
		return State{}, setErr
	}
	_, _, r.Fingerprint, err = s.resolve(cfg, r)
	if err != nil || r.Fingerprint == "" {
		cleanup()
		return State{}, errors.New("VERIFICATION_SAVE_FAILED")
	}
	next.Resources[idx] = r
	if err = s.save(next); err != nil {
		cleanup()
		return State{}, err
	}
	s.verifiedInSession[r.ID] = r.Fingerprint
	s.cancelResource(r.ID)
	if previousRef != "" && previousRef != r.CredentialRef {
		_ = s.vault.Delete(s.credentialKey(previousRef))
	}
	return s.stateLocked()
}

func (s *Service) DeleteResource(id string) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.copyData()
	idx := resourceIndex(next.Resources, id)
	if idx < 0 {
		return State{}, errors.New("resource not found")
	}
	ref := next.Resources[idx].CredentialRef
	if ref == "" {
		ref = id
	}
	next.Resources = slices.Delete(next.Resources, idx, idx+1)
	if err := s.save(next); err != nil {
		return State{}, err
	}
	s.cancelResource(id)
	_ = s.vault.Delete(s.credentialKey(ref))
	return s.stateLocked()
}

func (s *Service) SetEnabled(id string, enabled bool) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.copyData()
	idx := resourceIndex(next.Resources, id)
	if idx < 0 {
		return State{}, errors.New("resource not found")
	}
	r := next.Resources[idx]
	updateFingerprint := ""
	if enabled {
		cfg, err := s.storage.Load()
		if err != nil {
			return State{}, err
		}
		_, chain, fp, err := s.resolve(cfg, r)
		if err == nil && fp == "" && isDynamicSSH(r) {
			if _, setErr := s.ensureFingerprintKeyLocked(); setErr == nil {
				_, chain, fp, err = s.resolve(cfg, r)
			}
		}
		if err != nil || fp == "" || (!verified(r, fp) && !isDynamicSSH(r)) {
			return State{}, errors.New("test connection before enabling this resource")
		}
		if isDynamicSSH(r) && r.Fingerprint != fp {
			// Dynamic connections have no fixed target to test; store the
			// current access-config fingerprint so they can be enabled directly.
			updateFingerprint = fp
		}
		p, ok := policyFor(next.Policies, r.PolicyID)
		if !ok || p.Type != policyType(r.Type) {
			return State{}, errors.New("invalid security policy")
		}
		if r.Type != "ssh" && !databaseAvailable(r.Type) {
			return State{}, errors.New("unsupported resource type")
		}
		if r.Type == "ssh" && r.AuthType == "ssh_key" && r.VerifiedKeyFingerprint != "" {
			mode := canonicalKeySource(r.KeySource)
			pass := ""
			if mode != "jumper" && r.CredentialRef != "" {
				pass, err = s.vault.Get(s.credentialKey(r.CredentialRef))
				if err != nil {
					return State{}, errors.New("VAULT_UNAVAILABLE")
				}
			}
			chainCopy := slices.Clone(chain)
			path := r.KeyPath
			timeout := time.Duration(r.TimeoutSeconds) * time.Second
			wantSrc, wantFP := r.VerifiedKeySource, r.VerifiedKeyFingerprint
			resourceID := id
			s.mu.Unlock()
			checkCtx, cancel := context.WithTimeout(context.Background(), timeout)
			checked, kerr := s.resolveTargetKey(checkCtx, mode, path, pass, func() ([]model.Jumper, error) { return chainCopy, nil })
			cancel()
			s.mu.Lock()
			idx = resourceIndex(s.data.Resources, resourceID)
			if kerr != nil || checked.Source != wantSrc || checked.Fingerprint != wantFP || idx < 0 || s.data.Resources[idx].VerifiedKeyFingerprint != wantFP {
				return State{}, errors.New("RESOURCE_CHANGED")
			}
			next = s.copyData()
		}
	}
	if updateFingerprint != "" {
		next.Resources[idx].Fingerprint = updateFingerprint
	}
	next.Resources[idx].Enabled = enabled
	if err := s.save(next); err != nil {
		return State{}, err
	}
	if enabled && next.Resources[idx].Fingerprint != "" {
		s.verifiedInSession[id] = next.Resources[idx].Fingerprint
	}
	if !enabled {
		s.cancelResource(id)
	}
	return s.stateLocked()
}
func (s *Service) invalidateResourceLocked(id string) {
	delete(s.verifiedInSession, id)
	s.cancelResource(id)
	index := resourceIndex(s.data.Resources, id)
	if index < 0 {
		return
	}
	r := s.data.Resources[index]
	if !r.Enabled && r.Fingerprint == "" && r.SSHHostKey == "" {
		return
	}
	next := s.copyData()
	next.Resources[index].Enabled = false
	next.Resources[index].Fingerprint = ""
	next.Resources[index].SSHHostKey = ""
	_ = s.save(next)
}

func (s *Service) cancelResource(id string) {
	for _, a := range s.active {
		if id == "" || a.resourceID == id {
			a.cancel()
		}
	}
}

func (s *Service) Close() {
	s.mu.Lock()
	s.closed = true
	s.mcpStartGen++
	s.mcpStarting = false
	s.cancelResource("")
	s.cancelAllToolCallsLocked()
	s.stopMCPLocked()
	s.mu.Unlock()

	done := make(chan struct{})
	go func() { s.work.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
	}
}

func randomSecret() string {
	var data [32]byte
	rand.Read(data[:])
	return hex.EncodeToString(data[:])
}

func verified(r Resource, fingerprint string) bool {
	if fingerprint == "" || r.Fingerprint != fingerprint {
		return false
	}
	if r.Type != "ssh" {
		return true
	}
	return r.SSHHostKey != "" || isDynamicSSH(r)
}

// boundTunnelMatches reports whether r is a tunnel-bound database resource
// attached to the given SSH local tunnel. Standalone SSH servers and legacy
// direct database resources never match.
func boundTunnelMatches(r Resource, t model.Tunnel) bool {
	if r.Type == "ssh" || r.TargetMode != "" {
		return false
	}
	if r.TunnelRef != "" && t.SyncID != "" {
		return r.TunnelRef == t.SyncID
	}
	return r.TunnelID == t.ID && t.ID > 0
}

// ensureSingleBoundDatabase enforces at most one bound database Agent resource
// per SSH local tunnel across creation, edit, batch setup, and rebind.
func ensureSingleBoundDatabase(resources []Resource, selected model.Tunnel, excludeID string) error {
	for _, existing := range resources {
		if existing.ID == excludeID {
			continue
		}
		if boundTunnelMatches(existing, selected) {
			return errors.New("AGENT_ACCOUNT_EXISTS")
		}
	}
	return nil
}

// RevealTunnelAgentPassword reads the saved password for one bound database
// Agent resource on demand. It verifies the tunnel-to-resource binding before
// and after touching the OS credential vault, and never accepts arbitrary keys.
func (s *Service) RevealTunnelAgentPassword(tunnelID int, resourceID string) (string, error) {
	id := strings.TrimSpace(resourceID)
	if tunnelID <= 0 || id == "" {
		return "", errors.New("RESOURCE_NOT_FOUND")
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return "", errors.New("gateway unavailable")
	}
	idx := resourceIndex(s.data.Resources, id)
	if idx < 0 {
		s.mu.Unlock()
		return "", errors.New("RESOURCE_NOT_FOUND")
	}
	r := s.data.Resources[idx]
	credRef := r.CredentialRef
	s.mu.Unlock()

	if r.Type == "ssh" || r.TargetMode != "" {
		return "", errors.New("RESOURCE_NOT_FOUND")
	}
	cfg, err := s.storage.Load()
	if err != nil {
		return "", err
	}
	var tunnel model.Tunnel
	foundTunnel := false
	for _, t := range cfg.Tunnels {
		if t.ID == tunnelID && eligible(t) {
			tunnel = t
			foundTunnel = true
			break
		}
	}
	if !foundTunnel || !boundTunnelMatches(r, tunnel) {
		return "", errors.New("RESOURCE_CHANGED")
	}
	if credRef == "" {
		return "", nil
	}
	if s.vault == nil {
		return "", errors.New("VAULT_UNAVAILABLE")
	}
	if resetter, ok := s.vault.(interface{ ResetDenial() }); ok {
		resetter.ResetDenial()
	}
	secret, err := s.vault.Get(s.credentialKey(credRef))
	if err != nil {
		if cloudsync.IsVaultDenied(err) {
			return "", errors.New("VAULT_DENIED")
		}
		if cloudsync.IsVaultNotFound(err) {
			return "", errors.New("PASSWORD_NOT_FOUND")
		}
		return "", errors.New("VAULT_UNAVAILABLE")
	}

	// Re-verify binding and credential reference have not changed while waiting on Keychain.
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return "", errors.New("gateway unavailable")
	}
	idx = resourceIndex(s.data.Resources, id)
	if idx < 0 || s.data.Resources[idx].CredentialRef != credRef || !boundTunnelMatches(s.data.Resources[idx], tunnel) {
		return "", errors.New("RESOURCE_CHANGED")
	}
	return secret, nil
}

// ResolveDuplicateTunnelAgents resolves legacy duplicate bound database
// resources on a single SSH local tunnel. It verifies the expected set matches
// the current bindings, keeps KeepID intact (ID, credential, authorization),
// removes the other duplicates, cancels their active requests, and deletes
// unreferenced credentials only after config persistence succeeds.
func (s *Service) ResolveDuplicateTunnelAgents(in ResolveDuplicateInput) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return State{}, errors.New("gateway unavailable")
	}
	if in.TunnelID <= 0 || strings.TrimSpace(in.KeepID) == "" {
		return State{}, errors.New("INVALID_ARGUMENT")
	}
	cfg, err := s.storage.Load()
	if err != nil {
		return State{}, err
	}
	var tunnel model.Tunnel
	found := false
	for _, t := range cfg.Tunnels {
		if t.ID == in.TunnelID && eligible(t) {
			tunnel = t
			found = true
			break
		}
	}
	if !found {
		return State{}, errors.New("select an SSH local tunnel")
	}

	keepID := strings.TrimSpace(in.KeepID)
	var currentIDs []string
	keepFound := false
	for _, r := range s.data.Resources {
		if boundTunnelMatches(r, tunnel) {
			currentIDs = append(currentIDs, r.ID)
			if r.ID == keepID {
				keepFound = true
			}
		}
	}
	if len(currentIDs) < 2 || !keepFound {
		return State{}, errors.New("RESOURCE_CHANGED")
	}
	expected := make([]string, 0, len(in.ExpectedIDs))
	for _, id := range in.ExpectedIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			expected = append(expected, trimmed)
		}
	}
	slices.Sort(currentIDs)
	slices.Sort(expected)
	if !slices.Equal(currentIDs, expected) {
		return State{}, errors.New("RESOURCE_CHANGED")
	}

	removeSet := make(map[string]bool, len(currentIDs)-1)
	for _, id := range currentIDs {
		if id != keepID {
			removeSet[id] = true
		}
	}

	next := s.copyData()
	keptResources := make([]Resource, 0, len(next.Resources)-len(removeSet))
	keptRefs := make(map[string]bool)
	var candidateDeleteRefs []string
	for _, r := range next.Resources {
		if removeSet[r.ID] {
			if r.CredentialRef != "" {
				candidateDeleteRefs = append(candidateDeleteRefs, r.CredentialRef)
			}
			continue
		}
		keptResources = append(keptResources, r)
		if r.CredentialRef != "" {
			keptRefs[r.CredentialRef] = true
		}
	}
	next.Resources = keptResources
	if err := s.save(next); err != nil {
		return State{}, err
	}

	for id := range removeSet {
		delete(s.verifiedInSession, id)
		s.cancelResource(id)
	}
	var cleanupErr error
	if s.vault != nil {
		for _, ref := range candidateDeleteRefs {
			if keptRefs[ref] {
				continue
			}
			if delErr := s.vault.Delete(s.credentialKey(ref)); delErr != nil && !cloudsync.IsVaultNotFound(delErr) && cleanupErr == nil {
				cleanupErr = delErr
			}
		}
	}
	st, err := s.stateLocked()
	if err != nil {
		return State{}, err
	}
	if cleanupErr != nil {
		return st, errors.New("LEGACY_CREDENTIAL_CLEANUP_FAILED")
	}
	return st, nil
}
