package forward

import (
	"crypto/ed25519"
	"crypto/rand"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"loris-tunnel/internal/model"

	"golang.org/x/crypto/ssh"
)

// mockRemoteSSHServer simulates a server that temporarily rejects tcpip-forward.
type mockRemoteSSHServer struct {
	listener net.Listener
	config   *ssh.ServerConfig
	rejects  int64
	attempts atomic.Int64
	cancels  atomic.Int64
	mu       sync.Mutex
	clients  map[net.Conn]struct{}
	wg       sync.WaitGroup
}

func startMockRemoteSSHServer(t *testing.T, rejects int64) *mockRemoteSSHServer {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{NoClientAuth: true}
	cfg.AddHostKey(signer)
	s := &mockRemoteSSHServer{
		listener: ln,
		config:   cfg,
		rejects:  rejects,
		clients:  make(map[net.Conn]struct{}),
	}
	s.wg.Add(1)
	go s.accept()
	t.Cleanup(func() {
		_ = s.listener.Close()
		s.mu.Lock()
		for conn := range s.clients {
			_ = conn.Close()
		}
		s.mu.Unlock()
		s.wg.Wait()
	})
	return s
}

func (s *mockRemoteSSHServer) accept() {
	defer s.wg.Done()
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		s.mu.Lock()
		s.clients[conn] = struct{}{}
		s.mu.Unlock()
		s.wg.Add(1)
		go s.handle(conn)
	}
}

func (s *mockRemoteSSHServer) handle(conn net.Conn) {
	defer s.wg.Done()
	defer func() {
		s.mu.Lock()
		delete(s.clients, conn)
		s.mu.Unlock()
		_ = conn.Close()
	}()

	serverConn, chans, requests, err := ssh.NewServerConn(conn, s.config)
	if err != nil {
		return
	}
	defer serverConn.Close()
	go func() {
		for ch := range chans {
			_ = ch.Reject(ssh.Prohibited, "not supported")
		}
	}()
	for req := range requests {
		switch req.Type {
		case "tcpip-forward":
			n := s.attempts.Add(1)
			_ = req.Reply(n > s.rejects, nil)
		case "cancel-tcpip-forward":
			s.cancels.Add(1)
			_ = req.Reply(true, nil)
		default:
			_ = req.Reply(false, nil)
		}
	}
}

func (s *mockRemoteSSHServer) jumper() model.Jumper {
	host, portStr, _ := net.SplitHostPort(s.listener.Addr().String())
	port, _ := strconv.Atoi(portStr)
	return model.Jumper{
		Host: host, Port: port, User: "test",
		AuthType: "password", Password: "test",
		BypassHostVerification: true,
	}
}

func testRemoteTunnel() model.Tunnel {
	return model.Tunnel{
		ID: 100, Name: "reverse-test", Mode: "remote",
		LocalHost: "127.0.0.1", LocalPort: 7676,
		RemoteHost: "127.0.0.1", RemotePort: 17676,
	}
}

func waitRemoteEvent(t *testing.T, events <-chan RuntimeEvent, eventType RuntimeEventType) {
	t.Helper()
	select {
	case event, ok := <-events:
		if !ok || event.Type != eventType {
			t.Fatalf("got event %+v (open=%v), want %s", event, ok, eventType)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("timed out waiting for %s event", eventType)
	}
}

func TestRemoteListenRejectedThenAutoReconnects(t *testing.T) {
	server := startMockRemoteSSHServer(t, 1)
	forward := NewLocalForward(testRemoteTunnel(), []model.Jumper{server.jumper()})
	if err := forward.Start(); err != nil {
		t.Fatalf("Start() should retry a rejected remote listener: %v", err)
	}
	defer forward.Stop()

	waitRemoteEvent(t, forward.Events(), RuntimeEventDisconnected)
	waitRemoteEvent(t, forward.Events(), RuntimeEventReconnected)
	if server.attempts.Load() < 2 {
		t.Fatalf("remote forward attempts = %d, want at least 2", server.attempts.Load())
	}
	if err := forward.Stop(); err != nil {
		t.Fatal(err)
	}
	if server.cancels.Load() == 0 {
		t.Fatal("Stop() did not cancel the remote port before closing SSH")
	}
	select {
	case <-forward.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("forward did not stop")
	}
}

func TestRemoteListenRetryStopsOnUserStop(t *testing.T) {
	server := startMockRemoteSSHServer(t, 100)
	forward := NewLocalForward(testRemoteTunnel(), []model.Jumper{server.jumper()})
	if err := forward.Start(); err != nil {
		t.Fatalf("Start() should retry a rejected remote listener: %v", err)
	}
	waitRemoteEvent(t, forward.Events(), RuntimeEventDisconnected)
	if err := forward.Stop(); err != nil {
		t.Fatal(err)
	}
	attempts := server.attempts.Load()
	time.Sleep(650 * time.Millisecond)
	if server.attempts.Load() != attempts {
		t.Fatalf("retry continued after Stop(): before %d, after %d", attempts, server.attempts.Load())
	}
	if forward.Err() != nil {
		t.Fatalf("manual stop must not report an error, got: %v", forward.Err())
	}
}
