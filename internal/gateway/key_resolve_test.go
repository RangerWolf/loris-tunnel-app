package gateway

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/pem"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
	"loris-tunnel/internal/conf"
	"loris-tunnel/internal/model"
	"loris-tunnel/internal/testssh"
)

func writeKey(t *testing.T, path, passphrase string) (ssh.PublicKey, string, []byte) {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var block *pem.Block
	if passphrase == "" {
		block, err = ssh.MarshalPrivateKey(priv, "test")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(priv, "test", []byte(passphrase))
	}
	if err != nil {
		t.Fatal(err)
	}
	raw := pem.EncodeToMemory(block)
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey(), ssh.FingerprintSHA256(signer.PublicKey()), raw
}

func TestRemoteScriptReadsLocalFixtureKey(t *testing.T) {
	home := t.TempDir()
	_, fp, secret := writeKey(t, filepath.Join(home, ".ssh", "dev.pem"), "")
	out := runScript(t, home, os.Getenv("PATH"), "check", "~/.ssh/dev.pem", "", "", "0", "", "", "10", "")
	if !strings.Contains(out, "LORIS1 OK "+fp) || strings.Contains(out, string(secret)) || strings.Contains(out, "PRIVATE KEY") {
		t.Fatalf("script output leaked or missed fingerprint:\n%s", out)
	}
}

func runScript(t *testing.T, home, path, op, keyPath, user, host, port, command, expect, timeout, expectHost string) string {
	t.Helper()
	cmd := exec.Command("sh", "-c", remoteKeyScript)
	cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+path, "LC_ALL=C", "LANG=C")
	var stdin strings.Builder
	for _, field := range []string{op, keyPath, user, host, port, command, expect, timeout, expectHost} {
		stdin.WriteString(base64.StdEncoding.EncodeToString([]byte(field)))
		stdin.WriteByte('\n')
	}
	cmd.Stdin = strings.NewReader(stdin.String())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("script: %v\n%s", err, out)
	}
	return string(out)
}

type keyFixture struct {
	s       *Service
	home    string
	jump    *testssh.ExecServer
	target  *testssh.ExecServer
	jumpDir string
	auths   *authLog
}

type authLog struct {
	mu  sync.Mutex
	got []string
}

func (a *authLog) add(fp string) {
	a.mu.Lock()
	a.got = append(a.got, fp)
	a.mu.Unlock()
}

func (a *authLog) list() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.got...)
}

func newKeyFixture(t *testing.T, localKey, remoteKey bool) (keyFixture, string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	jumpDir := t.TempDir()
	var localPub, remotePub ssh.PublicKey
	var localFP, remoteFP string
	if localKey {
		localPub, localFP, _ = writeKey(t, filepath.Join(home, ".ssh", "dev.pem"), "")
	}
	if remoteKey {
		remotePub, remoteFP, _ = writeKey(t, filepath.Join(jumpDir, ".ssh", "dev.pem"), "")
	}
	auths := &authLog{}
	var authorized []ssh.PublicKey
	if localPub != nil {
		authorized = append(authorized, localPub)
	}
	if remotePub != nil {
		authorized = append(authorized, remotePub)
	}
	if len(authorized) == 0 {
		pub, _, _ := writeKey(t, filepath.Join(t.TempDir(), "unused"), "")
		authorized = []ssh.PublicKey{pub}
	}
	target := testssh.StartServer(t, "server", "", authorized, auths.add)
	writeKnown(t, filepath.Join(home, ".ssh", "known_hosts"), target.HostKey, target.Jumper.Port)
	writeKnown(t, filepath.Join(jumpDir, ".ssh", "known_hosts"), target.HostKey, target.Jumper.Port)
	jump := testssh.StartServer(t, "jump", "jump", nil, nil, testssh.WithShell(jumpDir))
	jump.Jumper.ID = 1
	jump.Jumper.Name = "bastion"
	s, _, _ := testService(t)
	_, err := s.storage.Update(func(c *conf.Config) error {
		c.Tunnels = nil
		c.Jumpers = []model.Jumper{jump.Jumper}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return keyFixture{s, home, jump, target, jumpDir, auths}, localFP, remoteFP
}

func writeKnown(t *testing.T, path string, key ssh.PublicKey, port int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	line := knownhosts.Line([]string{net.JoinHostPort("127.0.0.1", strconv.Itoa(port))}, key)
	if err := os.WriteFile(path, []byte(line+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

func (f keyFixture) input(source string) ResourceInput {
	in := ResourceInput{Resource: Resource{
		Name: "server", Type: "ssh", TargetMode: "direct", TargetHost: "127.0.0.1", TargetPort: f.target.Jumper.Port,
		PolicyID: "ssh-readonly", Username: "server", AuthType: "ssh_key", KeyPath: "~/.ssh/dev.pem", KeySource: source,
		TimeoutSeconds: 30,
	}, JumperIDs: []int{1}}
	return in
}

func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestRemoteScriptReportsWidePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not use POSIX permission bits")
	}
	home := t.TempDir()
	path := filepath.Join(home, ".ssh", "dev.pem")
	_, fp, secret := writeKey(t, path, "")
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	out := runScript(t, home, os.Getenv("PATH"), "check", "~/.ssh/dev.pem", "", "", "0", "", "", "10", "")
	if !strings.Contains(out, "LORIS1 OK "+fp+" WARN KEY_PERMISSION_WIDE 0644") || strings.Contains(out, string(secret)) {
		t.Fatalf("expected permission warning:\n%s", out)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	out = runScript(t, home, os.Getenv("PATH"), "check", "~/.ssh/dev.pem", "", "", "0", "", "", "10", "")
	if strings.Contains(out, "WARN") || !strings.Contains(out, "LORIS1 OK "+fp) {
		t.Fatalf("private mode should not warn:\n%s", out)
	}
}

func TestCheckPathReportsWidePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not use POSIX permission bits")
	}
	f, _, _ := newKeyFixture(t, true, true)
	local := filepath.Join(f.home, ".ssh", "dev.pem")
	if err := os.Chmod(local, 0644); err != nil {
		t.Fatal(err)
	}
	report, err := f.s.CheckKeyPath(context.Background(), f.input("local"))
	if err != nil || report.Status != "ok" || report.Warning != "KEY_PERMISSION_WIDE" || report.Mode != "0644" {
		t.Fatalf("local warning: %+v %v", report, err)
	}
	remote := filepath.Join(f.jumpDir, ".ssh", "dev.pem")
	if err := os.Chmod(remote, 0640); err != nil {
		t.Fatal(err)
	}
	report, err = f.s.CheckKeyPath(context.Background(), f.input("jumper"))
	if err != nil || report.Status != "ok" || report.Source != "jumper" || report.Warning != "KEY_PERMISSION_WIDE" || report.Mode != "0640" {
		t.Fatalf("jumper warning: %+v %v", report, err)
	}
}

func TestAutoKeySourceChoices(t *testing.T) {
	t.Run("local wins without remote stat", func(t *testing.T) {
		f, localFP, remoteFP := newKeyFixture(t, true, true)
		if localFP == remoteFP {
			t.Fatal("keys match")
		}
		logs := captureLog(t)
		ctx := context.Background()
		proof, err := f.s.TestDraft(ctx, f.input("auto"))
		if err != nil {
			t.Fatal(err)
		}
		if proof.KeySource != "local" || f.jump.Execs.Load() != 0 {
			t.Fatalf("source %s execs %d", proof.KeySource, f.jump.Execs.Load())
		}
		if !strings.Contains(strings.Join(f.auths.list(), ","), localFP) || strings.Contains(strings.Join(f.auths.list(), ","), remoteFP) {
			t.Fatalf("auths %v", f.auths.list())
		}
		if strings.Contains(f.jump.Sent(), "PRIVATE KEY") || strings.Contains(logs.String(), "PRIVATE KEY") {
			t.Fatal("secret logged")
		}
		in := f.input("auto")
		in.VerificationToken = proof.VerificationToken
		state, err := f.s.SaveResource(in)
		if err != nil || !state.Resources[0].Verified {
			t.Fatal(err)
		}
		if _, err = f.s.SetEnabled(state.Resources[0].ID, true); err != nil {
			t.Fatal(err)
		}
		if _, err = f.s.runSSH(ctx, state.Resources[0].ID, "hostname", false); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("only jumper", func(t *testing.T) {
		f, _, remoteFP := newKeyFixture(t, false, true)
		proof, err := f.s.TestDraft(context.Background(), f.input("auto"))
		if err != nil {
			t.Fatal(err)
		}
		if proof.KeySource != "jumper" || proof.JumperName != "bastion" || f.jump.Execs.Load() == 0 {
			t.Fatalf("%+v execs %d", proof, f.jump.Execs.Load())
		}
		if strings.Join(f.auths.list(), ",") != remoteFP && !strings.Contains(strings.Join(f.auths.list(), ","), remoteFP) {
			t.Fatalf("auths %v want %s", f.auths.list(), remoteFP)
		}
		if strings.Contains(f.jump.Sent(), "PRIVATE KEY") {
			t.Fatal("private key left the jumper")
		}
	})

	t.Run("both missing", func(t *testing.T) {
		f, _, _ := newKeyFixture(t, false, false)
		_, err := f.s.TestDraft(context.Background(), f.input("auto"))
		if err == nil || !strings.Contains(err.Error(), "KEY_NOT_FOUND_BOTH") {
			t.Fatal(err)
		}
		if f.target.Accepts.Load() != 0 {
			t.Fatal("target was contacted")
		}
	})

	t.Run("local permission does not fall back", func(t *testing.T) {
		f, _, _ := newKeyFixture(t, true, true)
		path := filepath.Join(f.home, ".ssh", "dev.pem")
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		if _, err := os.ReadFile(path); err == nil {
			t.Skip("mode 000 is readable")
		}
		_, err := f.s.TestDraft(context.Background(), f.input("auto"))
		if err == nil || !strings.Contains(err.Error(), "KEY_PERMISSION") {
			t.Fatal(err)
		}
		if f.jump.Accepts.Load() != 0 || f.jump.Execs.Load() != 0 {
			t.Fatal("fell back to jumper")
		}
	})

	t.Run("manual local missing does not dial", func(t *testing.T) {
		f, _, _ := newKeyFixture(t, false, true)
		_, err := f.s.TestDraft(context.Background(), f.input("local"))
		if err == nil || !strings.Contains(err.Error(), "KEY_NOT_FOUND") {
			t.Fatal(err)
		}
		if f.jump.Accepts.Load() != 0 || f.target.Accepts.Load() != 0 {
			t.Fatal("dialed despite missing local key")
		}
	})

	t.Run("manual jumper ignores local key", func(t *testing.T) {
		f, localFP, remoteFP := newKeyFixture(t, true, true)
		if err := os.Chmod(filepath.Join(f.home, ".ssh", "dev.pem"), 0); err != nil {
			t.Fatal(err)
		}
		proof, err := f.s.TestDraft(context.Background(), f.input("jumper"))
		if err != nil {
			t.Fatal(err)
		}
		if proof.KeySource != "jumper" || strings.Contains(strings.Join(f.auths.list(), ","), localFP) {
			t.Fatalf("used local key: %+v %v", proof, f.auths.list())
		}
		if !strings.Contains(strings.Join(f.auths.list(), ","), remoteFP) {
			t.Fatalf("auths %v", f.auths.list())
		}
	})

	t.Run("legacy empty source stays local", func(t *testing.T) {
		f, localFP, _ := newKeyFixture(t, true, true)
		in := f.input("")
		proof, err := f.s.TestDraft(context.Background(), in)
		if err != nil || proof.KeySource != "local" || f.jump.Execs.Load() != 0 {
			t.Fatalf("%+v %v execs %d", proof, err, f.jump.Execs.Load())
		}
		if !strings.Contains(strings.Join(f.auths.list(), ","), localFP) {
			t.Fatal(f.auths.list())
		}
	})
}

func TestRemoteKeyFailuresAndSavedIdentity(t *testing.T) {
	f, _, remoteFP := newKeyFixture(t, false, true)
	f.jump.SetDelay(2 * time.Second)
	in := f.input("auto")
	in.TimeoutSeconds = 1
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := f.s.TestDraft(ctx, in)
	if err == nil || !strings.Contains(err.Error(), "TIMEOUT") && !strings.Contains(err.Error(), "CANCELED") {
		t.Fatal(err)
	}
	f.jump.SetDelay(0)

	cancelCtx, stop := context.WithCancel(context.Background())
	stop()
	_, err = f.s.TestDraft(cancelCtx, in)
	if err == nil || !strings.Contains(err.Error(), "CANCELED") && !strings.Contains(err.Error(), "TIMEOUT") {
		t.Fatal(err)
	}

	closed, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := closed.Addr().(*net.TCPAddr).Port
	_ = closed.Close()
	_, err = f.s.storage.Update(func(c *conf.Config) error {
		c.Jumpers[0].Port = closedPort
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.s.TestDraft(context.Background(), f.input("jumper"))
	if err == nil || !strings.Contains(err.Error(), "hop_1") || !strings.Contains(err.Error(), "CONNECTION_REFUSED") {
		t.Fatal(err)
	}
	if f.target.Accepts.Load() != 0 {
		t.Fatal("target contacted after jumper failure")
	}
	_, err = f.s.storage.Update(func(c *conf.Config) error {
		c.Jumpers[0].Port = f.jump.Jumper.Port
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	in = f.input("auto")
	in.TimeoutSeconds = 30
	proof, err := f.s.TestDraft(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	in.VerificationToken = proof.VerificationToken
	state, err := f.s.SaveResource(in)
	if err != nil {
		t.Fatal(err)
	}
	id := state.Resources[0].ID
	if _, err = f.s.SetEnabled(id, true); err != nil {
		t.Fatal(err)
	}
	before := len(f.auths.list())
	if _, err = f.s.runSSH(context.Background(), id, "hostname", false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(f.auths.list(), ","), remoteFP) {
		t.Fatal(f.auths.list())
	}
	os.Remove(filepath.Join(f.jumpDir, ".ssh", "dev.pem"))
	_, otherFP, _ := writeKey(t, filepath.Join(f.jumpDir, ".ssh", "dev.pem"), "")
	if _, err = f.s.runSSH(context.Background(), id, "hostname", false); err == nil || err.Error() != "RESOURCE_CHANGED" {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(f.auths.list()[before:], ","), otherFP) {
		t.Fatal("replacement key was used")
	}
	if _, err = f.s.SetEnabled(id, true); err == nil {
		t.Fatal("enabled after key replacement")
	}
}

func TestLocalKeyAppearsAndSourceSwitch(t *testing.T) {
	f, localFP, _ := newKeyFixture(t, true, true)
	localPath := filepath.Join(f.home, ".ssh", "dev.pem")
	saved, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(localPath); err != nil {
		t.Fatal(err)
	}
	in := f.input("auto")
	proof, err := f.s.TestDraft(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if proof.KeySource != "jumper" {
		t.Fatalf("source %s", proof.KeySource)
	}
	in.VerificationToken = proof.VerificationToken
	state, err := f.s.SaveResource(in)
	if err != nil {
		t.Fatal(err)
	}
	id := state.Resources[0].ID
	if _, err = f.s.SetEnabled(id, true); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(localPath, saved, 0600); err != nil {
		t.Fatal(err)
	}
	before := len(f.auths.list())
	if _, err = f.s.runSSH(context.Background(), id, "hostname", false); err == nil || err.Error() != "RESOURCE_CHANGED" {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(f.auths.list()[before:], ","), localFP) {
		t.Fatal("new local key was used")
	}
	in.ID = id
	in.KeySource = "local"
	in.VerificationToken = ""
	in.JumperRefs = state.Resources[0].JumperRefs
	proof, err = f.s.TestDraft(context.Background(), in)
	if err != nil || proof.KeySource != "local" {
		t.Fatalf("%+v %v", proof, err)
	}
}

func TestEncryptedRemoteKeyIsRejected(t *testing.T) {
	f, _, _ := newKeyFixture(t, false, false)
	_, _, _ = writeKey(t, filepath.Join(f.jumpDir, ".ssh", "dev.pem"), "secret-pass")
	_, err := f.s.TestDraft(context.Background(), f.input("jumper"))
	if err == nil || !strings.Contains(err.Error(), "REMOTE_ENCRYPTED") {
		t.Fatal(err)
	}
	if f.target.Accepts.Load() != 0 {
		t.Fatal("encrypted key authenticated")
	}
}

func TestTargetRefusedIsNotJumperAuth(t *testing.T) {
	f, _, _ := newKeyFixture(t, true, false)
	closed, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := closed.Addr().(*net.TCPAddr).Port
	_ = closed.Close()
	in := f.input("local")
	in.TargetPort = port
	_, err = f.s.TestDraft(context.Background(), in)
	if err == nil || !strings.Contains(err.Error(), "GW:target:CONNECTION_REFUSED") {
		t.Fatal(err)
	}
}

func TestRemoteClientMissing(t *testing.T) {
	f, _, _ := newKeyFixture(t, false, true)
	dir := t.TempDir()
	bin, err := exec.LookPath("base64")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(bin, filepath.Join(dir, "base64")); err != nil {
		t.Fatal(err)
	}
	f.jump.Path = dir
	_, err = f.s.TestDraft(context.Background(), f.input("jumper"))
	if err == nil || !strings.Contains(err.Error(), "REMOTE_CLIENT_MISSING") {
		t.Fatal(err)
	}
	if f.target.Accepts.Load() != 0 {
		t.Fatal("target contacted without a remote client")
	}
}

func TestHopReorderDropsVerification(t *testing.T) {
	f, _, remoteFP := newKeyFixture(t, false, true)
	otherDir := t.TempDir()
	other := testssh.StartServer(t, "jump", "jump", nil, nil, testssh.WithShell(otherDir))
	other.Jumper.ID = 2
	other.Jumper.Name = "edge"
	_, err := f.s.storage.Update(func(c *conf.Config) error {
		c.Jumpers = append(c.Jumpers, other.Jumper)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	in := f.input("jumper")
	in.JumperIDs = []int{2, 1}
	proof, err := f.s.TestDraft(context.Background(), in)
	if err != nil || proof.KeySource != "jumper" {
		t.Fatalf("%+v %v", proof, err)
	}
	in.VerificationToken = proof.VerificationToken
	state, err := f.s.SaveResource(in)
	if err != nil {
		t.Fatal(err)
	}
	id := state.Resources[0].ID
	if _, err = f.s.SetEnabled(id, true); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.runSSH(context.Background(), id, "hostname", false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(f.auths.list(), ","), remoteFP) {
		t.Fatal(f.auths.list())
	}
	refs := append([]string(nil), state.Resources[0].JumperRefs...)
	if len(refs) != 2 {
		t.Fatal(refs)
	}
	f.s.mu.Lock()
	f.s.data.Resources[0].JumperRefs = []string{refs[1], refs[0]}
	f.s.mu.Unlock()
	jumpAccepts, otherAccepts, targetAccepts := f.jump.Accepts.Load(), other.Accepts.Load(), f.target.Accepts.Load()
	if _, err = f.s.runSSH(context.Background(), id, "hostname", false); err == nil || err.Error() != "RESOURCE_CHANGED" {
		t.Fatal(err)
	}
	if f.jump.Accepts.Load() != jumpAccepts || other.Accepts.Load() != otherAccepts || f.target.Accepts.Load() != targetAccepts {
		t.Fatal("reordered chain was dialed with the old verification")
	}
}

func TestCheckPathLocalDoesNotNeedTargetFields(t *testing.T) {
	f, _, _ := newKeyFixture(t, true, false)
	report, err := f.s.CheckKeyPath(context.Background(), ResourceInput{Resource: Resource{
		AuthType: "ssh_key", KeyPath: "~/.ssh/dev.pem", KeySource: "local", TimeoutSeconds: 30,
	}})
	if err != nil || report.Status != "ok" || report.Source != "local" || report.Stage != "local" {
		t.Fatalf("%+v %v", report, err)
	}
	if f.jump.Accepts.Load() != 0 || f.target.Accepts.Load() != 0 {
		t.Fatal("local key check must not dial")
	}
}

func TestCheckPathDoesNotMeanLogin(t *testing.T) {
	f, _, _ := newKeyFixture(t, true, false)
	report, err := f.s.CheckKeyPath(context.Background(), f.input("auto"))
	if err != nil || report.Status != "ok" || report.Source != "local" || report.Stage != "local" {
		t.Fatalf("%+v %v", report, err)
	}
	if f.target.Accepts.Load() != 0 || f.jump.Accepts.Load() != 0 {
		t.Fatal("check dialed")
	}
}

func TestJumperKeyBypassHostVerification(t *testing.T) {
	f, _, _ := newKeyFixture(t, false, true)
	if err := os.Remove(filepath.Join(f.jumpDir, ".ssh", "known_hosts")); err != nil {
		t.Fatal(err)
	}

	strict := f.input("jumper")
	strict.BypassHostVerification = false
	if _, err := f.s.TestDraft(context.Background(), strict); err == nil || !strings.Contains(err.Error(), "HOST_KEY_UNKNOWN") {
		t.Fatalf("expected HOST_KEY_UNKNOWN without bypass, got %v", err)
	}

	bypass := f.input("jumper")
	bypass.BypassHostVerification = true
	proof, err := f.s.TestDraft(context.Background(), bypass)
	if err != nil || proof.KeySource != "jumper" {
		t.Fatalf("bypass test draft failed: %+v %v", proof, err)
	}
	bypass.VerificationToken = proof.VerificationToken
	state, err := f.s.SaveResource(bypass)
	if err != nil || !state.Resources[0].Verified || !state.Resources[0].BypassHostVerification {
		t.Fatalf("save failed: %+v %v", state.Resources, err)
	}
	id := state.Resources[0].ID
	if _, err = f.s.SetEnabled(id, true); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.runSSH(context.Background(), id, "hostname", false); err != nil {
		t.Fatalf("runSSH with bypass failed: %v", err)
	}

	// Changing the pinned host key must still reject execution even with bypass enabled.
	f.s.mu.Lock()
	f.s.data.Resources[0].SSHHostKey = "SHA256:0000000000000000000000000000000000000000000"
	f.s.mu.Unlock()
	execsBefore := f.target.Execs.Load()
	if _, err = f.s.runSSH(context.Background(), id, "hostname", false); err == nil {
		t.Fatal("expected host key mismatch error")
	}
	if f.target.Execs.Load() != execsBefore {
		t.Fatal("command executed despite host key mismatch")
	}
}
