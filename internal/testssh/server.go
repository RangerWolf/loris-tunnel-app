package testssh

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"golang.org/x/crypto/ssh/knownhosts"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"loris-tunnel/internal/model"
)

func Start(t *testing.T, identity string, output func(string) string) model.Jumper {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if meta.User() != identity || string(password) != identity {
			return nil, fmt.Errorf("authentication failed")
		}
		return nil, nil
	}}
	config.AddHostKey(signer)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0700); err != nil {
		t.Fatal(err)
	}
	line := knownhosts.Line([]string{ln.Addr().String()}, signer.PublicKey())
	if err := os.WriteFile(filepath.Join(home, ".ssh", "known_hosts"), []byte(line+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveAccessSSHFixture(conn, config, output)
		}
	}()
	return model.Jumper{Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port, User: identity, AuthType: "password", Password: identity, BypassHostVerification: true}
}

func serveAccessSSHFixture(conn net.Conn, config *ssh.ServerConfig, output func(string) string) {
	defer conn.Close()
	server, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	defer server.Close()
	go ssh.DiscardRequests(requests)
	for request := range channels {
		switch request.ChannelType() {
		case "session":
			session, requests, err := request.Accept()
			if err != nil {
				continue
			}
			go func() {
				defer session.Close()
				for request := range requests {
					if request.Type != "exec" {
						_ = request.Reply(false, nil)
						continue
					}
					_ = request.Reply(true, nil)
					var cmd struct{ Command string }
					if ssh.Unmarshal(request.Payload, &cmd) != nil {
						return
					}
					_, _ = io.Copy(io.Discard, session)
					_, _ = io.WriteString(session, output(cmd.Command))
					_, _ = session.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
					return
				}
			}()
		case "direct-tcpip":
			var address struct {
				Host       string
				Port       uint32
				Origin     string
				OriginPort uint32
			}
			if ssh.Unmarshal(request.ExtraData(), &address) != nil || address.Host != "127.0.0.1" {
				_ = request.Reject(ssh.Prohibited, "fixture only forwards to loopback")
				continue
			}
			target, err := net.DialTimeout("tcp", net.JoinHostPort(address.Host, strconv.Itoa(int(address.Port))), time.Second)
			if err != nil {
				_ = request.Reject(ssh.ConnectionFailed, "fixture target unavailable")
				continue
			}
			channel, requests, err := request.Accept()
			if err != nil {
				_ = target.Close()
				continue
			}
			go ssh.DiscardRequests(requests)
			go func() {
				defer target.Close()
				defer channel.Close()
				go func() { _, _ = io.Copy(target, channel); _ = target.Close() }()
				_, _ = io.Copy(channel, target)
			}()
		default:
			_ = request.Reject(ssh.UnknownChannelType, "unsupported fixture channel")
		}
	}
}
