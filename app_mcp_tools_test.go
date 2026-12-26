package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"loris-tunnel/internal/biz"
	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/gateway"
	"loris-tunnel/internal/model"
)

func newTestDesktopAdapter(t *testing.T) (*appDesktopAdapter, *conf.Storage) {
	t.Helper()
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = storage.Update(func(c *conf.Config) error {
		c.Groups = []model.TunnelGroup{{ID: 9, Name: "prod"}}
		c.Jumpers = []model.Jumper{
			{
				ID:               1,
				Name:             "prod-jump",
				Host:             "10.0.0.1",
				Port:             22,
				User:             "ops",
				AuthType:         "password",
				Password:         "TOP-SECRET-PASSWORD",
				KeyPath:          "/Users/secret/.ssh/id_rsa",
				Notes:            "PRIVATE-NOTE",
				NeedsCredentials: true,
			},
		}
		c.Tunnels = []model.Tunnel{
			{
				ID:          1,
				Name:        "db-local",
				Provider:    model.ProviderSSH,
				GroupID:     9,
				Mode:        "local",
				JumperIDs:   []int{1},
				LocalHost:   "127.0.0.1",
				LocalPort:   13306,
				RemoteHost:  "10.0.0.2",
				RemotePort:  3306,
				AutoStart:   true,
				Status:      "stopped",
				Description: "KEEP-DESCRIPTION",
			},
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	app := &App{
		storage: storage,
		jumper:  biz.NewJumperBiz(storage),
		group:   biz.NewGroupBiz(storage),
		tunnel:  biz.NewTunnelBiz(storage),
	}
	return &appDesktopAdapter{app: app}, storage
}

func TestAppDesktopAdapterSecurityAndPartialUpdates(t *testing.T) {
	adapter, storage := newTestDesktopAdapter(t)
	ctx := context.Background()

	// M01 & M04: list_tunnels and list_providers never leak passwords, key paths, or notes.
	tunnelsRes, err := adapter.ListTunnels(ctx, gateway.ListTunnelsInput{})
	if err != nil {
		t.Fatalf("ListTunnels: %v", err)
	}
	if tunnelsRes.Total != 1 || len(tunnelsRes.Tunnels) != 1 || tunnelsRes.Tunnels[0].Name != "db-local" {
		t.Fatalf("unexpected ListTunnels: %+v", tunnelsRes)
	}
	provRes, err := adapter.ListProviders(ctx, gateway.ListProvidersInput{})
	if err != nil {
		t.Fatalf("ListProviders: %v", err)
	}
	raw, _ := json.Marshal(struct {
		T any
		P any
	}{tunnelsRes, provRes})
	for _, secret := range []string{"TOP-SECRET-PASSWORD", "/Users/secret/.ssh/id_rsa", "PRIVATE-NOTE"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("secret %q leaked into MCP output: %s", secret, string(raw))
		}
	}

	// P3 #7: ListTunnels supports searching by port and host:port.
	for _, pat := range []string{"13306", "127.0.0.1:13306", "10.0.0.2:3306"} {
		found, err := adapter.ListTunnels(ctx, gateway.ListTunnelsInput{Pattern: pat})
		if err != nil || found.Total != 1 {
			t.Fatalf("ListTunnels pattern=%q: total=%d err=%v", pat, found.Total, err)
		}
	}

	// M02: Stopping an already stopped tunnel is idempotent (changed=false).
	runRes, err := adapter.SetTunnelRunning(ctx, gateway.SetTunnelRunningInput{TunnelID: 1, Running: false, Confirmed: true})
	if err != nil || runRes.Changed || runRes.Status != "stopped" {
		t.Fatalf("idempotent stop = %+v, err=%v", runRes, err)
	}

	// M03: Partial update preserves GroupID, Description, AutoStart; rejects provider switch.
	// P2 #4: Cross-provider fields are rejected with INVALID_ARGUMENT.
	if _, err := adapter.SaveTunnel(ctx, gateway.SaveTunnelInput{
		TunnelID: 1, Hostname: "cf.example.com", Confirmed: true,
	}); err == nil || !strings.Contains(err.Error(), "INVALID_ARGUMENT") {
		t.Fatalf("expected INVALID_ARGUMENT when passing hostname to SSH tunnel, got %v", err)
	}
	if _, err := adapter.SaveTunnel(ctx, gateway.SaveTunnelInput{
		TunnelID: 1, Provider: "frp", Confirmed: true,
	}); err == nil || !strings.Contains(err.Error(), "LOCAL_ACTION_REQUIRED") {
		t.Fatalf("expected LOCAL_ACTION_REQUIRED on provider change, got %v", err)
	}
	updRes, err := adapter.SaveTunnel(ctx, gateway.SaveTunnelInput{
		TunnelID: 1, Name: "db-local-renamed", Confirmed: true,
	})
	if err != nil || updRes.Created || updRes.TunnelID != 1 {
		t.Fatalf("SaveTunnel update = %+v, err=%v", updRes, err)
	}
	cfg, _ := storage.Load()
	if cfg.Tunnels[0].Name != "db-local-renamed" || cfg.Tunnels[0].GroupID != 9 || cfg.Tunnels[0].Description != "KEEP-DESCRIPTION" || !cfg.Tunnels[0].AutoStart {
		t.Fatalf("partial update clobbered preserved fields: %+v", cfg.Tunnels[0])
	}

	// M03: New SSH tunnel defaults to stopped and autoStart=false.
	localPort := 15432
	remotePort := 5432
	createRes, err := adapter.SaveTunnel(ctx, gateway.SaveTunnelInput{
		Name: "pg-new", Provider: "ssh", Mode: "local",
		LocalHost: "127.0.0.1", LocalPort: &localPort,
		RemoteHost: "10.0.0.3", RemotePort: &remotePort,
		JumperIDs: []int{1}, Confirmed: true,
	})
	if err != nil || !createRes.Created || createRes.Status != "stopped" {
		t.Fatalf("SaveTunnel create = %+v, err=%v", createRes, err)
	}

	// M05: SaveJumper creates ssh_agent jumper with strict host verification;
	// allows renaming password jumper but blocks changing host/user/port on password jumper.
	jCreate, err := adapter.SaveJumper(ctx, gateway.SaveJumperInput{
		Name: "agent-jump", Host: "10.0.0.9", User: "ubuntu", Confirmed: true,
	})
	if err != nil || !jCreate.Created {
		t.Fatalf("SaveJumper create = %+v, err=%v", jCreate, err)
	}
	cfg, _ = storage.Load()
	createdJumper := cfg.Jumpers[len(cfg.Jumpers)-1]
	if createdJumper.AuthType != "ssh_agent" || createdJumper.Port != 22 || createdJumper.BypassHostVerification {
		t.Fatalf("unexpected created jumper security defaults: %+v", createdJumper)
	}
	if _, err := adapter.SaveJumper(ctx, gateway.SaveJumperInput{
		JumperID: 1, Host: "10.0.0.99", Confirmed: true,
	}); err == nil || !strings.Contains(err.Error(), "LOCAL_ACTION_REQUIRED") {
		t.Fatalf("expected LOCAL_ACTION_REQUIRED when changing host of password jumper, got %v", err)
	}
	if _, err := adapter.SaveJumper(ctx, gateway.SaveJumperInput{
		JumperID: 1, Name: "prod-jump-renamed", Confirmed: true,
	}); err != nil {
		t.Fatalf("safe rename of password jumper failed: %v", err)
	}
	// P2 #3: Renaming a NeedsCredentials jumper must preserve NeedsCredentials=true.
	cfg, _ = storage.Load()
	if !cfg.Jumpers[0].NeedsCredentials {
		t.Fatalf("renaming jumper via MCP cleared NeedsCredentials: %+v", cfg.Jumpers[0])
	}
}
