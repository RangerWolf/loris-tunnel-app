package biz

import (
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/forward"
	"loris-tunnel/internal/model"
)

type fakeLiveRuntime struct {
	stopped bool
}

func (f *fakeLiveRuntime) Stop() error {
	f.stopped = true
	return nil
}

func (f *fakeLiveRuntime) Done() <-chan struct{} {
	return nil
}

func (f *fakeLiveRuntime) Err() error {
	return nil
}

func (f *fakeLiveRuntime) Events() <-chan forward.RuntimeEvent {
	return nil
}

func TestRunningSSHLocalMetadataOnlyAndPortConflict(t *testing.T) {
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	if _, err := storage.Update(func(c *conf.Config) error {
		c.Jumpers = []model.Jumper{
			{ID: 1, SyncID: "j1", Name: "jump", Host: "127.0.0.1", Port: 22, User: "ops", AuthType: "ssh_agent"},
		}
		c.Tunnels = []model.Tunnel{
			{ID: 1, SyncID: "t1", Name: "icocn-mysql", Provider: model.ProviderSSH, Mode: "local", LocalHost: "127.0.0.1", LocalPort: 3312, RemoteHost: "127.0.0.1", RemotePort: 3306, JumperIDs: []int{1}, Status: "running"},
			{ID: 2, SyncID: "t2", Name: "other-db", Provider: model.ProviderSSH, Mode: "local", LocalHost: "127.0.0.1", LocalPort: 3308, RemoteHost: "127.0.0.1", RemotePort: 3306, JumperIDs: []int{1}, Status: "running"},
		}
		return nil
	}); err != nil {
		t.Fatalf("seed config: %v", err)
	}

	b := NewTunnelBiz(storage)
	rt1 := &fakeLiveRuntime{}
	rt2 := &fakeLiveRuntime{}
	b.mu.Lock()
	b.runs[1] = rt1
	b.runs[2] = rt2
	b.mu.Unlock()

	// 1. Metadata-only edit on running SSH local tunnel succeeds without stopping rt1.
	res, err := b.UpdateRunningSSHLocal(1, model.TunnelPayload{
		Name:        "icocn-mysql-renamed",
		Provider:    model.ProviderSSH,
		Mode:        "local",
		LocalHost:   "127.0.0.1",
		LocalPort:   3312,
		RemoteHost:  "127.0.0.1",
		RemotePort:  3306,
		JumperIDs:   []int{1},
		AutoStart:   true,
		Description: "updated note",
	}, func() int { return 10 }, nil)
	if err != nil {
		t.Fatalf("metadata-only edit failed: %v", err)
	}
	if res.Action != "metadata_only" || res.Restarted || rt1.stopped {
		t.Fatalf("expected metadata_only without stop, got res=%+v stopped=%v", res, rt1.stopped)
	}
	if res.Tunnel.Name != "icocn-mysql-renamed" || res.Tunnel.Description != "updated note" {
		t.Fatalf("metadata not persisted: %+v", res.Tunnel)
	}

	// 2. Changing local port to another running tunnel's port (3308) fails BEFORE stopping rt1.
	_, err = b.UpdateRunningSSHLocal(1, model.TunnelPayload{
		Name:       "icocn-mysql-renamed",
		Provider:   model.ProviderSSH,
		Mode:       "local",
		LocalHost:  "127.0.0.1",
		LocalPort:  3308,
		RemoteHost: "127.0.0.1",
		RemotePort: 3306,
		JumperIDs:  []int{1},
	}, func() int { return 10 }, nil)
	if err == nil || !strings.Contains(err.Error(), "PORT_IN_USE_BY_TUNNEL:other-db:3308") {
		t.Fatalf("expected PORT_IN_USE_BY_TUNNEL:other-db:3308, got %v", err)
	}
	if rt1.stopped {
		t.Fatalf("old tunnel instance was stopped despite pre-check port conflict")
	}

	// 3. Changing local port to an externally occupied port fails BEFORE stopping rt1.
	extLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen external port: %v", err)
	}
	defer extLn.Close()
	extPort := extLn.Addr().(*net.TCPAddr).Port
	_, err = b.UpdateRunningSSHLocal(1, model.TunnelPayload{
		Name:       "icocn-mysql-renamed",
		Provider:   model.ProviderSSH,
		Mode:       "local",
		LocalHost:  "127.0.0.1",
		LocalPort:  extPort,
		RemoteHost: "127.0.0.1",
		RemotePort: 3306,
		JumperIDs:  []int{1},
	}, func() int { return 10 }, nil)
	if err == nil || !strings.Contains(err.Error(), "local listen") {
		t.Fatalf("expected local listen conflict error, got %v", err)
	}
	if rt1.stopped {
		t.Fatalf("old tunnel instance was stopped despite external port conflict")
	}

	// 4. Self-port check: editing tunnel 1 on its own 3312 is recognized as self; 3308 is conflict.
	cfg, _ := storage.Load()
	if !b.isSelfRunningLocalPort(cfg, 1, "127.0.0.1", 3312) {
		t.Fatalf("expected 127.0.0.1:3312 to be recognized as self running port")
	}
	if b.isSelfRunningLocalPort(cfg, 1, "127.0.0.1", 3308) {
		t.Fatalf("3308 must not be recognized as tunnel 1's own port")
	}
	if conflict, ok := b.findRunningPortConflict(cfg, 1, "0.0.0.0", 3308); !ok || conflict.Name != "other-db" {
		t.Fatalf("expected wildcard conflict with other-db on 3308, got %+v %v", conflict, ok)
	}

	// 5. Standard Update() still blocks running tunnels (protects MCP save_tunnel).
	if _, err := b.Update(1, model.TunnelPayload{
		Name: "blocked", Provider: model.ProviderSSH, Mode: "local",
		LocalHost: "127.0.0.1", LocalPort: 3312, RemoteHost: "127.0.0.1", RemotePort: 3306, JumperIDs: []int{1},
	}); err == nil {
		t.Fatalf("standard Update() must still reject running tunnel")
	}
}

func TestReviewP1_3_ManualStopDuringRestartAbortsRollback(t *testing.T) {
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatalf("NewStorage: %v", err)
	}
	if _, err := storage.Update(func(c *conf.Config) error {
		c.Jumpers = []model.Jumper{
			{ID: 1, SyncID: "j1", Name: "jump-1", Host: "127.0.0.1", Port: 1, User: "ops", AuthType: "ssh_agent", TimeoutMs: 200},
			{ID: 2, SyncID: "j2", Name: "jump-2", Host: "127.0.0.1", Port: 1, User: "ops", AuthType: "ssh_agent", TimeoutMs: 200},
		}
		c.Tunnels = []model.Tunnel{
			{ID: 1, SyncID: "t1", Name: "icocn-mysql", Provider: model.ProviderSSH, Mode: "local", LocalHost: "127.0.0.1", LocalPort: 3312, RemoteHost: "127.0.0.1", RemotePort: 3306, JumperIDs: []int{1}, Status: "running"},
		}
		return nil
	}); err != nil {
		t.Fatalf("seed config: %v", err)
	}

	b := NewTunnelBiz(storage)
	rt1 := &fakeLiveRuntime{}
	b.mu.Lock()
	b.runs[1] = rt1
	b.mu.Unlock()

	// Simulate explicit user stop (SetRunning(1, false)) racing while new instance is starting.
	// Hold a dummy TCP listener that accepts and stalls SSH handshake until closed so
	// the start stays deterministically in-flight until the user stops it.
	stallLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen stall ssh: %v", err)
	}
	defer stallLn.Close()
	stallPort := stallLn.Addr().(*net.TCPAddr).Port
	accepted := make(chan struct{}, 1)
	go func() {
		conn, err := stallLn.Accept()
		if err != nil {
			return
		}
		select {
		case accepted <- struct{}{}:
		default:
		}
		<-time.After(3 * time.Second)
		_ = conn.Close()
	}()
	_, _ = storage.Update(func(c *conf.Config) error {
		c.Jumpers[1].Port = stallPort
		c.Jumpers[1].TimeoutMs = 3000
		return nil
	})
	go func() {
		<-accepted
		_, _, _ = b.SetRunning(1, false, func() int { return 10 })
		_ = stallLn.Close()
	}()
	res, err := b.UpdateRunningSSHLocal(1, model.TunnelPayload{
		Name:       "icocn-mysql",
		Provider:   model.ProviderSSH,
		Mode:       "local",
		LocalHost:  "127.0.0.1",
		LocalPort:  3312,
		RemoteHost: "127.0.0.1",
		RemotePort: 3306,
		JumperIDs:  []int{2},
	}, func() int { return 10 }, nil)
	if err != nil {
		t.Fatalf("UpdateRunningSSHLocal err: %v", err)
	}
	if res.Action != "aborted_by_user" || res.RolledBack || b.isRunning(1) {
		t.Fatalf("expected aborted_by_user without rollback/restart, got res=%+v running=%v", res, b.isRunning(1))
	}
}
