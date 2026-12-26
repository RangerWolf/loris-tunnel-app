package main

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"time"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"loris-tunnel/internal/cloudsync"
	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/gateway"
)

func (a *App) systemVault() cloudsync.Vault {
	a.vaultMu.Lock()
	defer a.vaultMu.Unlock()
	if a.vault == nil {
		anchorDir := conf.AnchorDirFromImplicit(conf.ResolveImplicitConfigPath())
		a.vault = cloudsync.NewSystemVault(anchorDir)
	}
	return a.vault
}

func (a *App) initializeGateway() {
	env := a.license.Environment()
	path := filepath.Join(conf.AnchorDirFromImplicit(conf.ResolveImplicitConfigPath()), "gateway", env, "gateway.toml")
	a.gateway, a.gatewayErr = gateway.New(a.storage, a.systemVault(), path, env)
	if a.gatewayErr != nil {
		slog.Error("gateway configuration failed", "error", a.gatewayErr)
		return
	}
	a.gateway.SetDesktop(&appDesktopAdapter{app: a})
	a.gateway.OnSSHCreated(func() {
		wailsruntime.EventsEmit(a.ctx, "gateway:ssh-created")
	})
	a.gateway.OnStateChanged(func() {
		if a.ctx != nil {
			wailsruntime.EventsEmit(a.ctx, "gateway:state-changed")
		}
	})
	if a.gateway.ShouldAutoStartMCP() {
		go func() {
			if err := a.gateway.StartConfiguredMCP(); err != nil {
				slog.Error("MCP could not start", "error", err)
			}
		}()
	}
}

func (a *App) withGateway(fn func(*gateway.Service) (gateway.State, error)) (gateway.State, error) {
	if a.gatewayErr != nil {
		return gateway.State{}, a.gatewayErr
	}
	if a.gateway == nil {
		return gateway.State{}, errors.New("gateway unavailable")
	}
	return fn(a.gateway)
}

func (a *App) GetGateway() (gateway.State, error) {
	return a.withGateway((*gateway.Service).State)
}

func (a *App) SaveGatewayResource(input gateway.ResourceInput) (gateway.State, error) {
	a.configGate.Lock()
	defer a.configGate.Unlock()
	return a.withGateway(func(s *gateway.Service) (gateway.State, error) { return s.SaveResource(input) })
}

func (a *App) RebindGatewayResource(input gateway.RebindInput) (gateway.State, error) {
	a.configGate.Lock()
	defer a.configGate.Unlock()
	return a.withGateway(func(s *gateway.Service) (gateway.State, error) { return s.RebindResource(input) })
}

func (a *App) ResolveDuplicateTunnelAgents(input gateway.ResolveDuplicateInput) (gateway.State, error) {
	a.configGate.Lock()
	defer a.configGate.Unlock()
	return a.withGateway(func(s *gateway.Service) (gateway.State, error) { return s.ResolveDuplicateTunnelAgents(input) })
}

func (a *App) RevealTunnelAgentPassword(tunnelID int, resourceID string) (string, error) {
	if a.gatewayErr != nil {
		return "", a.gatewayErr
	}
	if a.gateway == nil {
		return "", errors.New("gateway unavailable")
	}
	return a.gateway.RevealTunnelAgentPassword(tunnelID, resourceID)
}

func (a *App) DeleteGatewayResource(id string) (gateway.State, error) {
	return a.withGateway(func(s *gateway.Service) (gateway.State, error) { return s.DeleteResource(id) })
}

func (a *App) EnableGatewayResource(id string, enabled bool) (gateway.State, error) {
	return a.withGateway(func(s *gateway.Service) (gateway.State, error) { return s.SetEnabled(id, enabled) })
}

func (a *App) TestGatewayResource(id string) (gateway.State, error) {
	return a.withGateway(func(s *gateway.Service) (gateway.State, error) {
		return s.TestResource(context.Background(), id)
	})
}

func (a *App) RetryGatewayPolicyDefaults() (gateway.State, error) {
	return a.withGateway(func(s *gateway.Service) (gateway.State, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		return s.RetryPolicyDefaults(ctx)
	})
}

func (a *App) GetGatewayPolicyDefaults(kind string) (gateway.Policy, error) {
	if a.gateway == nil {
		return gateway.Policy{}, errors.New("gateway unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return a.gateway.DefaultPolicy(ctx, kind)
}

func (a *App) SaveGatewayPolicy(policy gateway.Policy) (gateway.State, error) {
	return a.withGateway(func(s *gateway.Service) (gateway.State, error) { return s.SavePolicy(policy) })
}

func (a *App) DeleteGatewayPolicy(id string) (gateway.State, error) {
	return a.withGateway(func(s *gateway.Service) (gateway.State, error) { return s.DeletePolicy(id) })
}

func (a *App) ConfigureGatewayMCP(settings gateway.MCPSettings) (gateway.State, error) {
	return a.withGateway(func(s *gateway.Service) (gateway.State, error) { return s.ConfigureMCP(settings) })
}

func (a *App) SetGatewayToolPermission(key string, enabled bool) (gateway.State, error) {
	return a.withGateway(func(s *gateway.Service) (gateway.State, error) { return s.SetToolPermission(key, enabled) })
}

func (a *App) RotateGatewayMCPToken() error {
	_, err := a.withGateway(func(s *gateway.Service) (gateway.State, error) {
		return gateway.State{}, s.RotateMCPToken()
	})
	return err
}

func (a *App) GetGatewayMCPJSON() (string, error) {
	if a.gateway == nil {
		return "", errors.New("gateway unavailable")
	}
	return a.gateway.MCPJSON()
}

func (a *App) checkGatewayTunnelDeletion(id int) error {
	if a.gateway != nil {
		return a.gateway.CheckTunnelDeletion(id)
	}
	return a.gatewayErr
}

func (a *App) refreshGatewayAuthorization() {
	if a.gateway != nil {
		if _, err := a.gateway.RefreshAuthorization(); err != nil {
			slog.Warn("gateway authorization refresh failed", "error", err)
		}
	}
}

func (a *App) TestGatewayConnectionDraft(input gateway.ResourceInput) (gateway.DraftResult, error) {
	if a.gateway == nil {
		return gateway.DraftResult{}, errors.New("gateway unavailable")
	}
	return a.gateway.TestDraft(context.Background(), input)
}

func (a *App) CheckGatewaySSHKey(input gateway.ResourceInput) (gateway.KeyCheckResult, error) {
	if a.gateway == nil {
		return gateway.KeyCheckResult{}, errors.New("gateway unavailable")
	}
	return a.gateway.CheckKeyPath(context.Background(), input)
}

func (a *App) DetectGatewayCLI(input gateway.CLISelection) (gateway.CLIReport, error) {
	if a.gateway == nil {
		return gateway.CLIReport{}, errors.New("gateway unavailable")
	}
	return a.gateway.DetectCLI(context.Background(), input)
}
