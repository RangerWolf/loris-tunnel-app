package gateway

import (
	"path/filepath"
	"sync"
	"testing"

	"loris-tunnel/internal/cloudsync"
	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/model"
)

type countingVault struct {
	mu          sync.Mutex
	data        map[string]string
	getCount    int
	setCount    int
	delCount    int
	getErr      error
	setErr      error
	resetCount  int
	onGet       func(key string)
	blockCh     chan struct{}
	enteredCh   chan struct{}
	enteredOnce sync.Once
}

func newCountingVault(seed map[string]string) *countingVault {
	m := map[string]string{}
	for k, v := range seed {
		m[k] = v
	}
	return &countingVault{data: m}
}

func (v *countingVault) Get(key string) (string, error) {
	v.mu.Lock()
	v.getCount++
	block := v.blockCh
	entered := v.enteredCh
	onGet := v.onGet
	v.mu.Unlock()

	if entered != nil {
		v.enteredOnce.Do(func() { close(entered) })
	}
	if block != nil {
		<-block
	}
	if onGet != nil {
		onGet(key)
	}

	v.mu.Lock()
	defer v.mu.Unlock()
	if v.getErr != nil {
		return "", v.getErr
	}
	val, ok := v.data[key]
	if !ok {
		return "", cloudsync.ErrVaultNotFound
	}
	return val, nil
}

func (v *countingVault) Set(key, value string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.setCount++
	if v.setErr != nil {
		return v.setErr
	}
	v.data[key] = value
	return nil
}

func (v *countingVault) Delete(key string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.delCount++
	delete(v.data, key)
	return nil
}

func (v *countingVault) ResetDenial() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.resetCount++
}

func (v *countingVault) totals() (gets, sets, dels int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.getCount, v.setCount, v.delCount
}

func TestA01_FreshInstallZeroVaultReadsOnStartupBrowseAndPermissionEdit(t *testing.T) {
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	vault := newCountingVault(nil)
	gwPath := filepath.Join(dir, "gateway.toml")

	svc, err := New(storage, vault, gwPath, "dev")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	st, err := svc.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if st.MCP.Enabled || st.Running || !st.ViewTunnelsDefaultPending || st.ToolPermissions.ViewTunnels {
		t.Fatalf("unexpected fresh state: mcp=%+v running=%v pending=%v perms=%+v",
			st.MCP, st.Running, st.ViewTunnelsDefaultPending, st.ToolPermissions)
	}
	if svc.ShouldAutoStartMCP() {
		t.Fatalf("fresh install must not auto-start MCP")
	}
	if _, err := svc.SetToolPermission("viewProviders", true); err != nil {
		t.Fatalf("SetToolPermission: %v", err)
	}
	svc.Close()

	// Restart with MCP still off.
	svc2, err := New(storage, vault, gwPath, "dev")
	if err != nil {
		t.Fatalf("New reload: %v", err)
	}
	defer svc2.Close()
	if _, err := svc2.State(); err != nil {
		t.Fatalf("State reload: %v", err)
	}
	if svc2.ShouldAutoStartMCP() {
		t.Fatalf("reloaded disabled install must not auto-start MCP")
	}

	g, s, d := vault.totals()
	if g != 0 || s != 0 || d != 0 {
		t.Fatalf("expected 0 vault operations on cold start/browse/restart, got gets=%d sets=%d dels=%d", g, s, d)
	}
}

func TestA02_SavedAuthorizationPendingWithoutVaultReadAndNeverTrustedByAgentResources(t *testing.T) {
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	if _, err := storage.Update(func(c *conf.Config) error {
		c.Jumpers = []model.Jumper{{ID: 1, SyncID: "jmp-1", Name: "jump", Host: "jump.example.com", Port: 22, User: "ops", AuthType: "ssh_agent"}}
		return nil
	}); err != nil {
		t.Fatalf("seed jumper: %v", err)
	}
	vault := newCountingVault(map[string]string{
		"loris-gateway:dev:fingerprint": "fp-key-1",
	})
	gwPath := filepath.Join(dir, "gateway.toml")

	// Prepare a persisted resource with Enabled=true and a valid Fingerprint.
	svc, err := New(storage, vault, gwPath, "dev")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	svc.mu.Lock()
	next := svc.copyData()
	next.Resources = append(next.Resources, Resource{
		ID:             "res-1",
		Name:           "prod-ssh",
		Type:           "ssh",
		TargetMode:     "direct",
		TargetHost:     "10.0.0.5",
		TargetPort:     22,
		JumperRefs:     []string{"jmp-1"},
		PolicyID:       "ssh-readonly",
		Enabled:        true,
		Username:       "ops",
		AuthType:       "ssh_agent",
		SSHHostKey:     "SHA256:fake",
		Fingerprint:    "stored-fp-value",
		TimeoutSeconds: 30,
	})
	if err := svc.save(next); err != nil {
		svc.mu.Unlock()
		t.Fatalf("save: %v", err)
	}
	svc.mu.Unlock()
	svc.Close()

	// Reload with vault completely denied -> State() must do 0 vault reads and preserve Enabled/Fingerprint.
	deniedVault := newCountingVault(nil)
	deniedVault.getErr = cloudsync.ErrVaultDenied
	svc2, err := New(storage, deniedVault, gwPath, "dev")
	if err != nil {
		t.Fatalf("New reload: %v", err)
	}
	defer svc2.Close()

	st, err := svc2.State()
	if err != nil {
		t.Fatalf("State: %v", err)
	}
	if len(st.Resources) != 1 {
		t.Fatalf("resources = %d, want 1", len(st.Resources))
	}
	rv := st.Resources[0]
	if !rv.Enabled || rv.Verified || !rv.VerificationPending || rv.Fingerprint != "stored-fp-value" {
		t.Fatalf("expected saved authorization with VerificationPending=true and intact disk fingerprint, got %+v", rv)
	}
	g, s, d := deniedVault.totals()
	if g != 0 || s != 0 || d != 0 {
		t.Fatalf("State() touched vault: gets=%d sets=%d dels=%d", g, s, d)
	}

	// agentResources() must cryptographically verify and NEVER trust VerificationPending.
	agentRes, err := svc2.agentResources()
	if err != nil {
		t.Fatalf("agentResources: %v", err)
	}
	if len(agentRes) != 0 {
		t.Fatalf("agentResources must not expose unverified/denied resources, got %+v", agentRes)
	}
}

func TestA03_A04_A05_EnableAutoRecoverDisableAndDenialRecovery(t *testing.T) {
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	vault := newCountingVault(nil)
	gwPath := filepath.Join(dir, "gateway.toml")

	// A03: First enable creates token and grants ViewTunnels=true.
	svc, err := New(storage, vault, gwPath, "dev")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	port := freeTestPort(t)
	st, err := svc.ConfigureMCP(MCPSettings{Enabled: true, Port: port})
	if err != nil {
		t.Fatalf("ConfigureMCP enable: %v", err)
	}
	if !st.MCP.Enabled || !st.Running || !st.ToolPermissions.ViewTunnels || st.ViewTunnelsDefaultPending {
		t.Fatalf("unexpected enabled state: %+v", st)
	}
	createdToken := vault.data[mcpTokenKey]
	if createdToken == "" {
		t.Fatalf("expected MCP token to be created")
	}
	svc.Close()

	// A05: Restart with vault denied -> MCP.Enabled stays true, Running=false, MCPError=VAULT_DENIED, token untouched.
	vault.getErr = cloudsync.ErrVaultDenied
	svcDenied, err := New(storage, vault, gwPath, "dev")
	if err != nil {
		t.Fatalf("New reload denied: %v", err)
	}
	if !svcDenied.ShouldAutoStartMCP() {
		t.Fatalf("expected ShouldAutoStartMCP=true after previous enable")
	}
	if err := svcDenied.StartConfiguredMCP(); !cloudsync.IsVaultDenied(err) {
		t.Fatalf("StartConfiguredMCP err = %v, want ErrVaultDenied", err)
	}
	st, _ = svcDenied.State()
	if !st.MCP.Enabled || st.Running || st.MCPError != "VAULT_DENIED" {
		t.Fatalf("unexpected recovery-failed state: enabled=%v running=%v err=%q", st.MCP.Enabled, st.Running, st.MCPError)
	}
	if vault.data[mcpTokenKey] != createdToken {
		t.Fatalf("token was unexpectedly overwritten on denial")
	}

	// Retry after user unlocks -> ResetDenial called and MCP recovers.
	vault.getErr = nil
	st, err = svcDenied.ConfigureMCP(MCPSettings{Enabled: true, Port: port})
	if err != nil || !st.Running || st.MCPError != "" {
		t.Fatalf("retry ConfigureMCP failed: err=%v running=%v mcpErr=%q", err, st.Running, st.MCPError)
	}
	if vault.resetCount == 0 {
		t.Fatalf("expected ResetDenial to be called on explicit retry")
	}

	// A04: Turning OFF requires zero vault calls and stays off across restart.
	gBefore, sBefore, dBefore := vault.totals()
	st, err = svcDenied.ConfigureMCP(MCPSettings{Enabled: false, Port: port})
	if err != nil || st.MCP.Enabled || st.Running {
		t.Fatalf("disable ConfigureMCP failed: err=%v enabled=%v running=%v", err, st.MCP.Enabled, st.Running)
	}
	gAfter, sAfter, dAfter := vault.totals()
	if gAfter != gBefore || sAfter != sBefore || dAfter != dBefore {
		t.Fatalf("turning MCP off touched vault")
	}
	svcDenied.Close()

	svcOff, err := New(storage, vault, gwPath, "dev")
	if err != nil {
		t.Fatalf("New reload disabled: %v", err)
	}
	defer svcOff.Close()
	if svcOff.ShouldAutoStartMCP() {
		t.Fatalf("MCP must remain off after restart")
	}
}

func TestA06_LateVaultReturnDoesNotResurrectStoppedOrClosedMCP(t *testing.T) {
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	vault := newCountingVault(map[string]string{mcpTokenKey: "existing-token"})
	gwPath := filepath.Join(dir, "gateway.toml")

	// Pre-save mcp.enabled=true on disk.
	svcInit, err := New(storage, vault, gwPath, "dev")
	if err != nil {
		t.Fatalf("New init: %v", err)
	}
	port := freeTestPort(t)
	if _, err := svcInit.ConfigureMCP(MCPSettings{Enabled: true, Port: port}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	svcInit.Close()

	// Block vault.Get during StartConfiguredMCP, then turn MCP OFF before unblocking.
	vault.blockCh = make(chan struct{})
	vault.enteredCh = make(chan struct{})
	svc, err := New(storage, vault, gwPath, "dev")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer svc.Close()

	done := make(chan error, 1)
	go func() {
		done <- svc.StartConfiguredMCP()
	}()
	<-vault.enteredCh

	// User turns MCP OFF while Keychain dialog is still open -> must not block on vault!
	st, err := svc.ConfigureMCP(MCPSettings{Enabled: false, Port: port})
	if err != nil || st.MCP.Enabled || st.Running {
		t.Fatalf("disable while starting failed: err=%v enabled=%v running=%v", err, st.MCP.Enabled, st.Running)
	}

	// Unblock late Keychain response -> listener must NOT resurrect!
	close(vault.blockCh)
	if err := <-done; err != nil {
		t.Fatalf("StartConfiguredMCP returned unexpected error: %v", err)
	}
	st, _ = svc.State()
	if st.Running || st.MCP.Enabled || st.MCPStarting {
		t.Fatalf("late recovery resurrected MCP: running=%v enabled=%v starting=%v", st.Running, st.MCP.Enabled, st.MCPStarting)
	}
}

func TestA07_A09_ExplicitUserViewTunnelsChoicePreservedAndMCPJSONNeverCreatesToken(t *testing.T) {
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	vault := newCountingVault(nil)
	gwPath := filepath.Join(dir, "gateway.toml")

	svc, err := New(storage, vault, gwPath, "dev")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer svc.Close()

	// A09: MCPJSON must NOT implicitly create a token when absent.
	if _, err := svc.MCPJSON(); err == nil {
		t.Fatalf("expected MCPJSON to fail when no token exists")
	}
	if vault.data[mcpTokenKey] != "" {
		t.Fatalf("MCPJSON implicitly generated a token!")
	}

	// A07: User explicitly disables viewTunnels before first enable -> must not be overridden on first enable.
	st, err := svc.SetToolPermission("viewTunnels", false)
	if err != nil {
		t.Fatalf("SetToolPermission: %v", err)
	}
	if st.ViewTunnelsDefaultPending {
		t.Fatalf("explicit SetToolPermission(viewTunnels) should clear ViewTunnelsDefaultPending")
	}
	st, err = svc.ConfigureMCP(MCPSettings{Enabled: true, Port: freeTestPort(t)})
	if err != nil {
		t.Fatalf("ConfigureMCP enable: %v", err)
	}
	if st.ToolPermissions.ViewTunnels {
		t.Fatalf("user explicit viewTunnels=false was overwritten on first enable")
	}
}

func TestReview1_RenameWithDeniedVaultPreservesAuthorization(t *testing.T) {
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	if _, err := storage.Update(func(c *conf.Config) error {
		c.Jumpers = []model.Jumper{{ID: 1, SyncID: "jmp-1", Name: "jump", Host: "jump.example.com", Port: 22, User: "ops", AuthType: "ssh_agent"}}
		return nil
	}); err != nil {
		t.Fatalf("seed jumper: %v", err)
	}
	gwPath := filepath.Join(dir, "gateway.toml")

	// Seed an enabled, verified SSH Agent resource on disk.
	seedSvc, err := New(storage, newCountingVault(nil), gwPath, "dev")
	if err != nil {
		t.Fatalf("New seed: %v", err)
	}
	seedRes := Resource{
		ID:             "res-rename",
		Name:           "old-name",
		Type:           "ssh",
		TargetMode:     "direct",
		TargetHost:     "10.0.0.8",
		TargetPort:     22,
		JumperRefs:     []string{"jmp-1"},
		PolicyID:       "ssh-readonly",
		Enabled:        true,
		Username:       "ops",
		AuthType:       "ssh_agent",
		SSHHostKey:     "SHA256:hostkey-1",
		Fingerprint:    "fp-original",
		TimeoutSeconds: 30,
	}
	seedCfg, _ := storage.Load()
	seedTarget, seedChain, _ := seedSvc.resolveStructure(seedCfg, seedRes)
	seedRes.CredentialRoute = credentialRoute(seedTarget, seedChain)
	seedSvc.mu.Lock()
	next := seedSvc.copyData()
	next.Resources = append(next.Resources, seedRes)
	if err := seedSvc.save(next); err != nil {
		seedSvc.mu.Unlock()
		t.Fatalf("save: %v", err)
	}
	seedSvc.mu.Unlock()
	seedSvc.Close()

	// Reopen with vault denied and rename only.
	deniedVault := newCountingVault(nil)
	deniedVault.getErr = cloudsync.ErrVaultDenied
	svc, err := New(storage, deniedVault, gwPath, "dev")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer svc.Close()

	st, err := svc.SaveResource(ResourceInput{
		Resource: Resource{
			ID:             "res-rename",
			Name:           "new-name",
			Type:           "ssh",
			TargetMode:     "direct",
			TargetHost:     "10.0.0.8",
			TargetPort:     22,
			PolicyID:       "ssh-readonly",
			Username:       "ops",
			AuthType:       "ssh_agent",
			TimeoutSeconds: 30,
		},
		JumperIDs: []int{1},
	})
	if err != nil {
		t.Fatalf("SaveResource rename: %v", err)
	}
	rv := st.Resources[0]
	if rv.Name != "new-name" || !rv.Enabled || rv.Fingerprint != "fp-original" || rv.SSHHostKey != "SHA256:hostkey-1" {
		t.Fatalf("rename lost authorization/verification: %+v", rv)
	}
	if rv.Verified || !rv.VerificationPending {
		t.Fatalf("rename must not promote unverified resource into verifiedInSession: verified=%v pending=%v", rv.Verified, rv.VerificationPending)
	}
	g, s, d := deniedVault.totals()
	if g != 0 || s != 0 || d != 0 {
		t.Fatalf("pure metadata rename touched vault: gets=%d sets=%d dels=%d", g, s, d)
	}
}

func TestReview2_PreflightAndPoliciesReflectJumperChange(t *testing.T) {
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	if _, err := storage.Update(func(c *conf.Config) error {
		c.Jumpers = []model.Jumper{{ID: 1, SyncID: "jmp-1", Name: "jump", Host: "jump-a.example.com", Port: 22, User: "ops", AuthType: "ssh_agent"}}
		return nil
	}); err != nil {
		t.Fatalf("seed jumper: %v", err)
	}
	vault := newCountingVault(map[string]string{
		"loris-gateway:dev:fingerprint": "fp-secret-key",
	})
	svc, err := New(storage, vault, filepath.Join(dir, "gateway.toml"), "dev")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer svc.Close()

	// Create resource and compute valid fingerprint for jump-a.
	cfg, _ := storage.Load()
	r := Resource{
		ID:             "res-pf",
		Name:           "app-box",
		Type:           "ssh",
		TargetMode:     "direct",
		TargetHost:     "10.0.0.9",
		TargetPort:     22,
		JumperRefs:     []string{"jmp-1"},
		PolicyID:       "ssh-readonly",
		Enabled:        true,
		Username:       "ops",
		AuthType:       "ssh_agent",
		SSHHostKey:     "SHA256:ok",
		TimeoutSeconds: 30,
	}
	_, _, fp, err := svc.resolve(cfg, r)
	if err != nil || fp == "" {
		t.Fatalf("resolve initial fp: %v %q", err, fp)
	}
	r.Fingerprint = fp
	svc.mu.Lock()
	next := svc.copyData()
	next.Resources = append(next.Resources, r)
	if err := svc.save(next); err != nil {
		svc.mu.Unlock()
		t.Fatalf("save: %v", err)
	}
	svc.verifiedInSession[r.ID] = fp
	svc.mu.Unlock()

	// Before jumper change: preflight reports ready=true.
	pfBefore, err := svc.PreflightSSH(PreflightInput{ResourceID: r.ID, Command: "uptime"})
	if err != nil || !pfBefore.Resource.Ready || !pfBefore.Resource.Verified {
		t.Fatalf("expected ready=true before jumper change: %+v err=%v", pfBefore.Resource, err)
	}

	// Mutate jumper host -> list_resources, preflight_ssh, and ListAgentPolicies must all agree it is NOT verified/ready.
	if _, err := storage.Update(func(c *conf.Config) error {
		c.Jumpers[0].Host = "jump-b.example.com"
		return nil
	}); err != nil {
		t.Fatalf("update jumper: %v", err)
	}
	pfAfter, err := svc.PreflightSSH(PreflightInput{ResourceID: r.ID, Command: "uptime"})
	if err != nil {
		t.Fatalf("PreflightSSH after change: %v", err)
	}
	if pfAfter.Resource.Ready || pfAfter.Resource.Verified {
		t.Fatalf("preflight_ssh still reported ready/verified after jumper host change: %+v", pfAfter.Resource)
	}
	polList, err := svc.ListAgentPolicies()
	if err != nil || len(polList.Resources) != 1 || polList.Resources[0].Verified {
		t.Fatalf("ListAgentPolicies still reported verified after jumper change: %+v err=%v", polList.Resources, err)
	}
}

func TestReview7_RefreshAuthorizationOnlyInvalidatesAffectedResources(t *testing.T) {
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	if _, err := storage.Update(func(c *conf.Config) error {
		c.Jumpers = []model.Jumper{
			{ID: 1, SyncID: "jmp-a", Name: "jump-a", Host: "a.example.com", Port: 22, User: "ops", AuthType: "ssh_agent"},
			{ID: 2, SyncID: "jmp-b", Name: "jump-b", Host: "b.example.com", Port: 22, User: "ops", AuthType: "ssh_agent"},
		}
		return nil
	}); err != nil {
		t.Fatalf("seed jumpers: %v", err)
	}
	vault := newCountingVault(map[string]string{
		"loris-gateway:dev:fingerprint": "fp-secret-key",
	})
	svc, err := New(storage, vault, filepath.Join(dir, "gateway.toml"), "dev")
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer svc.Close()

	cfg, _ := storage.Load()
	makeRes := func(id, name, jmp string) Resource {
		r := Resource{
			ID: id, Name: name, Type: "ssh", TargetMode: "direct", TargetHost: "10.0.0.10", TargetPort: 22,
			JumperRefs: []string{jmp}, PolicyID: "ssh-readonly", Enabled: true, Username: "ops",
			AuthType: "ssh_agent", SSHHostKey: "SHA256:ok", TimeoutSeconds: 30,
		}
		_, _, fp, _ := svc.resolve(cfg, r)
		r.Fingerprint = fp
		return r
	}
	resA := makeRes("res-a", "box-a", "jmp-a")
	resB := makeRes("res-b", "box-b", "jmp-b")

	svc.mu.Lock()
	next := svc.copyData()
	next.Resources = append(next.Resources, resA, resB)
	if err := svc.save(next); err != nil {
		svc.mu.Unlock()
		t.Fatalf("save: %v", err)
	}
	svc.verifiedInSession[resA.ID] = resA.Fingerprint
	svc.verifiedInSession[resB.ID] = resB.Fingerprint
	svc.mu.Unlock()

	// Modify only jump-b -> RefreshAuthorization must keep res-a verified and invalidate only res-b.
	if _, err := storage.Update(func(c *conf.Config) error {
		c.Jumpers[1].Host = "b-changed.example.com"
		return nil
	}); err != nil {
		t.Fatalf("update jump-b: %v", err)
	}
	st, err := svc.RefreshAuthorization()
	if err != nil {
		t.Fatalf("RefreshAuthorization: %v", err)
	}
	var viewA, viewB ResourceView
	for _, rv := range st.Resources {
		if rv.ID == "res-a" {
			viewA = rv
		} else if rv.ID == "res-b" {
			viewB = rv
		}
	}
	if !viewA.Verified || !viewA.Enabled {
		t.Fatalf("unrelated res-a was invalidated: %+v", viewA)
	}
	if viewB.Verified || viewB.Enabled {
		t.Fatalf("affected res-b was not invalidated: %+v", viewB)
	}
}
