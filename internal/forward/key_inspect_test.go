package forward

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"golang.org/x/crypto/ssh"
	"loris-tunnel/internal/model"
)

func writeTestKey(t *testing.T, path, passphrase string) string {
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
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, pem.EncodeToMemory(block), 0600); err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return ssh.FingerprintSHA256(signer.PublicKey())
}

func TestInspectPrivateKeyPathsAndFormats(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	first := filepath.Join(home, ".ssh", "id_ed25519")
	otherDir := filepath.Join(home, "elsewhere")
	second := filepath.Join(otherDir, "id_ed25519")
	fp1 := writeTestKey(t, first, "")
	fp2 := writeTestKey(t, second, "")
	if fp1 == fp2 {
		t.Fatal("identical keys")
	}
	signer, fp, err := InspectPrivateKey("~/.ssh/id_ed25519", "")
	if err != nil || fp != fp1 || signer == nil {
		t.Fatalf("tilde: %s %v", fp, err)
	}
	_, fp, err = InspectPrivateKey(first, "")
	if err != nil || fp != fp1 {
		t.Fatalf("absolute: %s %v", fp, err)
	}
	_, fp, err = InspectPrivateKey(second, "")
	if err != nil || fp != fp2 {
		t.Fatalf("other directory: %s %v", fp, err)
	}
	_, fp, err = InspectPrivateKey("id_ed25519", "")
	if err != nil || fp != fp1 {
		t.Fatalf("relative ssh dir: %s %v", fp, err)
	}
	_, _, err = InspectPrivateKey("", "")
	requireKeyReason(t, err, KeyReasonEmpty)
	_, _, err = InspectPrivateKey(filepath.Join(home, "missing"), "")
	requireKeyReason(t, err, KeyReasonNotFound)
	_, _, err = InspectPrivateKey(home, "")
	requireKeyReason(t, err, KeyReasonDirectory)
	blocked := filepath.Join(home, "blocked.pem")
	writeTestKey(t, blocked, "")
	if err = os.Chmod(blocked, 0); err != nil {
		t.Fatal(err)
	}
	if _, err = os.ReadFile(blocked); err == nil {
		t.Skip("process can read mode 000 files")
	}
	_, _, err = InspectPrivateKey(blocked, "")
	requireKeyReason(t, err, KeyReasonPermission)

	locked := filepath.Join(home, "locked")
	writeTestKey(t, locked, "correct-pass")
	_, _, err = InspectPrivateKey(locked, "")
	requireKeyReason(t, err, KeyReasonPassphraseRequired)
	_, _, err = InspectPrivateKey(locked, "wrong-pass")
	requireKeyReason(t, err, KeyReasonPassphraseWrong)
	_, fp, err = InspectPrivateKey(locked, "correct-pass")
	if err != nil || fp == "" {
		t.Fatal(err)
	}
	plain := filepath.Join(home, "plain.pem")
	writeTestKey(t, plain, "")
	_, _, err = InspectPrivateKey(plain, "unused")
	if err != nil {
		t.Fatal(err)
	}
	garbage := filepath.Join(home, "notes.pem")
	if err = os.WriteFile(garbage, []byte("this is not a key\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, _, err = InspectPrivateKey(garbage, "")
	requireKeyReason(t, err, KeyReasonParse)
	_, _, err = InspectPrivateKey(garbage, "guess")
	requireKeyReason(t, err, KeyReasonParse)
}

func TestInspectPrivateKeyPermissionWarning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows does not use POSIX permission bits")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	path := filepath.Join(home, ".ssh", "wide.pem")
	writeTestKey(t, path, "")
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	info, err := InspectPrivateKeyInfo(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Warning != KeyReasonPermissionWide || info.Mode != "0644" || info.Fingerprint == "" {
		t.Fatalf("wide: %+v", info)
	}
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0644 {
		t.Fatalf("permission check must not change the file mode: %v %v", fi, err)
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	info, err = InspectPrivateKeyInfo(path, "")
	if err != nil {
		t.Fatal(err)
	}
	if info.Warning != "" || info.Mode != "" {
		t.Fatalf("private mode should not warn: %+v", info)
	}
}

func requireKeyReason(t *testing.T, err error, reason string) {
	t.Helper()
	var keyErr *KeyError
	if !errors.As(err, &keyErr) || keyErr.Reason != reason {
		t.Fatalf("got %v, want %s", err, reason)
	}
}

func TestChainErrorRefusedAndMissingKey(t *testing.T) {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	_, _, err = DialSSHChainContext(t.Context(), []model.Jumper{{
		Host: "127.0.0.1", Port: port, User: "user", AuthType: "password", Password: "secret", BypassHostVerification: true,
	}}, nil)
	var chain *ChainError
	if !errors.As(err, &chain) || chain.Hop != 1 || chain.Stage != "dial" || chain.Reason != "CONNECTION_REFUSED" {
		t.Fatalf("refused: %#v %v", chain, err)
	}
	_, _, err = DialSSHChainContext(t.Context(), []model.Jumper{{
		Host: "127.0.0.1", Port: port, User: "user", AuthType: "ssh_key", KeyPath: filepath.Join(t.TempDir(), "missing"), BypassHostVerification: true,
	}}, nil)
	if !errors.As(err, &chain) || chain.Stage != "auth" || chain.Reason != "KEY_NOT_FOUND" {
		t.Fatalf("missing key: %#v %v", chain, err)
	}
}
