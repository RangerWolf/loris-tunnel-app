package gateway

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"loris-tunnel/internal/forward"
	"loris-tunnel/internal/model"
)

type databaseRequestOptions struct {
	Action     string
	SQL        string
	Table      string
	Database   string
	Pattern    string
	Limit      int
	IncludeDDL bool
}

func (s *Service) databaseRequest(parent context.Context, id, action, sql, table string) (DatabaseResult, error) {
	return s.databaseRequestWithOptions(parent, id, databaseRequestOptions{
		Action: action,
		SQL:    sql,
		Table:  table,
	})
}

func (s *Service) databaseRequestWithOptions(parent context.Context, id string, opts databaseRequestOptions) (DatabaseResult, error) {
	start := time.Now()
	response, err := s.runDatabaseWithOptions(parent, id, opts)
	status := "success"
	if err != nil {
		status = err.Error()
	}
	slog.Info("database operation", "category", "Gateway", "resource_id", auditResourceID(id), "operation", opts.Action, "status", status, "duration", time.Since(start))
	return response, err
}

func (s *Service) runDatabaseWithOptions(parent context.Context, id string, opts databaseRequestOptions) (DatabaseResult, error) {
	s.mu.Lock()
	index := resourceIndex(s.data.Resources, id)
	if s.closed || parent.Err() != nil || index < 0 {
		s.mu.Unlock()
		return DatabaseResult{}, errors.New("RESOURCE_UNAVAILABLE")
	}
	resource := s.data.Resources[index]
	verify := opts.Action == "test_connection"
	if !databaseAvailable(resource.Type) || (!verify && !resource.Enabled) {
		s.mu.Unlock()
		return DatabaseResult{}, errors.New("RESOURCE_DISABLED")
	}
	policy, ok := policyFor(s.data.Policies, resource.PolicyID)
	if !ok || policy.Type != "sql" || (policy.Mode != "readonly" && policy.Mode != "allowlist") {
		s.mu.Unlock()
		return DatabaseResult{}, errors.New("POLICY_DENIED")
	}
	if verify {
		if _, err := s.ensureFingerprintKeyLocked(); err != nil {
			s.mu.Unlock()
			return DatabaseResult{}, errors.New("VAULT_UNAVAILABLE")
		}
	}
	cfg, err := s.storage.Load()
	if err != nil {
		s.mu.Unlock()
		return DatabaseResult{}, errors.New("RESOURCE_CHANGED")
	}
	target, chain, fingerprint, err := s.resolve(cfg, resource)
	if verify && resource.CredentialRef != "" && resource.CredentialRoute != "" && resource.CredentialRoute != credentialRoute(target, chain) {
		s.mu.Unlock()
		return DatabaseResult{}, errors.New("PASSWORD_REQUIRED")
	}
	if err != nil || fingerprint == "" || (!verify && fingerprint != resource.Fingerprint) {
		if !verify && err == nil && fingerprint != "" && fingerprint != resource.Fingerprint {
			s.invalidateResourceLocked(resource.ID)
		} else if !verify {
			delete(s.verifiedInSession, resource.ID)
		}
		s.mu.Unlock()
		return DatabaseResult{}, errors.New("RESOURCE_CHANGED")
	}
	if dbOverride, err := validateDatabaseOverride(resource.Type, opts.Database); err != nil {
		s.mu.Unlock()
		return DatabaseResult{}, err
	} else if dbOverride != "" {
		opts.Database = dbOverride
		resource.Database = dbOverride
	}
	password := ""
	if resource.CredentialRef != "" {
		password, err = s.vault.Get(s.credentialKey(resource.CredentialRef))
		if err != nil || password == "" {
			s.mu.Unlock()
			return DatabaseResult{}, errors.New("VAULT_UNAVAILABLE")
		}
	}
	count := 0
	for _, request := range s.active {
		if request.resourceID == id {
			count++
		}
	}
	if len(s.active) >= 5 || count >= 2 {
		s.mu.Unlock()
		return DatabaseResult{}, errors.New("CONCURRENCY_LIMIT")
	}
	ctx, cancel := context.WithTimeout(parent, time.Duration(resource.TimeoutSeconds)*time.Second)
	requestID := uuid.NewString()
	s.active[requestID] = activeRequest{id, cancel}
	s.work.Add(1)
	s.mu.Unlock()
	go s.watchRequest(ctx, resource, fingerprint, cancel)
	defer func() {
		defer s.work.Done()
		cancel()
		s.mu.Lock()
		delete(s.active, requestID)
		s.mu.Unlock()
	}()
	reply, err := executeDatabaseWithOptions(ctx, resource, target, chain, password, opts, policy, s.traffic)
	if err != nil {
		s.invalidateCLICacheForResource(chain, resource, target.RemotePort)
		return DatabaseResult{}, err
	}
	if verify {
		return reply, s.completeVerification(ctx, resource, fingerprint, "", resolvedKey{})
	}
	return reply, nil
}

func executeDatabase(ctx context.Context, resource Resource, target model.Tunnel, chain []model.Jumper, password, action, sql, table string, policy Policy, traffic *forward.TrafficCounter) (DatabaseResult, error) {
	return executeDatabaseWithOptions(ctx, resource, target, chain, password, databaseRequestOptions{
		Action: action,
		SQL:    sql,
		Table:  table,
	}, policy, traffic)
}

func executeDatabaseWithOptions(ctx context.Context, resource Resource, target model.Tunnel, chain []model.Jumper, password string, opts databaseRequestOptions, policy Policy, traffic *forward.TrafficCounter) (DatabaseResult, error) {
	verify := opts.Action == "test_connection"
	if verify {
		if resource.TimeoutSeconds <= 0 || resource.TimeoutSeconds > 15 {
			resource.TimeoutSeconds = 15
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(resource.TimeoutSeconds)*time.Second)
		defer cancel()
	}
	if opts.Database == "" && resource.Database != "" {
		if dbOverride, err := validateDatabaseOverride(resource.Type, resource.Database); err == nil {
			opts.Database = dbOverride
		}
	}
	query, err := authorizedSQLWithOptions(resource.Type, opts, policy)
	if err != nil {
		return DatabaseResult{}, err
	}
	command, input, nullMarker, err := databaseInvocation(resource, target, password, query)
	if err != nil {
		return DatabaseResult{}, err
	}
	connectionCtx, stop := context.WithCancel(ctx)
	defer stop()
	timer := time.AfterFunc(10*time.Second, stop)
	client, closeChain, err := forward.DialSSHChainContextWithTraffic(connectionCtx, chain, nil, traffic)
	timer.Stop()
	if err != nil {
		return DatabaseResult{}, requestError(ctx, "CONNECTION_FAILED")
	}
	defer closeChain()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			closeChain()
		case <-done:
		}
	}()
	isListAction := opts.Action == "list_databases" || opts.Action == "list_tables"
	if isListAction {
		// Decode full metadata list before pattern filtering so resource.MaxRows
		// does not prematurely drop matching tables/databases beyond the initial slice.
		resource.MaxRows = 10000
	}
	reply, err := runDatabaseCLI(ctx, client, resource, command, input, nullMarker, verify)
	if err != nil {
		return DatabaseResult{}, err
	}
	if isListAction {
		limit := opts.Limit
		if opts.Action == "list_tables" && limit <= 0 {
			limit = 100
		}
		reply = expandDatabaseListResult(resource.Type, opts.Action, reply)
		reply = filterDatabaseResult(reply, opts.Pattern, limit)
	}
	return reply, nil
}
