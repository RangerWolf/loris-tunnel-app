package testssh

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"loris-tunnel/internal/model"
)

// ExecServer is an isolated SSH fixture. Shell mode runs the requested command
// locally; otherwise a session is accepted and closed successfully.
type ExecServer struct {
	Jumper   model.Jumper
	HostKey  ssh.PublicKey
	Accepts  atomic.Int32
	Execs    atomic.Int32
	delay    atomic.Int64
	Path     string
	Home     string
	Shell    bool
	User     string
	Password string
	mu       sync.Mutex
	sent     bytes.Buffer
}

func (s *ExecServer) Sent() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sent.String()
}

func (s *ExecServer) record(p []byte) {
	s.mu.Lock()
	s.sent.Write(p)
	s.mu.Unlock()
}

type ServerOption func(*ExecServer)

func (s *ExecServer) SetDelay(d time.Duration) { s.delay.Store(int64(d)) }
func WithDelay(d time.Duration) ServerOption   { return func(s *ExecServer) { s.SetDelay(d) } }
func WithPath(path string) ServerOption        { return func(s *ExecServer) { s.Path = path } }
func WithShell(home string) ServerOption {
	return func(s *ExecServer) { s.Shell, s.Home = true, home }
}

// StartServer listens on loopback. authorized may be nil when password is set.
func StartServer(t *testing.T, user, password string, authorized []ssh.PublicKey, onAuth func(string), opts ...ServerOption) *ExecServer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	srv := &ExecServer{User: user, Password: password, HostKey: signer.PublicKey()}
	for _, opt := range opts {
		opt(srv)
	}
	config := &ssh.ServerConfig{}
	if password != "" {
		config.PasswordCallback = func(meta ssh.ConnMetadata, got []byte) (*ssh.Permissions, error) {
			if meta.User() != user || string(got) != password {
				return nil, os.ErrPermission
			}
			return nil, nil
		}
	}
	if len(authorized) > 0 {
		config.PublicKeyCallback = func(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if meta.User() != user {
				return nil, os.ErrPermission
			}
			fp := ssh.FingerprintSHA256(key)
			if onAuth != nil {
				onAuth(fp)
			}
			for _, ok := range authorized {
				if bytes.Equal(ok.Marshal(), key.Marshal()) {
					return nil, nil
				}
			}
			return nil, os.ErrPermission
		}
	}
	config.AddHostKey(signer)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go srv.serve(conn, config)
		}
	}()
	addr := ln.Addr().(*net.TCPAddr)
	srv.Jumper = model.Jumper{Host: "127.0.0.1", Port: addr.Port, User: user, AuthType: "password", Password: password, BypassHostVerification: true}
	return srv
}

func (s *ExecServer) serve(conn net.Conn, config *ssh.ServerConfig) {
	defer conn.Close()
	server, channels, requests, err := ssh.NewServerConn(conn, config)
	if err != nil {
		return
	}
	s.Accepts.Add(1)
	defer server.Close()
	go ssh.DiscardRequests(requests)
	for request := range channels {
		switch request.ChannelType() {
		case "session":
			session, reqs, err := request.Accept()
			if err != nil {
				continue
			}
			go s.session(session, reqs)
		case "direct-tcpip":
			serveDirect(request)
		default:
			_ = request.Reject(ssh.UnknownChannelType, "unsupported")
		}
	}
}

func (s *ExecServer) session(session ssh.Channel, requests <-chan *ssh.Request) {
	defer session.Close()
	for request := range requests {
		if request.Type != "exec" {
			_ = request.Reply(false, nil)
			continue
		}
		s.Execs.Add(1)
		_ = request.Reply(true, nil)
		var cmd struct{ Command string }
		if ssh.Unmarshal(request.Payload, &cmd) != nil {
			return
		}
		time.Sleep(time.Duration(s.delay.Load()))
		if !s.Shell {
			_, _ = session.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{0}))
			return
		}
		command := exec.Command("sh", "-c", cmd.Command)
		command.Dir = s.Home
		command.Env = shellEnv(s.Home, s.Path)
		command.Stdin = session
		stdout := &recordingWriter{record: s.record, w: session}
		stderr := session.Stderr()
		command.Stdout = stdout
		command.Stderr = &recordingWriter{record: s.record, w: stderr}
		err := command.Run()
		status := uint32(0)
		if err != nil {
			var exit *exec.ExitError
			if errors.As(err, &exit) {
				status = uint32(exit.ExitCode())
			} else {
				status = 1
			}
		}
		_, _ = session.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
		return
	}
}

type recordingWriter struct {
	record func([]byte)
	w      io.Writer
}

func (r *recordingWriter) Write(p []byte) (int, error) {
	if r.record != nil {
		r.record(append([]byte(nil), p...))
	}
	if r.w == nil {
		return len(p), nil
	}
	return r.w.Write(p)
}

func shellEnv(home, path string) []string {
	if path == "" {
		path = os.Getenv("PATH")
	}
	out := []string{"HOME=" + home, "PATH=" + path, "LC_ALL=C", "LANG=C"}
	for _, env := range os.Environ() {
		if strings.HasPrefix(env, "HOME=") || strings.HasPrefix(env, "PATH=") || strings.HasPrefix(env, "LC_ALL=") || strings.HasPrefix(env, "LANG=") {
			continue
		}
		out = append(out, env)
	}
	return out
}

func serveDirect(request ssh.NewChannel) {
	var address struct {
		Host       string
		Port       uint32
		Origin     string
		OriginPort uint32
	}
	if ssh.Unmarshal(request.ExtraData(), &address) != nil || address.Host != "127.0.0.1" {
		_ = request.Reject(ssh.Prohibited, "fixture only forwards to loopback")
		return
	}
	target, err := net.DialTimeout("tcp", net.JoinHostPort(address.Host, strconv.Itoa(int(address.Port))), time.Second)
	if err != nil {
		reason := "connection refused"
		if !errors.Is(err, syscall.ECONNREFUSED) && !strings.Contains(err.Error(), "connection refused") {
			reason = "fixture target unavailable"
		}
		_ = request.Reject(ssh.ConnectionFailed, reason)
		return
	}
	channel, requests, err := request.Accept()
	if err != nil {
		_ = target.Close()
		return
	}
	go ssh.DiscardRequests(requests)
	go func() {
		defer target.Close()
		defer channel.Close()
		go func() { _, _ = io.Copy(target, channel); _ = target.Close() }()
		_, _ = io.Copy(channel, target)
	}()
}
