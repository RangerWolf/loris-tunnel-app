package gateway

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
	"loris-tunnel/internal/forward"
	"loris-tunnel/internal/model"
)

// remoteKeyScript is a fixed program. User paths and commands arrive on stdin,
// never inside the shell command string. It does not print private key bytes.
const remoteKeyScript = `
set -eu
export LC_ALL=C LANG=C SSH_ASKPASS_REQUIRE=never
decode() {
  if printf YQ== | base64 -d >/dev/null 2>&1; then
    printf %s "$1" | base64 -d
  else
    printf %s "$1" | base64 -D
  fi
}
IFS= read -r op_b64 || exit 1
IFS= read -r path_b64 || exit 1
IFS= read -r user_b64 || exit 1
IFS= read -r host_b64 || exit 1
IFS= read -r port_b64 || exit 1
IFS= read -r cmd_b64 || true
IFS= read -r expect_b64 || true
IFS= read -r timeout_b64 || true
IFS= read -r expect_host_b64 || true
IFS= read -r bypass_host_b64 || true
op=$(decode "$op_b64")
keypath=$(decode "$path_b64")
user=$(decode "$user_b64")
host=$(decode "$host_b64")
port=$(decode "$port_b64")
cmd=$(decode "$cmd_b64")
expect=$(decode "$expect_b64")
timeout=$(decode "$timeout_b64")
expect_host=$(decode "$expect_host_b64")
bypass_host=$(decode "$bypass_host_b64")
tilde=$(printf '~')
prefix=$(printf '~/')
case "$keypath" in
  "$tilde") keypath=$HOME ;;
  "$prefix"*) keypath="$HOME/${keypath#"$prefix"}" ;;
esac
fail() { printf 'LORIS1 ERR %s\n' "$1"; exit 0; }
if ! command -v ssh-keygen >/dev/null 2>&1; then fail REMOTE_CLIENT_MISSING; fi
if [ "$op" != "check" ] && ! command -v ssh >/dev/null 2>&1; then fail REMOTE_CLIENT_MISSING; fi
if [ ! -e "$keypath" ]; then fail REMOTE_NOT_FOUND; fi
if [ -d "$keypath" ]; then fail REMOTE_DIRECTORY; fi
if [ ! -r "$keypath" ]; then fail REMOTE_PERMISSION; fi
warn=""
perm=$(stat -c '%a' "$keypath" 2>/dev/null || stat -f '%Lp' "$keypath" 2>/dev/null || true)
case "$perm" in
  ''|*[!0-7]*) perm="" ;;
esac
if [ -n "$perm" ] && [ $((0$perm & 077)) -ne 0 ]; then
  p="$perm"
  while [ ${#p} -lt 4 ]; do p="0$p"; done
  warn="WARN KEY_PERMISSION_WIDE $p"
fi
errf=$(mktemp)
src="$keypath"
tmpkey=""
if [ -n "$warn" ]; then
  tmpkey=$(mktemp)
  chmod 600 "$tmpkey"
  cat "$keypath" > "$tmpkey"
  src="$tmpkey"
fi
cleanup() { rm -f "$errf"; [ -z "$tmpkey" ] || rm -f "$tmpkey"; }
trap cleanup EXIT
set +e
pub=$(ssh-keygen -y -P "" -f "$src" 2>"$errf")
st=$?
set -e
if [ "$st" -ne 0 ]; then
  if grep -Eiq 'passphrase|encrypted|incorrect' "$errf"; then fail REMOTE_ENCRYPTED; fi
  fail KEY_PARSE
fi
rm -f "$errf"
[ -z "$tmpkey" ] || rm -f "$tmpkey"
tmpkey=""
fp=$(printf '%s\n' "$pub" | ssh-keygen -lf - | awk '{print $2}')
case $fp in
  SHA256:*) ;;
  *) fail KEY_PARSE ;;
esac
if [ -n "$expect" ] && [ "$fp" != "$expect" ]; then fail KEY_MISMATCH; fi
if [ "$op" = "check" ]; then
  if [ -n "$warn" ]; then
    printf 'LORIS1 OK %s %s\n' "$fp" "$warn"
  else
    printf 'LORIS1 OK %s\n' "$fp"
  fi
  exit 0
fi
case $timeout in
  ""|*[!0-9]*) timeout=10 ;;
esac
if [ -z "$cmd" ]; then cmd=true; fi
tmp=$(mktemp)
outf=$(mktemp)
cmderr=$(mktemp)
sshlog=$(mktemp)
scantmp=""
cleanup_exec() { rm -f "$tmp" "$outf" "$cmderr" "$sshlog"; [ -z "$scantmp" ] || rm -f "$scantmp"; }
trap cleanup_exec EXIT
run_ssh() {
  set +e
  ssh -p "$port" \
    -o BatchMode=yes \
    -o IdentitiesOnly=yes \
    -o IdentityFile="$keypath" \
    -o PreferredAuthentications=publickey \
    -o PasswordAuthentication=no \
    -o KbdInteractiveAuthentication=no \
    -o NumberOfPasswordPrompts=0 \
    -o StrictHostKeyChecking="$1" \
    -o HashKnownHosts=no \
    -o UpdateHostKeys=no \
    -o UserKnownHostsFile="$tmp" \
    -o GlobalKnownHostsFile=/dev/null \
    -o ConnectTimeout="$timeout" \
    -o LogLevel=ERROR \
    -E "$sshlog" \
    -- "$user@$host" "$2" >"$outf" 2>"$cmderr"
  st=$?
  set -e
  if grep -q "Host key verification failed" "$sshlog" "$cmderr"; then fail HOST_KEY_CHANGED; fi
  if grep -q "Permission denied" "$sshlog"; then fail AUTH_FAILED; fi
  if grep -q "Connection refused" "$sshlog" "$cmderr"; then fail CONNECTION_REFUSED; fi
  if grep -Eq 'timed out|Timeout' "$sshlog" "$cmderr"; then fail TIMEOUT; fi
  if [ "$st" -eq 255 ]; then fail CONNECTION_FAILED; fi
}
hostfp=""
strict_opt="yes"
already_ran=0
if [ "$bypass_host" != "1" ]; then
  kh=$HOME/.ssh/known_hosts
  if [ ! -f "$kh" ]; then fail HOST_KEY_UNKNOWN; fi
  cp "$kh" "$tmp"
  bracket="[$host]:$port"
  found=0
  if ssh-keygen -F "$bracket" -f "$tmp" >/dev/null 2>&1; then found=1; fi
  if ssh-keygen -F "$host" -f "$tmp" >/dev/null 2>&1; then found=1; fi
  if [ "$found" -ne 1 ]; then fail HOST_KEY_UNKNOWN; fi
  hostline=$(ssh-keygen -F "$bracket" -f "$tmp" 2>/dev/null | awk '!/^#/ && !seen {print; seen=1}')
  if [ -z "$hostline" ]; then
    hostline=$(ssh-keygen -F "$host" -f "$tmp" 2>/dev/null | awk '!/^#/ && !seen {print; seen=1}')
  fi
  hostfp=$(printf '%s\n' "$hostline" | ssh-keygen -lf - 2>/dev/null | awk '{print $2}')
  case $hostfp in
    SHA256:*) ;;
    *) fail HOST_KEY_UNKNOWN ;;
  esac
  if [ -n "$expect_host" ] && [ "$hostfp" != "$expect_host" ]; then fail HOST_KEY_CHANGED; fi
else
  strict_opt="no"
  if [ -n "$expect_host" ]; then
    matched=0
    scanned=0
    if command -v ssh-keyscan >/dev/null 2>&1; then
      scantmp=$(mktemp)
      ssh-keyscan -T "$timeout" -p "$port" "$host" >"$scantmp" 2>/dev/null || true
      while IFS= read -r line; do
        case "$line" in
          ""|\#*) continue ;;
        esac
        linefp=$(printf '%s\n' "$line" | ssh-keygen -lf - 2>/dev/null | awk '{print $2}')
        case $linefp in
          SHA256:*) scanned=1 ;;
          *) continue ;;
        esac
        if [ "$linefp" = "$expect_host" ]; then
          printf '%s\n' "$line" > "$tmp"
          hostfp="$linefp"
          strict_opt="yes"
          matched=1
          break
        fi
      done < "$scantmp"
    fi
    if [ "$scanned" -eq 1 ] && [ "$matched" -ne 1 ]; then fail HOST_KEY_CHANGED; fi
    if [ "$matched" -ne 1 ]; then
      run_ssh no true
      hostfp=$(ssh-keygen -lf "$tmp" 2>/dev/null | awk 'NR==1{print $2}')
      case $hostfp in
        SHA256:*) ;;
        *) fail HOST_KEY_UNKNOWN ;;
      esac
      if [ "$hostfp" != "$expect_host" ]; then fail HOST_KEY_CHANGED; fi
      strict_opt="yes"
      if [ "$cmd" = "true" ]; then already_ran=1; fi
    fi
  fi
fi
if [ "$already_ran" -ne 1 ]; then
  run_ssh "$strict_opt" "$cmd"
fi
if [ -z "$hostfp" ]; then
  hostfp=$(ssh-keygen -lf "$tmp" 2>/dev/null | awk 'NR==1{print $2}')
fi
case $hostfp in
  SHA256:*) ;;
  *) fail HOST_KEY_UNKNOWN ;;
esac
if [ -n "$expect_host" ] && [ "$hostfp" != "$expect_host" ]; then fail HOST_KEY_CHANGED; fi
outn=$(wc -c < "$outf" | tr -d " ")
errn=$(wc -c < "$cmderr" | tr -d " ")
printf 'LORIS1 OK %s %s %s\n' "$fp" "$hostfp" "$st"
printf '%s\n' "$outn"
cat "$outf"
printf '%s\n' "$errn"
cat "$cmderr"
`

// KeyCheckResult is a redacted file check. Status ok means the file is usable, not that login succeeded.
type KeyCheckResult struct {
	Source     string `json:"source"`
	Stage      string `json:"stage"`
	Status     string `json:"status"`
	Place      string `json:"place,omitempty"`
	JumperName string `json:"jumperName,omitempty"`
	Warning    string `json:"warning,omitempty"`
	Mode       string `json:"mode,omitempty"`
}

type resolvedKey struct {
	Source      string
	Fingerprint string
	JumperName  string
	Warning     string
	Mode        string
}

type remoteOutcome struct {
	Fingerprint string
	HostKey     string
	Stdout      string
	Stderr      string
	Exit        int
	Truncated   bool
	Code        string
	Warning     string
	Mode        string
}

func canonicalKeySource(value string) string {
	switch strings.TrimSpace(value) {
	case "auto":
		return "auto"
	case "jumper":
		return "jumper"
	default:
		return "local"
	}
}

func validateKeyPath(path string) error {
	path = strings.TrimSpace(path)
	if path == "" {
		return &forward.KeyError{Reason: forward.KeyReasonEmpty}
	}
	if len(path) > 4096 || strings.ContainsAny(path, "\x00\n\r") || strings.HasPrefix(path, "-") {
		return &forward.KeyError{Reason: forward.KeyReasonParse}
	}
	return nil
}

func (s *Service) resolveTargetKey(ctx context.Context, mode, path, passphrase string, load func() ([]model.Jumper, error)) (resolvedKey, error) {
	if err := validateKeyPath(path); err != nil {
		return resolvedKey{}, err
	}
	mode = canonicalKeySource(mode)
	if mode != "jumper" {
		id, err := inspectLocalKey(path, passphrase)
		if err == nil || mode == "local" {
			return id, err
		}
		var keyErr *forward.KeyError
		if !errors.As(err, &keyErr) || keyErr.Reason != forward.KeyReasonNotFound {
			return resolvedKey{}, err
		}
	}
	chain, err := load()
	if err != nil || len(chain) == 0 {
		if err == nil {
			err = errors.New("INVALID_TARGET")
		}
		return resolvedKey{}, err
	}
	id, err := s.inspectJumperKey(ctx, path, chain)
	if err != nil && mode == "auto" && remoteCode(err) == "REMOTE_NOT_FOUND" {
		return resolvedKey{}, gw("key", "KEY_NOT_FOUND_BOTH", "jumper_file")
	}
	return id, err
}

func inspectLocalKey(path, passphrase string) (resolvedKey, error) {
	info, err := forward.InspectPrivateKeyInfo(path, passphrase)
	if err != nil {
		return resolvedKey{}, err
	}
	return resolvedKey{Source: "local", Fingerprint: info.Fingerprint, Warning: info.Warning, Mode: info.Mode}, nil
}

func (s *Service) inspectJumperKey(ctx context.Context, path string, chain []model.Jumper) (resolvedKey, error) {
	out, err := s.remoteKey(ctx, chain, "check", path, "", "", 0, "", "", "", false, 10)
	if err != nil {
		return resolvedKey{}, err
	}
	return resolvedKey{Source: "jumper", Fingerprint: out.Fingerprint, JumperName: lastJumperName(chain), Warning: out.Warning, Mode: out.Mode}, nil
}

func lastJumperName(chain []model.Jumper) string {
	if len(chain) == 0 {
		return ""
	}
	hop := chain[len(chain)-1]
	if name := strings.TrimSpace(hop.Name); name != "" {
		return name
	}
	return hop.Host
}

func (s *Service) remoteKey(ctx context.Context, chain []model.Jumper, op, path, user, host string, port int, command, expect, expectHost string, bypassHostVerification bool, timeout int) (remoteOutcome, error) {
	if len(chain) == 0 {
		return remoteOutcome{}, errors.New("INVALID_TARGET")
	}
	client, closeChain, err := forward.DialSSHChainContextWithTraffic(ctx, chain, nil, s.traffic)
	if err != nil {
		return remoteOutcome{}, err
	}
	defer closeChain()
	session, err := client.NewSession()
	if err != nil {
		return remoteOutcome{}, gw(fmt.Sprintf("hop_%d", len(chain)), "CONNECTION_FAILED", "jumper_connect")
	}
	defer session.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = session.Close()
		case <-done:
		}
	}()
	bypass := "0"
	if bypassHostVerification {
		bypass = "1"
	}
	fields := []string{op, strings.TrimSpace(path), user, host, strconv.Itoa(port), command, expect, strconv.Itoa(timeout), expectHost, bypass}
	var stdin strings.Builder
	for _, field := range fields {
		stdin.WriteString(base64.StdEncoding.EncodeToString([]byte(field)))
		stdin.WriteByte('\n')
	}
	session.Stdin = strings.NewReader(stdin.String())
	stdout, pw := io.Pipe()
	session.Stdout = pw
	session.Stderr = io.Discard
	runErr := make(chan error, 1)
	go func() {
		err := session.Run("sh -c " + shellQuote(remoteKeyScript))
		_ = pw.CloseWithError(err)
		runErr <- err
	}()
	outcome, parseErr := parseRemote(stdout)
	waitErr := <-runErr
	if ctx.Err() != nil {
		return remoteOutcome{}, ctx.Err()
	}
	if parseErr != nil {
		var exit interface{ ExitStatus() int }
		if errors.As(waitErr, &exit) && exit.ExitStatus() == 127 {
			return remoteOutcome{}, gw(fmt.Sprintf("hop_%d", len(chain)), "REMOTE_CLIENT_MISSING", "jumper_file")
		}
		return remoteOutcome{}, gw(remoteFailurePlace("CONNECTION_FAILED", len(chain)), "CONNECTION_FAILED", "jumper_file")
	}
	if outcome.Code != "" {
		code := outcome.Code
		if !knownRemoteCode(code) {
			code = "CONNECTION_FAILED"
		}
		return remoteOutcome{}, gw(remoteFailurePlace(code, len(chain)), code, remoteStage(code))
	}
	return outcome, nil
}

func remoteFailurePlace(code string, hop int) string {
	switch code {
	case "AUTH_FAILED", "HOST_KEY_UNKNOWN", "HOST_KEY_CHANGED", "CONNECTION_REFUSED", "TIMEOUT", "KEY_MISMATCH", "CONNECTION_FAILED":
		return "target"
	default:
		return fmt.Sprintf("hop_%d", hop)
	}
}

func remoteStage(code string) string {
	switch code {
	case "AUTH_FAILED", "HOST_KEY_UNKNOWN", "HOST_KEY_CHANGED", "CONNECTION_REFUSED", "TIMEOUT", "CONNECTION_FAILED", "KEY_MISMATCH":
		return "target_auth"
	default:
		return "jumper_file"
	}
}

func remoteCode(err error) string {
	var diag *diagError
	if errors.As(err, &diag) {
		return diag.Code
	}
	return ""
}

func knownRemoteCode(code string) bool {
	switch code {
	case "REMOTE_NOT_FOUND", "REMOTE_DIRECTORY", "REMOTE_PERMISSION", "REMOTE_ENCRYPTED", "REMOTE_CLIENT_MISSING", "KEY_PARSE", "KEY_MISMATCH", "HOST_KEY_UNKNOWN", "HOST_KEY_CHANGED", "AUTH_FAILED", "CONNECTION_REFUSED", "TIMEOUT", "CONNECTION_FAILED":
		return true
	default:
		return false
	}
}

func parseRemote(r io.Reader) (remoteOutcome, error) {
	br := bufio.NewReader(r)
	line, err := br.ReadString('\n')
	if err != nil && line == "" {
		return remoteOutcome{}, err
	}
	fields := strings.Fields(strings.TrimRight(line, "\r\n"))
	if len(fields) < 3 || fields[0] != "LORIS1" {
		return remoteOutcome{}, errors.New("remote status")
	}
	if fields[1] == "ERR" {
		return remoteOutcome{Code: fields[2]}, nil
	}
	if fields[1] != "OK" || !strings.HasPrefix(fields[2], "SHA256:") {
		return remoteOutcome{}, errors.New("remote status")
	}
	out := remoteOutcome{Fingerprint: fields[2]}
	if len(fields) == 3 {
		return out, nil
	}
	if len(fields) >= 5 && fields[3] == "WARN" {
		if fields[4] == forward.KeyReasonPermissionWide {
			out.Warning = forward.KeyReasonPermissionWide
			if len(fields) >= 6 {
				out.Mode = fields[5]
			}
		}
		return out, nil
	}
	if len(fields) < 5 || !strings.HasPrefix(fields[3], "SHA256:") {
		return remoteOutcome{}, errors.New("remote status")
	}
	exitCode, err := strconv.Atoi(fields[4])
	if err != nil {
		return remoteOutcome{}, err
	}
	stdout, truncOut, err := readCounted(br, 1<<20)
	if err != nil {
		return remoteOutcome{}, err
	}
	stderr, truncErr, err := readCounted(br, 1<<20)
	if err != nil {
		return remoteOutcome{}, err
	}
	out.HostKey, out.Stdout, out.Stderr, out.Exit = fields[3], stdout, stderr, exitCode
	out.Truncated = truncOut || truncErr
	return out, nil
}

func readCounted(br *bufio.Reader, limit int) (string, bool, error) {
	line, err := br.ReadString('\n')
	if err != nil && line == "" {
		return "", false, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || n < 0 || n > 8<<20 {
		return "", false, errors.New("remote length")
	}
	buf := make([]byte, n)
	if _, err = io.ReadFull(br, buf); err != nil {
		return "", false, err
	}
	if n > limit {
		return string(buf[:limit]), true, nil
	}
	return string(buf), false, nil
}

// dialPrepared connects the jumper chain plus the final target hop.
// pin is the previously verified host fingerprint. An empty pin records the presented key.
func (s *Service) dialPrepared(ctx context.Context, chain []model.Jumper, target model.Jumper, pin string) (*ssh.Client, func(), string, error) {
	hops := append(append([]model.Jumper{}, chain...), target)
	var hostKey string
	client, closeChain, err := forward.DialSSHChainContextWithTraffic(ctx, hops, func(_ string, _ net.Addr, key ssh.PublicKey) error {
		hostKey = ssh.FingerprintSHA256(key)
		if pin != "" && hostKey != pin {
			return errors.New("target SSH host key changed")
		}
		return nil
	}, s.traffic)
	if err != nil {
		return nil, nil, "", err
	}
	return client, closeChain, hostKey, nil
}

func runSession(ctx context.Context, client *ssh.Client, command string) (remoteOutcome, error) {
	if command == "" || client == nil {
		return remoteOutcome{}, nil
	}
	session, err := client.NewSession()
	if err != nil {
		return remoteOutcome{}, err
	}
	defer session.Close()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = session.Close()
		case <-done:
		}
	}()
	limit := outputLimit{remaining: 1 << 20}
	var stdout, stderr strings.Builder
	session.Stdout = limit.writer(&stdout)
	session.Stderr = limit.writer(&stderr)
	err = session.Run(command)
	out := remoteOutcome{Stdout: stdout.String(), Stderr: stderr.String(), Truncated: limit.truncated}
	if err != nil {
		var exit interface{ ExitStatus() int }
		if errors.As(err, &exit) {
			out.Exit = exit.ExitStatus()
			return out, nil
		}
		return out, err
	}
	return out, nil
}

func targetHop(host string, port int, user, auth, keyPath, password string, bypassHostVerification bool) model.Jumper {
	return model.Jumper{Host: host, Port: port, User: user, AuthType: auth, KeyPath: keyPath, Password: password, BypassHostVerification: bypassHostVerification}
}

func (s *Service) proveServer(ctx context.Context, r Resource, target model.Tunnel, chain []model.Jumper, password string) (string, resolvedKey, error) {
	dynamic := isDynamicSSH(r)
	bypass := r.BypassHostVerification
	pin := r.SSHHostKey
	if dynamic {
		// A dynamic draft test verifies the access configuration against a
		// temporary target. That target's host key is not pinned to the resource.
		bypass = true
		pin = ""
	}
	if r.AuthType != "ssh_key" {
		_, closeChain, hostKey, err := s.dialPrepared(ctx, chain, targetHop(target.RemoteHost, target.RemotePort, r.Username, r.AuthType, r.KeyPath, password, bypass), pin)
		if err != nil {
			return "", resolvedKey{}, presentSSHError(err, true)
		}
		closeChain()
		return hostKey, resolvedKey{}, nil
	}
	mode := canonicalKeySource(r.KeySource)
	pass := password
	if mode == "jumper" {
		pass = ""
	}
	id, err := s.resolveTargetKey(ctx, mode, r.KeyPath, pass, func() ([]model.Jumper, error) { return chain, nil })
	if err != nil {
		return "", resolvedKey{}, presentSSHError(err, false)
	}
	if r.VerifiedKeyFingerprint != "" && (id.Fingerprint != r.VerifiedKeyFingerprint || id.Source != r.VerifiedKeySource) {
		return "", id, errors.New("RESOURCE_CHANGED")
	}
	if id.Source == "jumper" {
		expectHost := r.SSHHostKey
		bypassJumper := r.BypassHostVerification
		if dynamic {
			expectHost = ""
			bypassJumper = true
		}
		out, err := s.remoteKey(ctx, chain, "exec", r.KeyPath, r.Username, target.RemoteHost, target.RemotePort, "", r.VerifiedKeyFingerprint, expectHost, bypassJumper, 10)
		if err != nil {
			return "", id, presentSSHError(err, false)
		}
		return out.HostKey, id, nil
	}
	_, closeChain, hostKey, err := s.dialPrepared(ctx, chain, targetHop(target.RemoteHost, target.RemotePort, r.Username, "ssh_key", r.KeyPath, pass, bypass), pin)
	if closeChain != nil {
		closeChain()
	}
	if err != nil {
		return "", id, presentSSHError(err, true)
	}
	return hostKey, id, nil
}

// CheckKeyPath reports whether the configured private key is usable. It does not log in.
func (s *Service) CheckKeyPath(parent context.Context, in ResourceInput) (KeyCheckResult, error) {
	if strings.TrimSpace(in.AuthType) != "" && in.AuthType != "ssh_key" {
		return KeyCheckResult{Status: "ok", Stage: "ignored"}, nil
	}
	timeout := in.TimeoutSeconds
	if timeout <= 0 {
		timeout = 30
	}
	ctx, finish, err := s.beginPreview(parent, "ssh-key", time.Duration(timeout)*time.Second)
	if err != nil {
		return KeyCheckResult{}, err
	}
	defer finish()
	mode := canonicalKeySource(in.KeySource)
	pass := in.Password
	if mode == "jumper" {
		pass = ""
	}
	id, err := s.resolveTargetKey(ctx, mode, in.KeyPath, pass, func() ([]model.Jumper, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		cfg, err := s.storage.Load()
		if err != nil {
			return nil, err
		}
		return selectJumpers(cfg, in.JumperIDs, in.JumperRefs)
	})
	if err != nil {
		presented := presentSSHError(err, false)
		result := keyResultFromError(presented)
		var diag *diagError
		if errors.As(err, &diag) && diag.Stage != "" {
			result.Stage = diag.Stage
		} else if errors.As(presented, &diag) {
			result.Stage = diag.Stage
		}
		return result, nil
	}
	stage := "local"
	if id.Source == "jumper" {
		stage = "jumper_file"
	}
	return KeyCheckResult{Source: id.Source, Stage: stage, Status: "ok", JumperName: id.JumperName, Warning: id.Warning, Mode: id.Mode}, nil
}

func keyResultFromError(err error) KeyCheckResult {
	var diag *diagError
	if errors.As(err, &diag) {
		return KeyCheckResult{Status: diag.Code, Place: diag.Place, Stage: diag.Stage}
	}
	text := err.Error()
	if strings.HasPrefix(text, "GW:") {
		parts := strings.Split(text, ":")
		if len(parts) == 3 {
			return KeyCheckResult{Status: parts[2], Place: parts[1]}
		}
	}
	return KeyCheckResult{Status: text, Place: "target"}
}
