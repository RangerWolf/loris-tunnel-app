package biz

import (
	"context"
	"path/filepath"
	"testing"

	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/devtunnel"
	"loris-tunnel/internal/model"
)

func TestDevTunnelResumeIDs(t *testing.T) {
	tunnels := []model.Tunnel{
		{ID: 1, Provider: model.ProviderDevTunnel, AutoStart: true, Status: "auth_required"},
		{ID: 2, Provider: model.ProviderDevTunnel, AutoStart: true, ManuallyStopped: true, Status: "stopped"},
		{ID: 3, Provider: model.ProviderDevTunnel, Status: "auth_required"},
		{ID: 4, Provider: model.ProviderDevTunnel, Status: "stopped"},
		{ID: 5, AutoStart: true, Status: "stopped"},
		{ID: 6, Provider: model.ProviderDevTunnel, AutoStart: true, Status: "running"},
	}
	got := devTunnelResumeIDs(tunnels, func(id int) bool { return id == 6 })
	if len(got) != 2 || got[0] != 1 || got[1] != 3 {
		t.Fatalf("ids = %v", got)
	}
}

func TestResumeDevTunnelsDoesNotStartWithoutLogin(t *testing.T) {
	dir := t.TempDir()
	storage, err := conf.NewStorage(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	b := NewTunnelBiz(storage)
	b.dev = devtunnel.NewClient(filepath.Join(dir, "missing-devtunnel"))
	_, err = storage.Update(func(cfg *conf.Config) error {
		cfg.Tunnels = []model.Tunnel{{
			ID: 1, Name: "web", Provider: model.ProviderDevTunnel, AutoStart: true, Status: "auth_required",
		}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := b.ResumeDevTunnelsAfterLogin(context.Background(), 0)
	if err == nil || resumed != 0 {
		t.Fatalf("resumed=%d err=%v", resumed, err)
	}
	items, err := b.List()
	if err != nil || len(items) != 1 || items[0].Status != "auth_required" {
		t.Fatalf("err=%v items=%+v", err, items)
	}
}
