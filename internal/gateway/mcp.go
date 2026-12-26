package gateway

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"loris-tunnel/internal/cloudsync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpRuntime struct {
	http     *http.Server
	listener net.Listener
}

type agentResource struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Type           string          `json:"type"`
	Policy         Policy          `json:"policy"`
	ReadonlyGroups []ReadonlyGroup `json:"readonly_groups,omitempty"`
	sshTargetSummary
}

func (s *Service) agentResources() ([]agentResource, error) {
	cfg, err := s.storage.Load()
	if err != nil {
		return nil, errors.New("RESOURCE_UNAVAILABLE")
	}
	s.mu.Lock()
	perms := s.data.ToolPermissions
	policies := make([]Policy, len(s.data.Policies))
	for i, p := range s.data.Policies {
		policies[i] = clonePolicy(p)
	}
	resources := make([]Resource, len(s.data.Resources))
	for i, r := range s.data.Resources {
		resources[i] = cloneResource(r)
	}
	s.mu.Unlock()

	out := []agentResource{}
	verifiedUpdates := map[string]string{}
	for _, r := range resources {
		if !perms.allowsResource(r.Type) || !r.Enabled {
			continue
		}
		p, ok := policyFor(policies, r.PolicyID)
		if !ok || p.Type != policyType(r.Type) {
			continue
		}
		target, _, current, resolveErr := s.resolve(cfg, r)
		if resolveErr != nil || !verified(r, current) {
			continue
		}
		verifiedUpdates[r.ID] = current
		resource := agentResource{ID: r.ID, Name: r.Name, Type: r.Type, Policy: p}
		if r.Type == "ssh" {
			resource.sshTargetSummary = summarizeSSHTarget(r)
			if resource.TargetPort == 0 && target.RemotePort > 0 {
				resource.TargetPort = target.RemotePort
			}
		}
		if p.Type == "ssh" && p.Mode == "readonly" {
			for _, group := range readonlyGroups {
				if slices.Contains(p.EnabledGroups, group.ID) {
					resource.ReadonlyGroups = append(resource.ReadonlyGroups, group)
				}
			}
		}
		out = append(out, resource)
	}
	if len(verifiedUpdates) > 0 {
		s.mu.Lock()
		for id, fp := range verifiedUpdates {
			s.verifiedInSession[id] = fp
		}
		s.mu.Unlock()
	}
	return out, nil
}

func (s *Service) mcpHandler(address, token string) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "loris-tunnel", Version: "1.0.0"}, nil)
	type resourceArgs struct {
		ID string `json:"resource_id"`
	}
	type sshArgs struct {
		ID         string `json:"resource_id"`
		TargetHost string `json:"target_host,omitempty"`
		Command    string `json:"command"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "list_resources", Description: "List enabled and verified gateway resources. SSH resources include sshTargetMode (fixed or dynamic) and targetPort; dynamic resources also include sshTargetScope (whitelist or any) and sshTargetCidrs (allowed IP/CIDR ranges)."}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, map[string]any, error) {
		resources, err := s.agentResources()
		return nil, map[string]any{"resources": resources}, err
	})
	mcp.AddTool(server, &mcp.Tool{Name: "get_resource", Description: "Get the policy and target configuration of an authorized resource. Dynamic SSH resources return sshTargetMode=dynamic with sshTargetScope and sshTargetCidrs; fixed resources return sshTargetMode=fixed."}, func(_ context.Context, _ *mcp.CallToolRequest, input resourceArgs) (*mcp.CallToolResult, agentResource, error) {
		resources, err := s.agentResources()
		if err != nil {
			return nil, agentResource{}, err
		}
		for _, resource := range resources {
			if resource.ID == input.ID {
				return nil, resource, nil
			}
		}
		return nil, agentResource{}, errors.New("RESOURCE_UNAVAILABLE")
	})
	mcp.AddTool(server, &mcp.Tool{Name: "create_ssh_connection", Description: "Create a named SSH connection only on explicit user request (confirmed=true). Choose one mode: (1) source_resource_id from list_resources copies an enabled, verified, restricted direct SSH connection to the SAME destination and rechecks login. Set enable_access=true only if the user authorized access or requested a command test. No overrides. (2) For a new destination supply target_host, optional target_port (default 22), username and ordered jumper_names. Saves disabled with SSH Agent and SSH Read-Only; the user must verify and enable locally. Never send credentials. Check ready before preflight_ssh and execute_ssh."}, func(ctx context.Context, _ *mcp.CallToolRequest, input createSSHInput) (*mcp.CallToolResult, ResourceReadiness, error) {
		result, err := s.createSSHConnection(ctx, input)
		if err != nil {
			return toolFailure(input.SourceResourceID, "create_ssh_connection", err), ResourceReadiness{}, nil
		}
		slog.Info("SSH connection created", "category", "MCP", "resource_id", result.ID, "enabled", result.Enabled)
		s.mu.Lock()
		notify := s.onSSHCreated
		s.mu.Unlock()
		if notify != nil {
			notify()
		}
		return nil, result, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "execute_ssh", Description: "Run a command permitted by the resource's SSH policy. For a fixed-target resource (sshTargetMode=fixed), omit target_host. For a dynamic-target resource (sshTargetMode=dynamic), target_host is required and must be an IPv4 or IPv6 address allowed by the connection's scope (sshTargetScope=whitelist: inside sshTargetCidrs; any: explicitly authorized by the user). Username, port, credentials and policy cannot be overridden. Denials return structured policy details (matched source, denial code, risk notes) so you can explain the gap; policy changes are separate and require draft_policy_change plus explicit user confirmation before submit_policy_change."}, func(ctx context.Context, _ *mcp.CallToolRequest, input sshArgs) (*mcp.CallToolResult, SSHResult, error) {
		result, err := s.sshRequestTarget(ctx, input.ID, input.TargetHost, input.Command, false)
		if err != nil {
			var denied *PolicyDeniedError
			if errors.As(err, &denied) {
				return policyDeniedFailure(input.ID, "execute_ssh", denied), SSHResult{}, nil
			}
			return toolFailure(input.ID, "execute_ssh", err), SSHResult{}, nil
		}
		return nil, result, nil
	})
	type queryArgs struct {
		ID       string `json:"resource_id"`
		SQL      string `json:"sql"`
		Database string `json:"database,omitempty"`
	}
	type listDatabasesArgs struct {
		ID      string `json:"resource_id"`
		Pattern string `json:"pattern,omitempty"`
	}
	type listTablesArgs struct {
		ID       string `json:"resource_id"`
		Database string `json:"database,omitempty"`
		Pattern  string `json:"pattern,omitempty"`
		Limit    int    `json:"limit,omitempty"`
	}
	type tableArgs struct {
		ID         string `json:"resource_id"`
		Table      string `json:"table"`
		Database   string `json:"database,omitempty"`
		IncludeDDL bool   `json:"include_ddl,omitempty"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "list_databases", Description: "List accessible databases, schemas, indices, or keyspaces on an authorized database resource. Pass optional pattern for case-insensitive substring filtering."}, func(ctx context.Context, _ *mcp.CallToolRequest, input listDatabasesArgs) (*mcp.CallToolResult, DatabaseResult, error) {
		reply, err := s.databaseRequestWithOptions(ctx, input.ID, databaseRequestOptions{
			Action:  "list_databases",
			Pattern: input.Pattern,
		})
		if err != nil {
			return toolFailure(input.ID, "list_databases", err), DatabaseResult{}, nil
		}
		return nil, reply, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "list_tables", Description: "List tables, collections, indices, or keys on an authorized database resource with metadata (engine, row estimates, and table comments where supported). Supports optional database override, case-insensitive pattern filtering, and limit (default 100, max 500)."}, func(ctx context.Context, _ *mcp.CallToolRequest, input listTablesArgs) (*mcp.CallToolResult, DatabaseResult, error) {
		reply, err := s.databaseRequestWithOptions(ctx, input.ID, databaseRequestOptions{
			Action:   "list_tables",
			Database: input.Database,
			Pattern:  input.Pattern,
			Limit:    input.Limit,
		})
		if err != nil {
			return toolFailure(input.ID, "list_tables", err), DatabaseResult{}, nil
		}
		return nil, reply, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "describe_table", Description: "Inspect a table, collection, index, or key on an authorized database. Returns column definitions with types, defaults, and comments where supported. Pass optional database to target a specific database, and include_ddl=true to return full CREATE TABLE DDL (partition keys, indexes, engine) on MySQL/Doris/ClickHouse or sample + indexes on MongoDB."}, func(ctx context.Context, _ *mcp.CallToolRequest, input tableArgs) (*mcp.CallToolResult, DatabaseResult, error) {
		reply, err := s.databaseRequestWithOptions(ctx, input.ID, databaseRequestOptions{
			Action:     "describe_table",
			Table:      input.Table,
			Database:   input.Database,
			IncludeDDL: input.IncludeDDL,
		})
		if err != nil {
			return toolFailure(input.ID, "describe_table", err), DatabaseResult{}, nil
		}
		return nil, reply, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "execute_query", Description: "Run a read-only query on an authorized database (MySQL, Doris, PostgreSQL, ClickHouse, Redis, Elasticsearch, or MongoDB) under the configured policy. Pass optional database to query another database on the same server. For large analytical queries, run EXPLAIN via execute_query first to verify partition pruning and indexes. Results respect the resource timeout and maxRows limit (truncated=true when trimmed)."}, func(ctx context.Context, _ *mcp.CallToolRequest, input queryArgs) (*mcp.CallToolResult, DatabaseResult, error) {
		reply, err := s.databaseRequestWithOptions(ctx, input.ID, databaseRequestOptions{
			Action:   "execute",
			SQL:      input.SQL,
			Database: input.Database,
		})
		if err != nil {
			return toolFailure(input.ID, "execute_query", err), DatabaseResult{}, nil
		}
		return nil, reply, nil
	})
	type policyArgs struct {
		PolicyID string `json:"policy_id"`
	}
	type submitArgs struct {
		DraftID   string `json:"draft_id"`
		Confirmed bool   `json:"confirmed"`
	}
	type discardArgs struct {
		DraftID string `json:"draft_id"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "list_policies", Description: "List all gateway security policies (system presets and custom policies) with their command groups, custom categories, risk summary, and minimal resource binding summaries (id, name, type, policyId, enabled, verified, problem). Never returns credentials. System presets cannot be modified; use get_policy for full details before proposing changes."}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, agentPolicyList, error) {
		list, err := s.ListAgentPolicies()
		if err != nil {
			return toolFailure("", "list_policies", err), agentPolicyList{}, nil
		}
		return nil, list, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "get_policy", Description: "Get a gateway policy in detail, including its custom categories, bound resources (minimal summaries without credentials), read-only command group catalog, risk notes, and whether it is a verified read-only system preset."}, func(_ context.Context, _ *mcp.CallToolRequest, input policyArgs) (*mcp.CallToolResult, agentPolicyDetail, error) {
		detail, err := s.GetAgentPolicy(input.PolicyID)
		if err != nil {
			return toolFailure("", "get_policy", err), agentPolicyDetail{}, nil
		}
		return nil, detail, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "preflight_ssh", Description: "Evaluate an SSH command against a resource's or policy's current SSH policy without connecting to or executing anything on the server. Returns allow/deny, the matched authorization source (system preset group or custom category), denial code and reason, parameter scope, and risk notes. For dynamic-target SSH resources, pass target_host to also check whether the target is inside the connection's allowed IP/CIDR range (returned as target.allowed); fixed-target resources reject target_host. Use this to explain why execute_ssh was denied or to preview the effect of adding a custom command name."}, func(_ context.Context, _ *mcp.CallToolRequest, input PreflightInput) (*mcp.CallToolResult, PreflightResult, error) {
		result, err := s.PreflightSSH(input)
		if err != nil {
			return toolFailure(input.ResourceID, "preflight_ssh", err), PreflightResult{}, nil
		}
		return nil, result, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "draft_policy_change", Description: "Create a validated, non-persistent draft for SSH policy and server-binding changes: create or copy a custom SSH policy, update a custom policy's name/groups/custom categories/command names, and switch SSH server policy bindings in one submission. System presets cannot be modified; Agent writes cannot use or switch to unrestricted mode. Returns the policy diff, risk warnings, affected server count and full names, binding changes, impact notes, and a draft_id. This tool performs zero writes. After calling it, show the user the purpose, risks, diff, all affected servers and binding changes, and obtain explicit user confirmation. The gateway trusts the Agent to run this conversation; the Bearer token only identifies the token holder and cannot prove user consent. Creating a new draft supersedes any previous pending draft."}, func(_ context.Context, _ *mcp.CallToolRequest, input PolicyChangeRequest) (*mcp.CallToolResult, PolicyDraftResult, error) {
		result, err := s.DraftPolicyChange(input)
		if err != nil {
			return toolFailure("", "draft_policy_change", err), PolicyDraftResult{}, nil
		}
		return nil, result, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "submit_policy_change", Description: "Submit a previously created policy change draft. Set confirmed=true ONLY after you have shown the user the full policy diff, risk warnings, affected server count and full names, and binding changes, and the user explicitly agreed. The gateway trusts the Agent to perform this conversation confirmation; the Bearer token only identifies the token holder and cannot prove user consent. Submitting with confirmed=false discards the draft. If the user rejects or changes the proposal, discard the draft and create a new draft. Drafts expire, fail with POLICY_CHANGED if policies or bindings changed since drafting, and repeated submission of the same draft_id is idempotent without creating duplicates."}, func(_ context.Context, _ *mcp.CallToolRequest, input submitArgs) (*mcp.CallToolResult, PolicyChangeResult, error) {
		result, err := s.SubmitPolicyChange(input.DraftID, input.Confirmed)
		if err != nil {
			return toolFailure("", "submit_policy_change", err), PolicyChangeResult{}, nil
		}
		return nil, result, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "discard_policy_change", Description: "Discard a pending policy change draft without applying anything. Use this when the user rejects the proposal or asks for changes before you create a new draft."}, func(_ context.Context, _ *mcp.CallToolRequest, input discardArgs) (*mcp.CallToolResult, map[string]any, error) {
		result, err := s.DiscardPolicyChange(input.DraftID)
		if err != nil {
			return toolFailure("", "discard_policy_change", err), map[string]any{}, nil
		}
		return nil, result, nil
	})
	if s.desktop != nil {
		addDesktopTools(server, s.desktop)
	}
	server.AddReceivingMiddleware(s.authorizeTools)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, &mcp.StreamableHTTPOptions{Stateless: true})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := r.Header.Values("Authorization")
		origins := r.Header.Values("Origin")
		if r.Host != address || len(origins) > 1 || (len(origins) == 1 && origins[0] != "http://"+address) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
		if len(header) != 1 || subtle.ConstantTimeCompare([]byte(header[0]), []byte("Bearer "+token)) != 1 {
			slog.Warn("MCP authentication denied", "category", "MCP")
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/mcp" {
			http.NotFound(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		handler.ServeHTTP(w, r)
	})
}

func (s *Service) stopMCPLocked() {
	if s.server != nil {
		_ = s.server.listener.Close()
		_ = s.server.http.Close()
		s.server = nil
		s.cancelResource("")
		s.cancelAllToolCallsLocked()
	}
}

func listenMCP(port int) (net.Listener, error) {
	return net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
}

func (s *Service) serveMCPLocked(listener net.Listener, token string) {
	runtime := &mcpRuntime{listener: listener, http: &http.Server{
		Handler: s.mcpHandler(listener.Addr().String(), token), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
	}}
	s.server = runtime
	slog.Info("MCP listening", "category", "MCP", "address", listener.Addr().String())
	go func() {
		err := runtime.http.Serve(listener)
		notify := false
		s.mu.Lock()
		if s.server == runtime {
			s.server = nil
			s.cancelResource("")
			s.cancelAllToolCallsLocked()
			if !s.closed && s.data.MCP.Enabled {
				s.mcpError = "MCP_LISTENER_STOPPED"
				notify = true
			}
			slog.Error("MCP listener stopped", "category", "MCP", "error", err)
		}
		s.mu.Unlock()
		if notify {
			s.notifyStateChanged()
		}
	}()
}

const (
	mcpTokenKey           = "loris-gateway:mcp"
	legacyProdMCPTokenKey = "loris-gateway:prod:mcp"
)

func classifyMCPError(err error) string {
	if err == nil {
		return ""
	}
	if cloudsync.IsVaultDenied(err) {
		return "VAULT_DENIED"
	}
	if cloudsync.IsVaultUnavailable(err) || cloudsync.IsVaultNotFound(err) {
		return "VAULT_UNAVAILABLE"
	}
	if errors.Is(err, syscall.EADDRINUSE) || strings.Contains(strings.ToLower(err.Error()), "address already in use") {
		return "PORT_IN_USE"
	}
	return "MCP_START_FAILED"
}

// resolveMCPToken retrieves the shared MCP token without holding s.mu.
// It only falls back to legacy keys when the current key is explicitly absent
// (ErrVaultNotFound). Denied, corrupt, or unavailable errors abort immediately
// without generating a replacement token.
func (s *Service) resolveMCPToken(allowCreate bool) (string, bool, error) {
	if s.vault == nil {
		return "", false, cloudsync.ErrVaultUnavailable
	}
	token, err := s.vault.Get(mcpTokenKey)
	if err == nil {
		if strings.TrimSpace(token) == "" {
			return "", false, cloudsync.ErrVaultUnavailable
		}
		return token, false, nil
	}
	if !cloudsync.IsVaultNotFound(err) {
		return "", false, err
	}

	legacyKeys := []string{legacyProdMCPTokenKey}
	if envKey := s.credentialKey("mcp"); envKey != legacyProdMCPTokenKey {
		legacyKeys = append(legacyKeys, envKey)
	}
	for _, legacyKey := range legacyKeys {
		token, err = s.vault.Get(legacyKey)
		if err == nil {
			if strings.TrimSpace(token) == "" {
				return "", false, cloudsync.ErrVaultUnavailable
			}
			if setErr := s.vault.Set(mcpTokenKey, token); setErr != nil {
				return "", false, setErr
			}
			return token, false, nil
		}
		if !cloudsync.IsVaultNotFound(err) {
			return "", false, err
		}
	}

	if !allowCreate {
		return "", false, cloudsync.ErrVaultNotFound
	}
	token = randomSecret()
	if err := s.vault.Set(mcpTokenKey, token); err != nil {
		return "", false, err
	}
	return token, true, nil
}

// verifyResourcesForMCP refreshes in-session verification for resources that
// already have a saved fingerprint, without holding s.mu during vault reads.
// Failures for individual resources are skipped so unrelated tools still work.
func (s *Service) verifyResourcesForMCP() {
	cfg, err := s.storage.Load()
	if err != nil {
		return
	}
	s.mu.Lock()
	resources := make([]Resource, len(s.data.Resources))
	for i, r := range s.data.Resources {
		resources[i] = cloneResource(r)
	}
	s.mu.Unlock()

	verifiedUpdates := map[string]string{}
	for _, r := range resources {
		if r.Fingerprint == "" {
			continue
		}
		_, _, current, resolveErr := s.resolve(cfg, r)
		if resolveErr == nil && verified(r, current) {
			verifiedUpdates[r.ID] = current
		}
	}
	if len(verifiedUpdates) > 0 {
		s.mu.Lock()
		for id, fp := range verifiedUpdates {
			s.verifiedInSession[id] = fp
		}
		s.mu.Unlock()
	}
}

// ShouldAutoStartMCP reports whether the saved config requests MCP auto-start
// without touching the credential vault.
func (s *Service) ShouldAutoStartMCP() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.closed && s.data.MCP.Enabled && s.server == nil
}

func (s *Service) StartConfiguredMCP() error {
	s.mu.Lock()
	if s.closed || !s.data.MCP.Enabled || s.server != nil || s.mcpStarting {
		s.mu.Unlock()
		return nil
	}
	s.mcpStarting = true
	s.mcpError = ""
	s.mcpStartGen++
	gen := s.mcpStartGen
	port := s.data.MCP.Port
	s.mu.Unlock()
	s.notifyStateChanged()

	token, created, err := s.resolveMCPToken(true)
	if err != nil {
		s.mu.Lock()
		if !s.closed && s.mcpStartGen == gen {
			s.mcpStarting = false
			s.mcpError = classifyMCPError(err)
		}
		s.mu.Unlock()
		s.notifyStateChanged()
		return err
	}
	listener, err := listenMCP(port)
	if err != nil {
		s.mu.Lock()
		if !s.closed && s.mcpStartGen == gen {
			s.mcpStarting = false
			s.mcpError = classifyMCPError(err)
		}
		s.mu.Unlock()
		s.notifyStateChanged()
		return err
	}
	s.verifyResourcesForMCP()

	s.mu.Lock()
	if s.closed || s.mcpStartGen != gen || !s.data.MCP.Enabled {
		_ = listener.Close()
		if s.mcpStartGen == gen {
			s.mcpStarting = false
		}
		s.mu.Unlock()
		return nil
	}
	if s.data.ViewTunnelsDefaultPending {
		next := s.copyData()
		next.ViewTunnelsDefaultPending = false
		if created {
			next.ToolPermissions.ViewTunnels = true
		}
		if err := s.save(next); err != nil {
			_ = listener.Close()
			s.mcpStarting = false
			s.mcpError = "SAVE_FAILED"
			s.mu.Unlock()
			s.notifyStateChanged()
			return err
		}
	}
	s.mcpStarting = false
	s.mcpError = ""
	s.serveMCPLocked(listener, token)
	s.mu.Unlock()
	s.notifyStateChanged()
	return nil
}

func (s *Service) ConfigureMCP(settings MCPSettings) (State, error) {
	if settings.Port < 1024 || settings.Port > 65535 {
		return State{}, errors.New("invalid MCP port or closed service")
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return State{}, errors.New("invalid MCP port or closed service")
	}
	if !settings.Enabled {
		s.mcpStartGen++
		s.mcpStarting = false
		s.mcpError = ""
		next := s.copyData()
		next.MCP = settings
		if err := s.save(next); err != nil {
			s.mu.Unlock()
			return State{}, err
		}
		s.stopMCPLocked()
		st, err := s.stateLocked()
		s.mu.Unlock()
		s.notifyStateChanged()
		return st, err
	}
	if s.server != nil && settings.Port == s.data.MCP.Port && s.data.MCP.Enabled {
		s.mcpError = ""
		st, err := s.stateLocked()
		s.mu.Unlock()
		return st, err
	}
	s.mcpStartGen++
	gen := s.mcpStartGen
	s.mcpStarting = true
	s.mcpError = ""
	wasEnabled := s.data.MCP.Enabled
	s.mu.Unlock()

	// Explicit user enable/retry clears any coalesced vault denial.
	if resetter, ok := s.vault.(interface{ ResetDenial() }); ok {
		resetter.ResetDenial()
	}

	token, created, err := s.resolveMCPToken(true)
	if err != nil {
		code := classifyMCPError(err)
		s.mu.Lock()
		if !s.closed && s.mcpStartGen == gen {
			s.mcpStarting = false
			if wasEnabled {
				s.mcpError = code
			}
		}
		s.mu.Unlock()
		s.notifyStateChanged()
		return State{}, errors.New(code)
	}
	listener, err := listenMCP(settings.Port)
	if err != nil {
		code := classifyMCPError(err)
		s.mu.Lock()
		if !s.closed && s.mcpStartGen == gen {
			s.mcpStarting = false
			if wasEnabled {
				s.mcpError = code
			}
		}
		s.mu.Unlock()
		s.notifyStateChanged()
		return State{}, errors.New(code)
	}
	s.verifyResourcesForMCP()

	s.mu.Lock()
	if s.closed || s.mcpStartGen != gen {
		_ = listener.Close()
		if s.closed {
			s.mu.Unlock()
			return State{}, errors.New("invalid MCP port or closed service")
		}
		st, err := s.stateLocked()
		s.mu.Unlock()
		return st, err
	}
	next := s.copyData()
	next.MCP = settings
	if next.ViewTunnelsDefaultPending {
		next.ViewTunnelsDefaultPending = false
		if created {
			next.ToolPermissions.ViewTunnels = true
		}
	}
	if err := s.save(next); err != nil {
		_ = listener.Close()
		s.mcpStarting = false
		if wasEnabled {
			s.mcpError = "SAVE_FAILED"
		}
		s.mu.Unlock()
		s.notifyStateChanged()
		return State{}, err
	}
	s.stopMCPLocked()
	s.mcpStarting = false
	s.mcpError = ""
	s.serveMCPLocked(listener, token)
	st, err := s.stateLocked()
	s.mu.Unlock()
	s.notifyStateChanged()
	return st, err
}

func (s *Service) RotateMCPToken() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("gateway unavailable")
	}
	s.mu.Unlock()

	if resetter, ok := s.vault.(interface{ ResetDenial() }); ok {
		resetter.ResetDenial()
	}
	token := randomSecret()
	if err := s.vault.Set(mcpTokenKey, token); err != nil {
		return errors.New(classifyMCPError(err))
	}
	// Remove any legacy MCP token entries so rotated tokens cannot resurrect.
	var cleanupErr error
	if err := s.vault.Delete(legacyProdMCPTokenKey); err != nil && !cloudsync.IsVaultNotFound(err) {
		cleanupErr = err
	}
	if envKey := s.credentialKey("mcp"); envKey != legacyProdMCPTokenKey {
		if err := s.vault.Delete(envKey); err != nil && !cloudsync.IsVaultNotFound(err) && cleanupErr == nil {
			cleanupErr = err
		}
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("gateway unavailable")
	}
	s.stopMCPLocked()
	if s.data.MCP.Enabled {
		listener, err := listenMCP(s.data.MCP.Port)
		if err != nil {
			s.mcpError = "MCP_RESTART_FAILED"
			s.mu.Unlock()
			s.notifyStateChanged()
			return errors.New("MCP_RESTART_FAILED")
		}
		s.mcpError = ""
		s.serveMCPLocked(listener, token)
	}
	s.mu.Unlock()
	s.notifyStateChanged()
	if cleanupErr != nil {
		slog.Warn("Failed to clean up legacy MCP token after rotation", "category", "MCP", "error", cleanupErr)
		return errors.New(classifyMCPError(cleanupErr))
	}
	return nil
}

func (s *Service) MCPJSON() (string, error) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return "", errors.New("gateway unavailable")
	}
	port := s.data.MCP.Port
	s.mu.Unlock()

	token, _, err := s.resolveMCPToken(false)
	if err != nil {
		return "", errors.New(classifyMCPError(err))
	}
	config := map[string]any{"mcpServers": map[string]any{"loris-tunnel": map[string]any{
		"type":    "http",
		"url":     "http://127.0.0.1:" + strconv.Itoa(port) + "/mcp",
		"headers": map[string]string{"Authorization": "Bearer " + strings.TrimSpace(token)},
	}}}
	data, err := json.MarshalIndent(config, "", "  ")
	return string(data), err
}

func toolFailure(id, operation string, err error) *mcp.CallToolResult {
	code := err.Error()
	detail := map[string]any{
		"success": false, "code": code, "resource_id": auditResourceID(id), "operation": operation,
		"retryable": code == "CONNECTION_FAILED" || code == "CONCURRENCY_LIMIT",
	}
	if code == "EXECUTION_TIMEOUT" || code == "EXECUTION_CANCELED" {
		detail["message"] = "The local request ended. Remote completion is unconfirmed."
	}
	var withDetail interface{ Detail() string }
	if errors.As(err, &withDetail) && withDetail.Detail() != "" {
		detail["message"] = withDetail.Detail()
	}
	content, _ := json.Marshal(detail)
	return &mcp.CallToolResult{IsError: true, StructuredContent: detail, Content: []mcp.Content{&mcp.TextContent{Text: string(content)}}}
}

func policyDeniedFailure(id, operation string, denied *PolicyDeniedError) *mcp.CallToolResult {
	detail := map[string]any{
		"success": false, "code": "POLICY_DENIED", "resource_id": auditResourceID(id), "operation": operation,
		"retryable": false, "denial": denied.Decision,
	}
	content, _ := json.Marshal(detail)
	return &mcp.CallToolResult{IsError: true, StructuredContent: detail, Content: []mcp.Content{&mcp.TextContent{Text: string(content)}}}
}
