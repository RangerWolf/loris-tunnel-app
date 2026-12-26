package gateway

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func readonlyPolicy() Policy {
	return Policy{Type: "ssh", Mode: "readonly", EnabledGroups: defaultReadonlyGroups(), AllowPipeline: true, AllowGlob: true, AllowStderrMerge: true}
}

func TestReadonlyOperations(t *testing.T) {
	p := readonlyPolicy()
	allowed := []string{
		"hostname", "whoami", "date '+%F %T'", "uptime", "uname -a", "id",
		"free -h", "top -bn1 | head -20", "vmstat 1 5", "mpstat -P ALL 1 5", "lscpu",
		"df -h /opt/kafka/kafka/kafka-logs/", "du -sh /opt/flink", "lsblk -f", "iostat -x 1 2",
		"ps aux | grep -E 'flink|java'", "pgrep -af java", "pidstat -p ALL 1 2",
		"ip addr", "ip route show", "ss -lntp", "netstat -rn",
		"ls -lh /opt/flink/flink/log/", "stat /etc/hostname", "file /etc/hostname", "cat /etc/hostname",
		"tail -n 300 /opt/flink/flink/log/*.log",
		"find /opt/flink/log -name '*.log' -newer /tmp",
		"journalctl -u kubelet --since '30 min ago' --no-pager | tail -200",
		"journalctl -u nginx --since \"30 min ago\" | grep -i error | tail -100",
		"dmesg | grep -i error | tail -50",
		"systemctl status nginx", "systemctl list-units --type=service",
		"docker ps -a", "docker logs adx-bidder --tail 200 2>&1 | tail -100",
		"docker stats --no-stream adx-bidder", "docker inspect adx-bidder", "docker images",
		"zcat /var/log/app.log.1.gz | grep error | wc -l",
		"zgrep -i error /var/log/app.log.1.gz",
		"ps aux | grep java | sort -n | uniq -c | cut -d ' ' -f 1",
	}
	for _, cmd := range allowed {
		t.Run(cmd, func(t *testing.T) {
			result, err := authorizedCommand(p, cmd)
			if err != nil {
				t.Fatalf("rejected: %v", err)
			}
			if !strings.HasPrefix(result, "PATH=/usr/bin:/bin:/usr/sbin:/sbin command ") {
				t.Fatalf("not rebuilt: %s", result)
			}
		})
	}
	for _, cmd := range []string{
		"ps aux | rm /tmp/file", "df -h && uptime", "df -h; uptime", "df -h || uptime",
		"df -h > /tmp/file", "df -h 2>/tmp/file", "df -h 1>&2", "df -h 2>&1 2>&1",
		"df -h &", "! df -h", "(df -h)", "df $(id)", "df \"$HOME\"", "A=1 df -h",
		"df -h | bash", "/tmp/df -h", "python3 -c pass", "awk '{print}'", "sed -n p",
		"find /opt -delete", "find /opt -exec uptime ';'", "find /opt -fprint /tmp/x",
		"docker restart adx", "docker exec adx uptime", "docker logs --follow adx", "docker stats adx",
		"systemctl restart nginx", "systemctl edit nginx", "journalctl --vacuum-time=1d",
		"journalctl --rotate", "dmesg -C", "dmesg --read-clear", "ip addr flush", "ip route add default",
		"ss -K", "date -s now", "sort -o /tmp/file", "cat /etc/shadow", "tail /root/.ssh/id_rsa",
		"tail /opt/../etc/secret.log", "tail /tmp/*.log", "tail /opt/*/*.log",
		"tail /opt/app/*.pem", "grep -f /etc/shadow /var/log/app.log",
		"sudo -n dmesg", "curl http://localhost",
		"uptime | head | head | head | head | head | head | head | head",
	} {
		t.Run(cmd, func(t *testing.T) {
			if result, err := authorizedCommand(p, cmd); err == nil {
				t.Fatalf("unexpectedly allowed: %s", result)
			}
		})
	}
}

func TestReadonlyPolicyControls(t *testing.T) {
	p := readonlyPolicy()
	p.EnabledGroups = slices.DeleteFunc(p.EnabledGroups, func(g string) bool { return g == "text_filter" })
	if _, err := authorizedCommand(p, "ps aux | grep java"); err == nil {
		t.Fatal("disabled stage accepted")
	}
	if _, err := authorizedCommand(p, "ps aux"); err != nil {
		t.Fatal(err)
	}
	p = readonlyPolicy()
	p.AllowPipeline = false
	if _, err := authorizedCommand(p, "ps aux | head -20"); err == nil {
		t.Fatal("disabled pipeline accepted")
	}
	p = readonlyPolicy()
	p.AllowGlob = false
	if _, err := authorizedCommand(p, "tail /opt/app/*.log"); err == nil {
		t.Fatal("disabled glob accepted")
	}
	p = readonlyPolicy()
	p.AllowStderrMerge = false
	if _, err := authorizedCommand(p, "docker logs adx 2>&1"); err == nil {
		t.Fatal("disabled merge accepted")
	}
	p = readonlyPolicy()
	p.EnabledGroups = append(p.EnabledGroups, "sudo_dmesg")
	if _, err := authorizedCommand(p, "sudo -n /usr/bin/dmesg -T | grep -Ei 'sdc|blk|I/O error' | tail -200"); err != nil {
		t.Fatal(err)
	}
	for _, cmd := range []string{"sudo dmesg", "sudo -n dmesg -C", "sudo -n uptime", "sudo -n dmesg | docker ps", "uptime | sudo -n dmesg"} {
		if _, err := authorizedCommand(p, cmd); err == nil {
			t.Fatalf("unsafe sudo accepted: %s", cmd)
		}
	}
	p.EnabledGroups = nil
	if _, err := authorizedCommand(p, "uptime"); err == nil {
		t.Fatal("empty group set must deny all")
	}
}

func TestReadonlyPresetPersistence(t *testing.T) {
	s, vault, _ := testService(t)
	state, err := s.State()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Policies) != 3 || len(state.ReadonlyGroups) != 13 {
		t.Fatalf("unexpected initial policy/group count: %d/%d", len(state.Policies), len(state.ReadonlyGroups))
	}
	p, ok := policyFor(state.Policies, "ssh-readonly")
	if !ok || !p.Preset || p.Mode != "readonly" || len(p.EnabledGroups) != 11 || !p.AllowPipeline || !p.AllowGlob || !p.AllowStderrMerge {
		t.Fatalf("bad default: %+v", p)
	}
	// The system preset cannot be edited, overwritten, or deleted.
	p.EnabledGroups = []string{"process", "unknown"}
	if _, err = s.SavePolicy(p); err == nil || err.Error() != "PRESET_READONLY" {
		t.Fatalf("preset update: %v", err)
	}
	if _, err = s.DeletePolicy("ssh-readonly"); err == nil || err.Error() != "PRESET_READONLY" {
		t.Fatalf("preset delete: %v", err)
	}
	// Copy the preset into an independent custom policy.
	custom := Policy{
		Name: "ADX 运维", Type: "ssh", Mode: "readonly",
		EnabledGroups: []string{"process", "process"}, AllowPipeline: false,
		CustomCategories: []CustomCategory{
			{Name: "其他", Commands: []string{"curl", "agentcore"}},
			{Name: "Flink 管理命令", Commands: []string{"flink"}},
		},
	}
	state, err = s.SavePolicy(custom)
	if err != nil {
		t.Fatal(err)
	}
	var saved Policy
	for _, candidate := range state.Policies {
		if candidate.Name == custom.Name {
			saved = candidate
		}
	}
	if saved.ID == "" || saved.Preset || !slices.Equal(saved.EnabledGroups, []string{"process"}) || saved.AllowPipeline {
		t.Fatalf("custom policy not normalized: %+v", saved)
	}
	if len(saved.CustomCategories) != 2 || saved.CustomCategories[0].ID == "" || saved.CustomCategories[1].ID == "" || saved.CustomCategories[0].ID == saved.CustomCategories[1].ID {
		t.Fatalf("custom category ids: %+v", saved.CustomCategories)
	}
	if !slices.Equal(saved.CustomCategories[0].Commands, []string{"curl", "agentcore"}) || !slices.Equal(saved.CustomCategories[1].Commands, []string{"flink"}) {
		t.Fatalf("custom category commands: %+v", saved.CustomCategories)
	}
	reopened, err := New(s.storage, vault, s.path, s.environment)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(reopened.Close)
	state, err = reopened.State()
	if err != nil {
		t.Fatal(err)
	}
	reloaded, ok := policyFor(state.Policies, saved.ID)
	if !ok || len(reloaded.CustomCategories) != 2 || reloaded.CustomCategories[0].Name != "其他" || !slices.Equal(reloaded.CustomCategories[0].Commands, []string{"curl", "agentcore"}) || reloaded.CustomCategories[1].Name != "Flink 管理命令" {
		t.Fatalf("custom policy changed after reload: %+v", reloaded)
	}
	// Editing the custom policy leaves the preset and its bindings untouched.
	reloaded.CustomCategories = append(reloaded.CustomCategories, CustomCategory{Name: "Prometheus 命令", Commands: []string{"promtool"}})
	state, err = reopened.SavePolicy(reloaded)
	if err != nil {
		t.Fatal(err)
	}
	presetAfter, _ := policyFor(state.Policies, "ssh-readonly")
	if !presetAfter.Preset || len(presetAfter.EnabledGroups) != 11 || len(presetAfter.CustomCategories) != 0 || !presetAfter.AllowPipeline {
		t.Fatalf("preset changed after custom policy edit: %+v", presetAfter)
	}
	edited, _ := policyFor(state.Policies, saved.ID)
	if len(edited.CustomCategories) != 3 || edited.CustomCategories[0].ID != saved.CustomCategories[0].ID {
		t.Fatalf("custom policy edit not persisted: %+v", edited.CustomCategories)
	}
	// Copying again produces independent category identifiers.
	second := clonePolicy(edited)
	second.ID = ""
	second.Name = "ADX 运维 副本"
	state, err = reopened.SavePolicy(second)
	if err != nil {
		t.Fatal(err)
	}
	var copied Policy
	for _, candidate := range state.Policies {
		if candidate.Name == second.Name {
			copied = candidate
		}
	}
	if len(copied.CustomCategories) != 3 || copied.CustomCategories[0].ID == edited.CustomCategories[0].ID {
		t.Fatalf("copy did not create independent categories: %+v", copied.CustomCategories)
	}
	originalAfter, _ := policyFor(state.Policies, saved.ID)
	if originalAfter.Name != "ADX 运维" || len(originalAfter.CustomCategories) != 3 {
		t.Fatalf("original custom policy changed by copy: %+v", originalAfter)
	}
}

func TestLegacyModifiedPresetLoadsWithoutReset(t *testing.T) {
	s, vault, _ := testService(t)
	path := filepath.Join(t.TempDir(), "legacy-gateway.toml")
	raw := []byte(`version = 1
defaults_initialized = true

[[security_policies]]
id = "ssh-readonly"
name = "SSH read-only operations"
type = "ssh"
mode = "allowlist"
rules = ["uptime"]

[[security_policies]]
id = "sql-readonly"
name = "Database read-only"
type = "sql"
mode = "readonly"
rules = ["SELECT"]
`)
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	legacy, err := New(s.storage, vault, path, "dev")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(legacy.Close)
	state, err := legacy.State()
	if err != nil {
		t.Fatal(err)
	}
	p, ok := policyFor(state.Policies, "ssh-readonly")
	if !ok || !p.Preset || p.Name != "SSH Read-Only" || p.Mode != "allowlist" || !slices.Equal(p.Rules, []string{"uptime"}) || len(p.EnabledGroups) != 0 {
		t.Fatalf("legacy preset reset or widened: %+v", p)
	}
	if _, err := authorizedCommand(p, "df -h"); err == nil {
		t.Fatal("legacy preset unexpectedly widened")
	}
	if _, err := authorizedCommand(p, "uptime"); err != nil {
		t.Fatal(err)
	}
	sql, _ := policyFor(state.Policies, "sql-readonly")
	if sql.Name != "DB Read-Only" || len(sql.Rules) != 1 || sql.Rules[0] != "SELECT" {
		t.Fatalf("legacy SQL preset reset: %+v", sql)
	}
	if _, err := legacy.SavePolicy(p); err == nil || err.Error() != "PRESET_READONLY" {
		t.Fatalf("legacy preset save: %v", err)
	}
	// Existing stored policies are never cleared or reset on load.
	if len(state.Policies) != 2 {
		t.Fatalf("legacy policies changed on load: %d", len(state.Policies))
	}
}
