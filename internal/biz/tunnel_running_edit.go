package biz

import (
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/model"
)

func normalizeListenHost(host string) string {
	h := strings.TrimSpace(strings.ToLower(host))
	if h == "" || h == "localhost" {
		return "127.0.0.1"
	}
	return h
}

func isWildcardHost(host string) bool {
	h := normalizeListenHost(host)
	return h == "0.0.0.0" || h == "::" || h == "*"
}

func localListenConflict(hostA string, portA int, hostB string, portB int) bool {
	if portA <= 0 || portB <= 0 || portA != portB {
		return false
	}
	a := normalizeListenHost(hostA)
	b := normalizeListenHost(hostB)
	return a == b || isWildcardHost(a) || isWildcardHost(b)
}

func (b *TunnelBiz) isActivelyRunning(id int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, ok := b.runs[id]
	return ok
}

func (b *TunnelBiz) isStartingOnly(id int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, starting := b.starting[id]
	return starting
}

func (b *TunnelBiz) isSelfRunningLocalPort(cfg *conf.Config, editingID int, localHost string, localPort int) bool {
	if editingID <= 0 || localPort <= 0 || !b.isActivelyRunning(editingID) {
		return false
	}
	for _, t := range cfg.Tunnels {
		if t.ID != editingID {
			continue
		}
		if t.ProviderName() != model.ProviderSSH {
			return false
		}
		mode := strings.TrimSpace(t.Mode)
		if mode == "" {
			mode = "local"
		}
		if mode != "local" && mode != "dynamic" {
			return false
		}
		return normalizeListenHost(t.LocalHost) == normalizeListenHost(localHost) && t.LocalPort == localPort
	}
	return false
}

func (b *TunnelBiz) findRunningPortConflict(cfg *conf.Config, excludeID int, localHost string, localPort int) (model.Tunnel, bool) {
	if localPort <= 0 {
		return model.Tunnel{}, false
	}
	for _, t := range cfg.Tunnels {
		if t.ID == excludeID || !b.isRunning(t.ID) {
			continue
		}
		if t.ProviderName() != model.ProviderSSH {
			continue
		}
		mode := strings.TrimSpace(t.Mode)
		if mode == "" {
			mode = "local"
		}
		if mode != "local" && mode != "dynamic" {
			continue
		}
		if localListenConflict(t.LocalHost, t.LocalPort, localHost, localPort) {
			return t, true
		}
	}
	return model.Tunnel{}, false
}

func sshLocalNetworkChanged(old model.Tunnel, next model.TunnelPayload) bool {
	return normalizeListenHost(old.LocalHost) != normalizeListenHost(next.LocalHost) ||
		old.LocalPort != next.LocalPort ||
		strings.TrimSpace(old.RemoteHost) != strings.TrimSpace(next.RemoteHost) ||
		old.RemotePort != next.RemotePort ||
		!slices.Equal(old.JumperIDs, next.JumperIDs)
}

func sshLocalRouteChanged(old model.Tunnel, next model.TunnelPayload) bool {
	return strings.TrimSpace(old.RemoteHost) != strings.TrimSpace(next.RemoteHost) ||
		old.RemotePort != next.RemotePort ||
		!slices.Equal(old.JumperIDs, next.JumperIDs)
}

func payloadFromTunnel(t model.Tunnel) model.TunnelPayload {
	return model.TunnelPayload{
		Name:        t.Name,
		Provider:    t.ProviderName(),
		GroupID:     t.GroupID,
		Mode:        t.Mode,
		JumperIDs:   slices.Clone(t.JumperIDs),
		LocalHost:   t.LocalHost,
		LocalPort:   t.LocalPort,
		RemoteHost:  t.RemoteHost,
		RemotePort:  t.RemotePort,
		AutoStart:   t.AutoStart,
		Status:      t.Status,
		Description: t.Description,
	}
}

func (b *TunnelBiz) waitForStartSettle(id int, timeout time.Duration) (model.Tunnel, bool) {
	deadline := time.Now().Add(timeout)
	for {
		if !b.isStartingOnly(id) {
			if cur, ok := b.tunnelByID(id); ok {
				items := []model.Tunnel{cur}
				b.AttachRuntimeState(items)
				cur = items[0]
				return cur, cur.Status == "running" && b.isActivelyRunning(id)
			}
			return model.Tunnel{}, false
		}
		if time.Now().After(deadline) {
			if cur, ok := b.tunnelByID(id); ok {
				items := []model.Tunnel{cur}
				b.AttachRuntimeState(items)
				cur = items[0]
				return cur, cur.Status == "running" && b.isActivelyRunning(id)
			}
			return model.Tunnel{}, false
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// UpdateRunningSSHLocal performs a controlled desktop update for a tunnel.
// - Stopped tunnels delegate to the standard Update path.
// - Running non-SSH or non-local tunnels remain blocked (stop before editing).
// - Starting/reconnecting tunnels return TUNNEL_BUSY.
// - Running SSH local tunnels with metadata-only changes update in place
//   without interrupting traffic.
// - Running SSH local tunnels with forwarding parameter changes preflight the
//   new listen port while still running, stop the old instance, persist,
//   restart, wait for the real running state, and roll back to the previous
//   config + running state on failure.
func (b *TunnelBiz) UpdateRunningSSHLocal(
	id int,
	payload model.TunnelPayload,
	resolveMaxRunning func() int,
	onRouteChanged func(),
) (model.UpdateTunnelResult, error) {
	if id <= 0 {
		return model.UpdateTunnelResult{}, fmt.Errorf("invalid tunnel id")
	}
	unlock := b.lockResource(fmt.Sprintf("tunnel-edit:%d", id))
	defer unlock()

	payload = normalizeTunnelPayload(payload)
	if b.isStartingOnly(id) {
		return model.UpdateTunnelResult{}, fmt.Errorf("TUNNEL_BUSY")
	}

	// If not currently running, use the standard Update path.
	if !b.isActivelyRunning(id) {
		updated, err := b.Update(id, payload)
		if err != nil {
			return model.UpdateTunnelResult{}, err
		}
		return model.UpdateTunnelResult{
			Tunnel: updated,
			Action: "updated_stopped",
		}, nil
	}

	cfg, err := b.storage.Load()
	if err != nil {
		return model.UpdateTunnelResult{}, err
	}
	var old model.Tunnel
	found := false
	for _, t := range cfg.Tunnels {
		if t.ID == id {
			old = t
			found = true
			break
		}
	}
	if !found {
		return model.UpdateTunnelResult{}, ErrTunnelNotFound
	}
	oldMode := strings.TrimSpace(old.Mode)
	if oldMode == "" {
		oldMode = "local"
	}
	if old.ProviderName() != model.ProviderSSH || oldMode != "local" || payload.Provider != model.ProviderSSH || payload.Mode != "local" {
		return model.UpdateTunnelResult{}, fmt.Errorf("tunnel is running, stop it before editing")
	}
	if old.Status == "reconnecting" {
		return model.UpdateTunnelResult{}, fmt.Errorf("TUNNEL_BUSY")
	}

	if err := validateTunnelPayload(payload); err != nil {
		return model.UpdateTunnelResult{}, err
	}
	if _, err := collectJumpers(cfg.Jumpers, payload.JumperIDs); err != nil {
		return model.UpdateTunnelResult{}, err
	}
	if err := validateGroupID(cfg.Groups, payload.GroupID); err != nil {
		return model.UpdateTunnelResult{}, err
	}

	// Metadata-only edit: update persisted fields without interrupting the live listener.
	if !sshLocalNetworkChanged(old, payload) {
		var updated model.Tunnel
		_, err := b.storage.Update(func(c *conf.Config) error {
			for i := range c.Tunnels {
				if c.Tunnels[i].ID == id {
					updated = tunnelFromPayload(id, payload, &c.Tunnels[i])
					c.Tunnels[i] = updated
					return nil
				}
			}
			return ErrTunnelNotFound
		})
		if err != nil {
			return model.UpdateTunnelResult{}, err
		}
		items := []model.Tunnel{updated}
		b.AttachRuntimeState(items)
		return model.UpdateTunnelResult{
			Tunnel:    items[0],
			Action:    "metadata_only",
			Restarted: false,
		}, nil
	}

	// Network parameters changed: pre-check new local bind BEFORE stopping old instance.
	localChanged := normalizeListenHost(old.LocalHost) != normalizeListenHost(payload.LocalHost) || old.LocalPort != payload.LocalPort
	if localChanged {
		if conflict, hasConflict := b.findRunningPortConflict(cfg, id, payload.LocalHost, payload.LocalPort); hasConflict {
			return model.UpdateTunnelResult{}, fmt.Errorf("PORT_IN_USE_BY_TUNNEL:%s:%d", conflict.Name, payload.LocalPort)
		}
		host := strings.TrimSpace(payload.LocalHost)
		if host == "" {
			host = "127.0.0.1"
		}
		addr := net.JoinHostPort(host, strconv.Itoa(payload.LocalPort))
		ln, listenErr := net.Listen("tcp", addr)
		if listenErr != nil {
			return model.UpdateTunnelResult{}, fmt.Errorf("local listen %s failed: %w", addr, listenErr)
		}
		_ = ln.Close()
	}

	routeChanged := sshLocalRouteChanged(old, payload)

	// Pause bound Agent access before stopping/restarting when route changes,
	// WITHOUT wiping disk Enabled/Fingerprint so rollback preserves them.
	if routeChanged && onRouteChanged != nil {
		onRouteChanged()
	}

	// Stop old instance and wait for listener release.
	if _, _, stopErr := b.SetRunning(id, false, resolveMaxRunning); stopErr != nil {
		return model.UpdateTunnelResult{}, stopErr
	}

	// Persist updated configuration.
	if _, updateErr := b.Update(id, payload); updateErr != nil {
		_, _, _ = b.SetRunning(id, true, resolveMaxRunning)
		return model.UpdateTunnelResult{}, updateErr
	}

	// Start new instance and wait for actual running/error state.
	startedTunnel, _, startErr := b.SetRunning(id, true, resolveMaxRunning)
	if startErr == nil {
		settled, ok := b.waitForStartSettle(id, 15*time.Second)
		if ok {
			return model.UpdateTunnelResult{
				Tunnel:    settled,
				Action:    "restarted",
				Restarted: true,
			}, nil
		}
		if settled.LastError != "" {
			startErr = fmt.Errorf("%s", settled.LastError)
		} else {
			startErr = fmt.Errorf("tunnel failed to restart")
		}
		startedTunnel = settled
	}

	// Before rolling back, verify another operation (e.g. explicit user/MCP stop,
	// delete, or concurrent edit) did not supersede this restart.
	cur, exists := b.tunnelByID(id)
	if !exists {
		return model.UpdateTunnelResult{
			Tunnel:     startedTunnel,
			Action:     "aborted_by_user",
			RolledBack: false,
			Error:      startErr.Error(),
		}, nil
	}
	if cur.ManuallyStopped || sshLocalNetworkChanged(cur, payload) {
		items := []model.Tunnel{cur}
		b.AttachRuntimeState(items)
		return model.UpdateTunnelResult{
			Tunnel:     items[0],
			Action:     "aborted_by_user",
			RolledBack: false,
			Error:      startErr.Error(),
		}, nil
	}

	// New instance failed and no concurrent user action intervened: roll back
	// config and restart old instance.
	_, _, _ = b.SetRunning(id, false, resolveMaxRunning)
	oldPayload := payloadFromTunnel(old)
	if _, rbErr := b.Update(id, oldPayload); rbErr != nil {
		return model.UpdateTunnelResult{
			Tunnel:     startedTunnel,
			Action:     "rollback_failed",
			RolledBack: false,
			Error:      startErr.Error(),
		}, nil
	}
	_, _, rbStartErr := b.SetRunning(id, true, resolveMaxRunning)
	if rbStartErr == nil {
		if rolled, ok := b.waitForStartSettle(id, 15*time.Second); ok {
			return model.UpdateTunnelResult{
				Tunnel:     rolled,
				Action:     "rolled_back",
				RolledBack: true,
				Error:      startErr.Error(),
			}, nil
		}
	}
	finalTunnel, _ := b.tunnelByID(id)
	items := []model.Tunnel{finalTunnel}
	b.AttachRuntimeState(items)
	return model.UpdateTunnelResult{
		Tunnel:     items[0],
		Action:     "rollback_failed",
		RolledBack: false,
		Error:      startErr.Error(),
	}, nil
}
