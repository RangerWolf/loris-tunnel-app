package forward

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"sync/atomic"

	"golang.org/x/crypto/ssh"
	"loris-tunnel/internal/model"
)

// TrafficCounter accumulates bytes sent and received on the root connection of
// an SSH chain. Up counts bytes written by the local client; down counts bytes
// read from the remote side.
type TrafficCounter struct {
	up   atomic.Uint64
	down atomic.Uint64
}

// Snapshot returns the cumulative uploaded and downloaded byte counts.
func (c *TrafficCounter) Snapshot() (up, down uint64) {
	if c == nil {
		return 0, 0
	}
	return c.up.Load(), c.down.Load()
}

type trafficConn struct {
	net.Conn
	counter *TrafficCounter
}

func (c *trafficConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	if n > 0 {
		c.counter.down.Add(uint64(n))
	}
	return n, err
}

func (c *trafficConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	if n > 0 {
		c.counter.up.Add(uint64(n))
	}
	return n, err
}

// DialSSHChainContext establishes a caller-owned chain whose root connection
// closes on cancellation, including during downstream handshakes.
func DialSSHChainContext(ctx context.Context, jumpers []model.Jumper, finalHostKey ssh.HostKeyCallback) (*ssh.Client, func(), error) {
	return DialSSHChainContextWithTraffic(ctx, jumpers, finalHostKey, nil)
}

// DialSSHChainContextWithTraffic is DialSSHChainContext with byte accounting on
// the root connection. Nested hops travel inside the root connection, so they
// are intentionally not counted again. A nil counter disables accounting.
func DialSSHChainContextWithTraffic(ctx context.Context, jumpers []model.Jumper, finalHostKey ssh.HostKeyCallback, traffic *TrafficCounter) (*ssh.Client, func(), error) {
	if len(jumpers) == 0 {
		return nil, nil, errors.New("missing SSH chain")
	}
	var client *ssh.Client
	var clients []*ssh.Client
	var root net.Conn
	stop := func() bool { return false }
	closeChain := func() {
		stop()
		if root != nil {
			_ = root.Close()
		}
		for i := len(clients) - 1; i >= 0; i-- {
			_ = clients[i].Close()
		}
	}
	for index, hop := range jumpers {
		config, err := makeSSHClientConfig(hop)
		if err != nil {
			closeChain()
			return nil, nil, chainFail(index, len(jumpers), "auth", err)
		}
		if index == len(jumpers)-1 && finalHostKey != nil {
			verify := config.HostKeyCallback
			config.HostKeyCallback = func(hostname string, remote net.Addr, key ssh.PublicKey) error {
				if err := verify(hostname, remote, key); err != nil {
					return err
				}
				return finalHostKey(hostname, remote, key)
			}
		}
		port := hop.Port
		if port <= 0 {
			port = 22
		}
		address := net.JoinHostPort(strings.TrimSpace(hop.Host), strconv.Itoa(port))
		var conn net.Conn
		if client == nil {
			conn, err = (&net.Dialer{}).DialContext(ctx, "tcp", address)
			if err == nil {
				root = conn
				stop = context.AfterFunc(ctx, func() { _ = root.Close() })
			}
		} else {
			conn, err = client.DialContext(ctx, "tcp", address)
		}
		if err != nil {
			closeChain()
			return nil, nil, chainFail(index, len(jumpers), "dial", err)
		}
		if index == 0 && traffic != nil {
			conn = &trafficConn{Conn: conn, counter: traffic}
		}
		transport, channels, requests, err := ssh.NewClientConn(conn, address, config)
		if err != nil {
			closeChain()
			return nil, nil, chainFail(index, len(jumpers), "handshake", err)
		}
		client = ssh.NewClient(transport, channels, requests)
		clients = append(clients, client)
	}
	return client, closeChain, nil
}
