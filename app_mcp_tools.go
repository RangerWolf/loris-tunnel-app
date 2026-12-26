package main

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	wailsruntime "github.com/wailsapp/wails/v2/pkg/runtime"

	"loris-tunnel/internal/biz"
	"loris-tunnel/internal/gateway"
	"loris-tunnel/internal/model"
)

type appDesktopAdapter struct {
	app *App
}

func (d *appDesktopAdapter) emitDesktopChanged(action string, id int) {
	if d.app == nil || d.app.ctx == nil {
		return
	}
	wailsruntime.EventsEmit(d.app.ctx, "mcp:desktop-changed", map[string]any{
		"action": action,
		"id":     id,
	})
}

func sanitizePublicURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

func summarizeTunnel(t model.Tunnel) gateway.DesktopTunnelSummary {
	provider := t.ProviderName()
	summary := gateway.DesktopTunnelSummary{
		ID:         t.ID,
		Name:       t.Name,
		Provider:   provider,
		Mode:       t.Mode,
		LocalHost:  t.LocalHost,
		LocalPort:  t.LocalPort,
		RemoteHost: t.RemoteHost,
		RemotePort: t.RemotePort,
		PublicURL:  sanitizePublicURL(t.PublicURL),
		Status:     t.Status,
		AutoStart:  t.AutoStart,
	}
	if len(t.JumperIDs) > 0 {
		summary.JumperIDs = slices.Clone(t.JumperIDs)
	}
	switch provider {
	case model.ProviderDevTunnel:
		if t.DevTunnel != nil {
			summary.LocalHost = t.DevTunnel.LocalHost
			summary.LocalPort = t.DevTunnel.LocalPort
			if summary.PublicURL == "" {
				summary.PublicURL = sanitizePublicURL(t.DevTunnel.LastPublicURL)
			}
		}
	case model.ProviderCloudflare:
		if t.Cloudflare != nil {
			summary.LocalHost = t.Cloudflare.LocalHost
			summary.LocalPort = t.Cloudflare.LocalPort
			if summary.PublicURL == "" && t.Cloudflare.Hostname != "" {
				summary.PublicURL = "https://" + t.Cloudflare.Hostname
			}
		}
	case model.ProviderFRP:
		if t.FRP != nil {
			summary.RemotePort = t.FRP.RemotePort
			if summary.PublicURL == "" && t.FRP.Domain != "" {
				summary.PublicURL = "http://" + t.FRP.Domain
			}
		}
	}
	return summary
}

func (d *appDesktopAdapter) ListTunnels(ctx context.Context, input gateway.ListTunnelsInput) (gateway.ListTunnelsResult, error) {
	d.app.configGate.Lock()
	defer d.app.configGate.Unlock()
	if err := ctx.Err(); err != nil {
		return gateway.ListTunnelsResult{}, err
	}
	if err := d.app.ensureReady(); err != nil {
		return gateway.ListTunnelsResult{}, gateway.NewDesktopError("UNAVAILABLE", "desktop service is not ready")
	}
	items, err := d.app.tunnel.List()
	if err != nil {
		return gateway.ListTunnelsResult{}, gateway.NewDesktopError("OPERATION_FAILED", "failed to read tunnels")
	}

	providerFilter := strings.ToLower(strings.TrimSpace(input.Provider))
	statusFilter := strings.ToLower(strings.TrimSpace(input.Status))
	pattern := strings.ToLower(strings.TrimSpace(input.Pattern))

	matched := make([]gateway.DesktopTunnelSummary, 0, len(items))
	for _, t := range items {
		summary := summarizeTunnel(t)
		if providerFilter != "" && strings.ToLower(summary.Provider) != providerFilter {
			continue
		}
		if statusFilter != "" && strings.ToLower(summary.Status) != statusFilter {
			continue
		}
		if pattern != "" {
			parts := []string{
				summary.Name, summary.Provider, summary.Mode,
				summary.LocalHost, summary.RemoteHost, summary.PublicURL,
			}
			if summary.LocalPort > 0 {
				portStr := strconv.Itoa(summary.LocalPort)
				parts = append(parts, portStr)
				if summary.LocalHost != "" {
					parts = append(parts, net.JoinHostPort(summary.LocalHost, portStr))
				}
			}
			if summary.RemotePort > 0 {
				portStr := strconv.Itoa(summary.RemotePort)
				parts = append(parts, portStr)
				if summary.RemoteHost != "" {
					parts = append(parts, net.JoinHostPort(summary.RemoteHost, portStr))
				}
			}
			haystack := strings.ToLower(strings.Join(parts, " "))
			if !strings.Contains(haystack, pattern) {
				continue
			}
		}
		matched = append(matched, summary)
	}
	sort.Slice(matched, func(i, j int) bool { return matched[i].ID < matched[j].ID })

	total := len(matched)
	offset := input.Offset
	if offset < 0 {
		offset = 0
	}
	limit := input.Limit
	if limit <= 0 {
		limit = 100
	}
	if limit > 500 {
		limit = 500
	}
	if offset >= total {
		return gateway.ListTunnelsResult{Tunnels: []gateway.DesktopTunnelSummary{}, Total: total, HasMore: false}, nil
	}
	end := offset + limit
	hasMore := false
	if end < total {
		hasMore = true
	} else {
		end = total
	}
	return gateway.ListTunnelsResult{
		Tunnels: matched[offset:end],
		Total:   total,
		HasMore: hasMore,
	}, nil
}

func (d *appDesktopAdapter) SetTunnelRunning(ctx context.Context, input gateway.SetTunnelRunningInput) (gateway.SetTunnelRunningResult, error) {
	d.app.configGate.Lock()
	defer d.app.configGate.Unlock()
	if err := ctx.Err(); err != nil {
		return gateway.SetTunnelRunningResult{}, err
	}
	if err := d.app.ensureReady(); err != nil {
		return gateway.SetTunnelRunningResult{}, gateway.NewDesktopError("UNAVAILABLE", "desktop service is not ready")
	}
	updated, changed, err := d.app.tunnel.SetRunning(input.TunnelID, input.Running, d.app.tunnelStartLimit)
	if err != nil {
		switch {
		case errors.Is(err, biz.ErrTunnelNotFound):
			return gateway.SetTunnelRunningResult{}, gateway.NewDesktopError("TUNNEL_NOT_FOUND", "tunnel not found")
		case errors.Is(err, biz.ErrTunnelBusy):
			return gateway.SetTunnelRunningResult{}, gateway.NewDesktopError("TUNNEL_BUSY", "tunnel is already starting")
		case errors.Is(err, biz.ErrFreePlanRunningLimit):
			return gateway.SetTunnelRunningResult{}, gateway.NewDesktopError("RUNNING_LIMIT_EXCEEDED", "running tunnel limit reached")
		default:
			return gateway.SetTunnelRunningResult{}, gateway.NewDesktopError("OPERATION_FAILED", "could not change tunnel running state")
		}
	}
	if changed {
		d.emitDesktopChanged("set_tunnel_running", updated.ID)
	}
	return gateway.SetTunnelRunningResult{
		TunnelID: updated.ID,
		Status:   updated.Status,
		Changed:  changed,
	}, nil
}

func validMCPPort(p *int) (int, bool) {
	if p == nil {
		return 0, true
	}
	if *p < 1 || *p > 65535 {
		return 0, false
	}
	return *p, true
}

func (d *appDesktopAdapter) SaveTunnel(ctx context.Context, input gateway.SaveTunnelInput) (gateway.SaveTunnelResult, error) {
	d.app.configGate.Lock()
	defer d.app.configGate.Unlock()
	if err := ctx.Err(); err != nil {
		return gateway.SaveTunnelResult{}, err
	}
	if err := d.app.ensureReady(); err != nil {
		return gateway.SaveTunnelResult{}, gateway.NewDesktopError("UNAVAILABLE", "desktop service is not ready")
	}
	localPort, ok := validMCPPort(input.LocalPort)
	if !ok {
		return gateway.SaveTunnelResult{}, gateway.NewDesktopError("INVALID_ARGUMENT", "local_port must be between 1 and 65535")
	}
	remotePort, ok := validMCPPort(input.RemotePort)
	if !ok {
		return gateway.SaveTunnelResult{}, gateway.NewDesktopError("INVALID_ARGUMENT", "remote_port must be between 1 and 65535")
	}

	if input.TunnelID == 0 {
		return d.createTunnelLocked(input, localPort, remotePort)
	}
	return d.updateTunnelLocked(input, localPort, remotePort)
}

func validateProviderFields(provider, mode string, input gateway.SaveTunnelInput) error {
	hasRemoteHost := strings.TrimSpace(input.RemoteHost) != ""
	hasRemotePort := input.RemotePort != nil
	hasJumpers := len(input.JumperIDs) > 0
	hasDev := strings.TrimSpace(input.DevTunnelID) != "" || strings.TrimSpace(input.DevTunnelAccess) != ""
	hasCF := strings.TrimSpace(input.CloudflareID) != ""
	hasHostname := strings.TrimSpace(input.Hostname) != ""
	hasFRP := strings.TrimSpace(input.FRPServerID) != "" || strings.TrimSpace(input.FRPProxyName) != ""

	switch provider {
	case model.ProviderSSH:
		if hasDev || hasCF || hasHostname || hasFRP {
			return gateway.NewDesktopError("INVALID_ARGUMENT", "SSH tunnel does not accept Dev Tunnel, Cloudflare, or FRP fields")
		}
		if mode == "dynamic" && (hasRemoteHost || hasRemotePort) {
			return gateway.NewDesktopError("INVALID_ARGUMENT", "SSH dynamic tunnel does not accept remote_host or remote_port")
		}
	case model.ProviderDevTunnel:
		if hasRemoteHost || hasRemotePort || hasJumpers || hasCF || hasHostname || hasFRP {
			return gateway.NewDesktopError("INVALID_ARGUMENT", "Dev Tunnel does not accept SSH, Cloudflare, or FRP fields")
		}
	case model.ProviderCloudflare:
		if hasRemoteHost || hasRemotePort || hasJumpers || hasDev || hasFRP {
			return gateway.NewDesktopError("INVALID_ARGUMENT", "Cloudflare tunnel does not accept SSH, Dev Tunnel, or FRP fields")
		}
	case model.ProviderFRP:
		if hasRemoteHost || hasJumpers || hasDev || hasCF {
			return gateway.NewDesktopError("INVALID_ARGUMENT", "FRP tunnel does not accept SSH, Dev Tunnel, or Cloudflare fields")
		}
		if mode == "http" && hasRemotePort {
			return gateway.NewDesktopError("INVALID_ARGUMENT", "FRP HTTP tunnel does not accept remote_port")
		}
		if mode == "tcp" && hasHostname {
			return gateway.NewDesktopError("INVALID_ARGUMENT", "FRP TCP tunnel does not accept hostname")
		}
	}
	return nil
}

func (d *appDesktopAdapter) createTunnelLocked(input gateway.SaveTunnelInput, localPort, remotePort int) (gateway.SaveTunnelResult, error) {
	provider := strings.ToLower(strings.TrimSpace(input.Provider))
	mode := strings.ToLower(strings.TrimSpace(input.Mode))
	if err := validateProviderFields(provider, mode, input); err != nil {
		return gateway.SaveTunnelResult{}, err
	}
	name := strings.TrimSpace(input.Name)
	localHost := strings.TrimSpace(input.LocalHost)
	if localHost == "" {
		localHost = "127.0.0.1"
	}

	payload := model.TunnelPayload{
		Name:       name,
		Provider:   provider,
		Mode:       mode,
		LocalHost:  localHost,
		LocalPort:  localPort,
		RemoteHost: strings.TrimSpace(input.RemoteHost),
		RemotePort: remotePort,
		AutoStart:  false,
		Status:     "stopped",
	}

	switch provider {
	case model.ProviderSSH:
		if mode != "local" && mode != "remote" && mode != "dynamic" {
			return gateway.SaveTunnelResult{}, gateway.NewDesktopError("INVALID_ARGUMENT", "SSH mode must be local, remote, or dynamic")
		}
		if len(input.JumperIDs) == 0 {
			return gateway.SaveTunnelResult{}, gateway.NewDesktopError("INVALID_ARGUMENT", "jumper_ids is required for SSH tunnels")
		}
		payload.JumperIDs = slices.Clone(input.JumperIDs)
		if mode == "dynamic" {
			payload.RemoteHost = ""
			payload.RemotePort = 0
		}
	case model.ProviderDevTunnel:
		if mode != "http" && mode != "https" && mode != "auto" {
			return gateway.SaveTunnelResult{}, gateway.NewDesktopError("INVALID_ARGUMENT", "Dev Tunnel mode must be http, https, or auto")
		}
		access := strings.ToLower(strings.TrimSpace(input.DevTunnelAccess))
		if access == "" {
			access = "private"
		}
		if access != "private" {
			return gateway.SaveTunnelResult{}, gateway.NewDesktopError("LOCAL_ACTION_REQUIRED", "Creating a public Dev Tunnel requires local desktop confirmation")
		}
		payload.DevTunnel = &model.DevTunnelConfig{
			TunnelID:  strings.TrimSpace(input.DevTunnelID),
			LocalHost: localHost,
			LocalPort: localPort,
			Protocol:  mode,
			Access:    access,
		}
	case model.ProviderCloudflare:
		if mode != "http" && mode != "https" {
			return gateway.SaveTunnelResult{}, gateway.NewDesktopError("INVALID_ARGUMENT", "Cloudflare mode must be http or https")
		}
		if strings.TrimSpace(input.CloudflareID) == "" {
			return gateway.SaveTunnelResult{}, gateway.NewDesktopError("LOCAL_ACTION_REQUIRED", "Creating a new Cloudflare named tunnel requires local desktop login")
		}
		payload.Cloudflare = &model.CloudflareTunnelConfig{
			TunnelID:  strings.TrimSpace(input.CloudflareID),
			LocalHost: localHost,
			LocalPort: localPort,
			Protocol:  mode,
			Hostname:  strings.TrimSpace(input.Hostname),
		}
	case model.ProviderFRP:
		if mode != "tcp" && mode != "http" {
			return gateway.SaveTunnelResult{}, gateway.NewDesktopError("INVALID_ARGUMENT", "FRP mode must be tcp or http")
		}
		payload.FRP = &model.FRPTunnelConfig{
			ServerID:   strings.TrimSpace(input.FRPServerID),
			ProxyName:  strings.TrimSpace(input.FRPProxyName),
			RemotePort: remotePort,
			Domain:     strings.TrimSpace(input.Hostname),
		}
	default:
		return gateway.SaveTunnelResult{}, gateway.NewDesktopError("INVALID_ARGUMENT", "unsupported provider")
	}

	created, err := d.app.tunnel.Create(payload)
	if err != nil {
		return gateway.SaveTunnelResult{}, gateway.NewDesktopError("INVALID_ARGUMENT", "tunnel validation or creation failed")
	}
	d.emitDesktopChanged("save_tunnel", created.ID)
	return gateway.SaveTunnelResult{
		TunnelID: created.ID,
		Created:  true,
		Status:   created.Status,
	}, nil
}

func (d *appDesktopAdapter) updateTunnelLocked(input gateway.SaveTunnelInput, localPort, remotePort int) (gateway.SaveTunnelResult, error) {
	items, err := d.app.tunnel.List()
	if err != nil {
		return gateway.SaveTunnelResult{}, gateway.NewDesktopError("OPERATION_FAILED", "failed to load tunnels")
	}
	var existing *model.Tunnel
	for i := range items {
		if items[i].ID == input.TunnelID {
			existing = &items[i]
			break
		}
	}
	if existing == nil {
		return gateway.SaveTunnelResult{}, gateway.NewDesktopError("TUNNEL_NOT_FOUND", "tunnel not found")
	}
	if existing.Status == "running" || existing.Status == "starting" || existing.Status == "reconnecting" {
		return gateway.SaveTunnelResult{}, gateway.NewDesktopError("TUNNEL_RUNNING", "stop the tunnel before modifying it")
	}

	provider := existing.ProviderName()
	if reqProv := strings.ToLower(strings.TrimSpace(input.Provider)); reqProv != "" && reqProv != provider {
		return gateway.SaveTunnelResult{}, gateway.NewDesktopError("LOCAL_ACTION_REQUIRED", "changing tunnel provider must be done in the desktop app")
	}
	effectiveMode := existing.Mode
	if v := strings.ToLower(strings.TrimSpace(input.Mode)); v != "" {
		effectiveMode = v
	}
	if err := validateProviderFields(provider, effectiveMode, input); err != nil {
		return gateway.SaveTunnelResult{}, err
	}

	// Partial update: preserve group, description, autoStart, and provider-specific configs.
	payload := model.TunnelPayload{
		Name:        existing.Name,
		Provider:    provider,
		GroupID:     existing.GroupID,
		Mode:        existing.Mode,
		JumperIDs:   slices.Clone(existing.JumperIDs),
		LocalHost:   existing.LocalHost,
		LocalPort:   existing.LocalPort,
		RemoteHost:  existing.RemoteHost,
		RemotePort:  existing.RemotePort,
		AutoStart:   existing.AutoStart,
		Status:      existing.Status,
		Description: existing.Description,
	}
	if existing.DevTunnel != nil {
		cp := *existing.DevTunnel
		payload.DevTunnel = &cp
	}
	if existing.Cloudflare != nil {
		cp := *existing.Cloudflare
		payload.Cloudflare = &cp
	}
	if existing.FRP != nil {
		cp := *existing.FRP
		payload.FRP = &cp
	}

	if v := strings.TrimSpace(input.Name); v != "" {
		payload.Name = v
	}
	if v := strings.ToLower(strings.TrimSpace(input.Mode)); v != "" {
		payload.Mode = v
	}
	if v := strings.TrimSpace(input.LocalHost); v != "" {
		payload.LocalHost = v
	}
	if input.LocalPort != nil {
		payload.LocalPort = localPort
	}
	if v := strings.TrimSpace(input.RemoteHost); v != "" {
		payload.RemoteHost = v
	}
	if input.RemotePort != nil {
		payload.RemotePort = remotePort
	}
	if len(input.JumperIDs) > 0 && provider == model.ProviderSSH {
		payload.JumperIDs = slices.Clone(input.JumperIDs)
	}

	switch provider {
	case model.ProviderDevTunnel:
		if payload.DevTunnel != nil {
			if v := strings.TrimSpace(input.LocalHost); v != "" {
				payload.DevTunnel.LocalHost = v
			}
			if input.LocalPort != nil {
				payload.DevTunnel.LocalPort = localPort
			}
			if v := strings.ToLower(strings.TrimSpace(input.Mode)); v != "" {
				payload.DevTunnel.Protocol = v
			}
			if v := strings.TrimSpace(input.DevTunnelID); v != "" {
				payload.DevTunnel.TunnelID = v
			}
			if v := strings.ToLower(strings.TrimSpace(input.DevTunnelAccess)); v != "" && v != payload.DevTunnel.Access {
				if v != "private" {
					return gateway.SaveTunnelResult{}, gateway.NewDesktopError("LOCAL_ACTION_REQUIRED", "widening Dev Tunnel access scope requires local desktop confirmation")
				}
				payload.DevTunnel.Access = v
			}
		}
	case model.ProviderCloudflare:
		if payload.Cloudflare != nil {
			if v := strings.TrimSpace(input.LocalHost); v != "" {
				payload.Cloudflare.LocalHost = v
			}
			if input.LocalPort != nil {
				payload.Cloudflare.LocalPort = localPort
			}
			if v := strings.ToLower(strings.TrimSpace(input.Mode)); v != "" {
				payload.Cloudflare.Protocol = v
			}
			if v := strings.TrimSpace(input.CloudflareID); v != "" {
				payload.Cloudflare.TunnelID = v
			}
			if v := strings.TrimSpace(input.Hostname); v != "" {
				payload.Cloudflare.Hostname = v
			}
		}
	case model.ProviderFRP:
		if payload.FRP != nil {
			if v := strings.TrimSpace(input.FRPServerID); v != "" {
				payload.FRP.ServerID = v
			}
			if v := strings.TrimSpace(input.FRPProxyName); v != "" {
				payload.FRP.ProxyName = v
			}
			if input.RemotePort != nil {
				payload.FRP.RemotePort = remotePort
			}
			if v := strings.TrimSpace(input.Hostname); v != "" {
				payload.FRP.Domain = v
			}
		}
	}

	updated, err := d.app.tunnel.Update(input.TunnelID, payload)
	if err != nil {
		return gateway.SaveTunnelResult{}, gateway.NewDesktopError("INVALID_ARGUMENT", "tunnel validation or update failed")
	}
	d.app.refreshGatewayAuthorization()
	d.emitDesktopChanged("save_tunnel", updated.ID)
	return gateway.SaveTunnelResult{
		TunnelID: updated.ID,
		Created:  false,
		Status:   updated.Status,
	}, nil
}

func (d *appDesktopAdapter) ListProviders(ctx context.Context, input gateway.ListProvidersInput) (gateway.ListProvidersResult, error) {
	d.app.configGate.Lock()
	defer d.app.configGate.Unlock()
	if err := ctx.Err(); err != nil {
		return gateway.ListProvidersResult{}, err
	}
	if err := d.app.ensureReady(); err != nil {
		return gateway.ListProvidersResult{}, gateway.NewDesktopError("UNAVAILABLE", "desktop service is not ready")
	}
	cfg, err := d.app.storage.Load()
	if err != nil {
		return gateway.ListProvidersResult{}, gateway.NewDesktopError("OPERATION_FAILED", "failed to load local provider summary")
	}

	filter := strings.ToLower(strings.TrimSpace(input.Provider))
	tunnelCounts := map[string]int{}
	for _, t := range cfg.Tunnels {
		tunnelCounts[t.ProviderName()]++
	}

	providers := []gateway.DesktopProviderSummary{}
	addProvider := func(name string, configured bool, count int, note string) {
		if filter != "" && filter != name {
			return
		}
		providers = append(providers, gateway.DesktopProviderSummary{
			Provider:   name,
			Configured: configured,
			ItemCount:  count,
			StatusNote: note,
		})
	}
	addProvider(model.ProviderSSH, len(cfg.Jumpers) > 0, len(cfg.Jumpers), "")
	addProvider(model.ProviderDevTunnel, tunnelCounts[model.ProviderDevTunnel] > 0, tunnelCounts[model.ProviderDevTunnel], "local_summary_only")
	addProvider(model.ProviderCloudflare, tunnelCounts[model.ProviderCloudflare] > 0, tunnelCounts[model.ProviderCloudflare], "local_summary_only")
	addProvider(model.ProviderFRP, tunnelCounts[model.ProviderFRP] > 0, tunnelCounts[model.ProviderFRP], "local_summary_only")

	jumpers := []gateway.DesktopJumperSummary{}
	if filter == "" || filter == model.ProviderSSH {
		for _, j := range cfg.Jumpers {
			jumpers = append(jumpers, gateway.DesktopJumperSummary{
				ID:               j.ID,
				Name:             j.Name,
				Host:             j.Host,
				Port:             j.Port,
				User:             j.User,
				AuthType:         j.AuthType,
				NeedsCredentials: j.NeedsCredentials,
			})
		}
		sort.Slice(jumpers, func(i, j int) bool { return jumpers[i].ID < jumpers[j].ID })
	}
	return gateway.ListProvidersResult{
		Providers: providers,
		Jumpers:   jumpers,
	}, nil
}

func (d *appDesktopAdapter) SaveJumper(ctx context.Context, input gateway.SaveJumperInput) (gateway.SaveJumperResult, error) {
	d.app.configGate.Lock()
	defer d.app.configGate.Unlock()
	if err := ctx.Err(); err != nil {
		return gateway.SaveJumperResult{}, err
	}
	if err := d.app.ensureReady(); err != nil {
		return gateway.SaveJumperResult{}, gateway.NewDesktopError("UNAVAILABLE", "desktop service is not ready")
	}
	port, ok := validMCPPort(input.Port)
	if !ok {
		return gateway.SaveJumperResult{}, gateway.NewDesktopError("INVALID_ARGUMENT", "port must be between 1 and 65535")
	}

	if input.JumperID == 0 {
		if port == 0 {
			port = 22
		}
		payload := model.JumperPayload{
			Name:                   strings.TrimSpace(input.Name),
			Host:                   strings.TrimSpace(input.Host),
			Port:                   port,
			User:                   strings.TrimSpace(input.User),
			AuthType:               "ssh_agent",
			BypassHostVerification: false,
		}
		created, err := d.app.jumper.Create(payload)
		if err != nil {
			return gateway.SaveJumperResult{}, gateway.NewDesktopError("INVALID_ARGUMENT", "jumper validation or creation failed")
		}
		d.emitDesktopChanged("save_jumper", created.ID)
		return gateway.SaveJumperResult{JumperID: created.ID, Created: true}, nil
	}

	cfg, err := d.app.storage.Load()
	if err != nil {
		return gateway.SaveJumperResult{}, gateway.NewDesktopError("OPERATION_FAILED", "failed to load jumpers")
	}
	var existing *model.Jumper
	for i := range cfg.Jumpers {
		if cfg.Jumpers[i].ID == input.JumperID {
			existing = &cfg.Jumpers[i]
			break
		}
	}
	if existing == nil {
		return gateway.SaveJumperResult{}, gateway.NewDesktopError("JUMPER_NOT_FOUND", "jumper not found")
	}

	nextHost := existing.Host
	if v := strings.TrimSpace(input.Host); v != "" {
		nextHost = v
	}
	nextPort := existing.Port
	if input.Port != nil {
		nextPort = port
	}
	nextUser := existing.User
	if v := strings.TrimSpace(input.User); v != "" {
		nextUser = v
	}
	identityChanged := nextHost != existing.Host || nextPort != existing.Port || nextUser != existing.User
	if identityChanged && existing.AuthType != "ssh_agent" {
		return gateway.SaveJumperResult{}, gateway.NewDesktopError("LOCAL_ACTION_REQUIRED", "changing host, port, or user on a password/key jumper must be done in the desktop app")
	}

	payload := model.JumperPayload{
		Name:                   existing.Name,
		Host:                   nextHost,
		Port:                   nextPort,
		User:                   nextUser,
		AuthType:               existing.AuthType,
		KeyPath:                existing.KeyPath,
		AgentSocketPath:        existing.AgentSocketPath,
		Password:               existing.Password,
		BypassHostVerification: existing.BypassHostVerification,
		KeepAliveIntervalMs:    existing.KeepAliveIntervalMs,
		TimeoutMs:              existing.TimeoutMs,
		HostKeyAlgorithms:      existing.HostKeyAlgorithms,
		Notes:                  existing.Notes,
	}
	if v := strings.TrimSpace(input.Name); v != "" {
		payload.Name = v
	}

	updated, err := d.app.jumper.Update(input.JumperID, payload)
	if err != nil {
		return gateway.SaveJumperResult{}, gateway.NewDesktopError("INVALID_ARGUMENT", "jumper validation or update failed")
	}
	d.app.refreshGatewayAuthorization()
	d.emitDesktopChanged("save_jumper", updated.ID)
	return gateway.SaveJumperResult{JumperID: updated.ID, Created: false}, nil
}
