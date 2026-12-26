package forward

import (
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"loris-tunnel/internal/model"

	"golang.org/x/crypto/ssh"
)

// TestJumperLatency measures pure SSH channel round-trip latency via keepalive.
func TestJumperLatency(client *ssh.Client) (time.Duration, error) {
	if client == nil {
		return 0, fmt.Errorf("ssh client is nil")
	}

	start := time.Now()
	_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
	if err != nil {
		return 0, err
	}
	return time.Since(start), nil
}

// TestJumperConnection verifies SSH handshake/auth against the jumper.
func TestJumperConnection(jumper model.Jumper) error {
	client, err := dialSSH(jumper)
	if err != nil {
		return err
	}
	return client.Close()
}

// TestTunnelConnection verifies tunnel prerequisites and target reachability.
// Currently it supports "local", "remote" and "dynamic" modes only.
func TestTunnelConnection(tunnel model.Tunnel, jumpers []model.Jumper) (time.Duration, error) {
	return TestTunnelConnectionWithOptions(tunnel, jumpers, false)
}

// TestTunnelConnectionWithOptions verifies tunnel prerequisites and target
// reachability. When skipLocalListen is true (only set by the backend when the
// edited tunnel itself already holds the exact local host and port), it skips
// the redundant local bind check while still testing the full SSH chain and
// remote target reachability.
func TestTunnelConnectionWithOptions(tunnel model.Tunnel, jumpers []model.Jumper, skipLocalListen bool) (time.Duration, error) {
	mode := strings.TrimSpace(tunnel.Mode)
	if mode == "" {
		mode = "local"
	}
	if mode != "local" && mode != "remote" && mode != "dynamic" {
		return 0, fmt.Errorf("mode %s test is not supported yet", mode)
	}

	if !skipLocalListen && (mode == "local" || mode == "dynamic") {
		localHost := strings.TrimSpace(tunnel.LocalHost)
		if localHost == "" {
			localHost = "127.0.0.1"
		}
		localAddr := net.JoinHostPort(localHost, strconv.Itoa(tunnel.LocalPort))
		ln, err := net.Listen("tcp", localAddr)
		if err != nil {
			return 0, fmt.Errorf("local listen %s failed: %w", localAddr, err)
		}
		_ = ln.Close()
	}

	client, closeChain, err := dialSSHChain(jumpers)
	if err != nil {
		return 0, err
	}
	defer closeChain()

	latency, err := TestJumperLatency(client)
	if err != nil {
		return 0, fmt.Errorf("measure ssh latency failed: %w", err)
	}

	if mode == "dynamic" {
		if err := probeDynamicForwardCapability(client); err != nil {
			return 0, err
		}
		return latency, nil
	}
	if mode == "remote" {
		if err := probeRemoteListen(client, tunnel.RemoteHost, tunnel.RemotePort); err != nil {
			return 0, err
		}
		return latency, nil
	}

	timeout := dialTimeoutFromJumpers(jumpers)
	if err := probeRemoteDial(client, tunnel.RemoteHost, tunnel.RemotePort, timeout); err != nil {
		return 0, err
	}
	return latency, nil
}

func dialTimeoutFromJumpers(jumpers []model.Jumper) time.Duration {
	if len(jumpers) == 0 {
		return 5 * time.Second
	}
	return dialTimeoutFromJumper(jumpers[len(jumpers)-1])
}

func dialTimeoutFromJumper(jumper model.Jumper) time.Duration {
	timeout := time.Duration(jumper.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		return 5 * time.Second
	}
	return timeout
}

func probeRemoteDial(client *ssh.Client, remoteHost string, remotePort int, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}

	addr := net.JoinHostPort(strings.TrimSpace(remoteHost), strconv.Itoa(remotePort))

	type dialResult struct {
		conn net.Conn
		err  error
	}

	ch := make(chan dialResult, 1)
	go func() {
		conn, err := client.Dial("tcp", addr)
		select {
		case ch <- dialResult{conn: conn, err: err}:
		default:
			if conn != nil {
				_ = conn.Close()
			}
		}
	}()

	select {
	case res := <-ch:
		if res.err != nil {
			return fmt.Errorf("remote dial %s failed: %w", addr, res.err)
		}
		return res.conn.Close()
	case <-time.After(timeout):
		return fmt.Errorf("remote dial %s timed out after %s", addr, timeout)
	}
}

func probeRemoteListen(client *ssh.Client, remoteHost string, remotePort int) error {
	host := strings.TrimSpace(remoteHost)
	if host == "" {
		host = "127.0.0.1"
	}
	addr := net.JoinHostPort(host, strconv.Itoa(remotePort))
	ln, err := client.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("remote listen %s failed: %w", addr, err)
	}
	return ln.Close()
}

func probeDynamicForwardCapability(client *ssh.Client) error {
	// Use a closed local target to detect "forwarding prohibited" without requiring a real endpoint.
	probeAddr := "127.0.0.1:1"
	remoteConn, err := client.Dial("tcp", probeAddr)
	if err == nil {
		return remoteConn.Close()
	}
	if isPortForwardDenied(err) {
		return fmt.Errorf("dynamic forward is not allowed by ssh server: %w", err)
	}
	return nil
}

func isPortForwardDenied(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "administratively prohibited") ||
		strings.Contains(msg, "forwarding disabled") ||
		strings.Contains(msg, "port forwarding disabled")
}
