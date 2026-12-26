package gateway

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

// CustomCategory is a user-defined SSH command category owned by one policy.
// Commands are authorized by program name only and do not carry argument templates.
type CustomCategory struct {
	ID       string   `json:"id" toml:"id"`
	Name     string   `json:"name" toml:"name"`
	Commands []string `json:"commands" toml:"commands"`
}

var systemPolicyIDs = map[string]bool{
	"ssh-readonly":     true,
	"ssh-unrestricted": true,
	"sql-readonly":     true,
}

func isSystemPolicyID(id string) bool { return systemPolicyIDs[id] }

// presetPolicyName returns the fixed display name of a system preset.
func presetPolicyName(id string) string {
	switch id {
	case "ssh-readonly":
		return "SSH Read-Only"
	case "ssh-unrestricted":
		return "SSH Unrestricted"
	case "sql-readonly":
		return "DB Read-Only"
	}
	return ""
}

func markPolicyPreset(p Policy) Policy {
	p.Preset = isSystemPolicyID(p.ID)
	if name := presetPolicyName(p.ID); name != "" {
		p.Name = name
	}
	return p
}

// normalizePresetNames upgrades saved system preset names to their short
// canonical names without touching rules, bindings or custom policies.
func normalizePresetNames(policies []Policy) bool {
	changed := false
	for i := range policies {
		name := presetPolicyName(policies[i].ID)
		if name == "" || policies[i].Name == name {
			continue
		}
		policies[i].Name = name
		changed = true
	}
	return changed
}

func clonePolicy(p Policy) Policy {
	out := p
	out.Rules = slices.Clone(p.Rules)
	out.EnabledGroups = slices.Clone(p.EnabledGroups)
	if p.CustomCommands != nil {
		out.CustomCommands = make(map[string][]string, len(p.CustomCommands))
		for k, v := range p.CustomCommands {
			out.CustomCommands[k] = slices.Clone(v)
		}
	}
	if p.CustomCategories != nil {
		out.CustomCategories = make([]CustomCategory, len(p.CustomCategories))
		for i, c := range p.CustomCategories {
			out.CustomCategories[i] = CustomCategory{ID: c.ID, Name: c.Name, Commands: slices.Clone(c.Commands)}
		}
	}
	return out
}

type codedError struct {
	code   string
	detail string
}

func (e *codedError) Error() string  { return e.code }
func (e *codedError) Detail() string { return e.detail }

func newCodedError(code, detail string) error { return &codedError{code: code, detail: detail} }

var (
	commandNamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.+-]{0,127}$`)
	categoryIDPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	policyRefPattern   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

var highRiskCommands = map[string]bool{
	"sh": true, "bash": true, "dash": true, "zsh": true, "ksh": true, "fish": true, "csh": true, "tcsh": true, "ash": true, "busybox": true,
	"python": true, "python2": true, "python3": true, "pypy": true, "perl": true, "ruby": true, "node": true, "nodejs": true, "deno": true, "bun": true,
	"php": true, "lua": true, "luajit": true, "tclsh": true, "wish": true, "awk": true, "gawk": true, "mawk": true, "nawk": true, "sed": true,
	"find": true, "xargs": true, "env": true, "exec": true, "eval": true, "command": true, "source": true,
	"sudo": true, "su": true, "doas": true, "pkexec": true,
	"curl": true, "wget": true, "nc": true, "ncat": true, "netcat": true, "socat": true, "telnet": true, "ssh": true, "scp": true, "sftp": true,
	"rsync": true, "ftp": true, "tftp": true,
	"dd": true, "rm": true, "rmdir": true, "mv": true, "cp": true, "install": true, "chmod": true, "chown": true, "chgrp": true, "chattr": true,
	"truncate": true, "shred": true, "tee": true, "tar": true, "zip": true, "unzip": true, "gzip": true, "gunzip": true, "bzip2": true, "xz": true,
	"git": true, "openssl": true, "gpg": true,
	"crontab": true, "at": true, "batch": true, "systemctl": true, "service": true, "supervisorctl": true, "docker": true, "podman": true,
	"kubectl": true, "helm": true, "vi": true, "vim": true, "nano": true, "emacs": true, "ed": true, "less": true, "more": true, "man": true,
	"make": true, "cmake": true, "kill": true, "pkill": true, "killall": true, "reboot": true, "shutdown": true, "halt": true, "poweroff": true,
	"init": true, "passwd": true, "usermod": true, "useradd": true, "userdel": true, "groupadd": true, "visudo": true, "mount": true, "umount": true,
	"fdisk": true, "parted": true, "mkfs": true, "iptables": true, "nft": true, "firewall-cmd": true, "sysctl": true, "modprobe": true,
	"insmod": true, "rmmod": true, "setfacl": true, "chroot": true, "nsenter": true, "unshare": true, "script": true, "screen": true,
	"tmux": true, "nohup": true, "timeout": true, "watch": true, "parallel": true,
	"java": true, "gcc": true, "g++": true, "cc": true, "clang": true, "go": true, "cargo": true, "rustc": true,
}

var highRiskPrefixes = []string{"python", "perl", "ruby", "php", "lua"}

func isHighRiskCommand(name string) bool {
	base := strings.ToLower(strings.TrimSpace(name))
	if base == "" {
		return false
	}
	if highRiskCommands[base] {
		return true
	}
	for _, prefix := range highRiskPrefixes {
		if strings.HasPrefix(base, prefix) {
			return true
		}
	}
	return false
}

func normalizeCategoryCommands(raw []string) ([]string, error) {
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		name := strings.TrimSpace(item)
		if name == "" {
			continue
		}
		if !commandNamePattern.MatchString(name) {
			return nil, newCodedError("INVALID_COMMAND_NAME", fmt.Sprintf("invalid command name: %s", name))
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	if len(out) == 0 {
		return nil, newCodedError("EMPTY_CATEGORY", "a custom category requires at least one command name")
	}
	if len(out) > 200 {
		return nil, newCodedError("TOO_MANY_COMMANDS", "a custom category can contain at most 200 commands")
	}
	return out, nil
}

// normalizeCategories validates categories, trims blank lines, removes duplicate
// command names, and generates stable identifiers for new categories.
func normalizeCategories(cats []CustomCategory, regenerateIDs bool) ([]CustomCategory, error) {
	if len(cats) > 50 {
		return nil, newCodedError("TOO_MANY_CATEGORIES", "a policy can contain at most 50 custom categories")
	}
	seenNames := map[string]bool{}
	seenIDs := map[string]bool{}
	out := make([]CustomCategory, 0, len(cats))
	for _, c := range cats {
		name := strings.TrimSpace(c.Name)
		if name == "" || utf8.RuneCountInString(name) > 50 || len(name) > 100 {
			return nil, newCodedError("INVALID_CATEGORY_NAME", "category name must be 1-50 characters")
		}
		key := strings.ToLower(name)
		if seenNames[key] {
			return nil, newCodedError("DUPLICATE_CATEGORY_NAME", name)
		}
		seenNames[key] = true
		id := strings.TrimSpace(c.ID)
		if regenerateIDs || id == "" {
			id = uuid.NewString()
		} else {
			if !categoryIDPattern.MatchString(id) {
				return nil, newCodedError("INVALID_CATEGORY_ID", id)
			}
			if seenIDs[id] {
				return nil, newCodedError("DUPLICATE_CATEGORY_ID", id)
			}
		}
		seenIDs[id] = true
		commands, err := normalizeCategoryCommands(c.Commands)
		if err != nil {
			return nil, err
		}
		out = append(out, CustomCategory{ID: id, Name: name, Commands: commands})
	}
	return out, nil
}

// mergeCategoriesForUpdate keeps supplied identifiers tied to existing
// categories, rejects unknown identifiers, and lets normalizeCategories assign
// identifiers to newly added categories.
func mergeCategoriesForUpdate(existing []CustomCategory, input []CustomCategory) ([]CustomCategory, error) {
	known := map[string]bool{}
	for _, c := range existing {
		known[c.ID] = true
	}
	seen := map[string]bool{}
	out := make([]CustomCategory, 0, len(input))
	for _, c := range input {
		id := strings.TrimSpace(c.ID)
		if id != "" {
			if !known[id] {
				return nil, newCodedError("CATEGORY_NOT_FOUND", id)
			}
			if seen[id] {
				return nil, newCodedError("DUPLICATE_CATEGORY_ID", id)
			}
			seen[id] = true
		}
		out = append(out, CustomCategory{ID: id, Name: c.Name, Commands: slices.Clone(c.Commands)})
	}
	return out, nil
}

// normalizePolicy validates and canonicalizes a policy before persistence.
// System preset protection is enforced by callers before this function runs.
func normalizePolicy(input Policy, policies []Policy, creating bool) (Policy, error) {
	input.Name = strings.TrimSpace(input.Name)
	if input.Name == "" || len(input.Name) > 100 {
		return Policy{}, errors.New("policy name is required (max 100 bytes)")
	}
	for _, p := range policies {
		if p.ID != input.ID && strings.EqualFold(p.Name, input.Name) {
			return Policy{}, errors.New("policy name already exists")
		}
	}
	if input.Type == "ssh" {
		if input.Mode != "allowlist" && input.Mode != "unrestricted" && input.Mode != "readonly" {
			return Policy{}, errors.New("invalid SSH policy mode")
		}
		if input.Mode == "readonly" {
			for _, group := range input.EnabledGroups {
				if !validReadonlyGroup(group) {
					return Policy{}, errors.New("unknown read-only command group")
				}
			}
			groups := make([]string, 0, len(input.EnabledGroups))
			for _, group := range readonlyGroups {
				if slices.Contains(input.EnabledGroups, group.ID) {
					groups = append(groups, group.ID)
				}
			}
			input.EnabledGroups = groups
			if err := validateCustomCommands(input.CustomCommands); err != nil {
				return Policy{}, err
			}
			categories, err := normalizeCategories(input.CustomCategories, creating)
			if err != nil {
				return Policy{}, err
			}
			input.CustomCategories = categories
			input.Rules = nil
		} else {
			input.EnabledGroups = nil
			input.CustomCommands = nil
			input.CustomCategories = nil
			input.AllowPipeline = false
			input.AllowGlob = false
			input.AllowStderrMerge = false
			if input.Mode == "allowlist" {
				if len(input.Rules) == 0 {
					return Policy{}, errors.New("at least one command is required")
				}
				rules := slices.Clone(input.Rules)
				for _, rule := range rules {
					if _, err := parseLiteralCommand(rule); err != nil {
						return Policy{}, fmt.Errorf("invalid SSH rule: %w", err)
					}
				}
				input.Rules = rules
			} else {
				input.Rules = nil
			}
		}
	} else if input.Type == "sql" {
		input.CustomCommands = nil
		input.AllowPipeline = false
		input.AllowGlob = false
		input.AllowStderrMerge = false
		if input.Mode != "readonly" && input.Mode != "allowlist" {
			return Policy{}, errors.New("invalid SQL policy mode")
		}
		categories, err := normalizeCategories(input.CustomCategories, creating)
		if err != nil {
			return Policy{}, err
		}
		input.CustomCategories = categories
		if len(input.EnabledGroups) > 0 {
			for _, group := range input.EnabledGroups {
				if !validDBReadonlyGroup(group) {
					return Policy{}, errors.New("unknown read-only database group")
				}
			}
			groups := make([]string, 0, len(input.EnabledGroups))
			for _, group := range dbReadonlyGroups {
				if slices.Contains(input.EnabledGroups, group.ID) {
					groups = append(groups, group.ID)
				}
			}
			input.EnabledGroups = groups
			input.Rules = sqlRulesFromDBGroups(groups)
		} else if len(input.Rules) > 0 {
			rules := make([]string, len(input.Rules))
			for i, op := range input.Rules {
				op = strings.ToUpper(strings.TrimSpace(op))
				if !slices.Contains(sqlReadOperations, op) {
					return Policy{}, errors.New("unsupported or destructive SQL operation")
				}
				rules[i] = op
			}
			input.Rules = rules
			input.EnabledGroups = dbGroupsFromSQLRules(rules)
		} else if len(input.CustomCategories) == 0 {
			return Policy{}, errors.New("at least one database rule group or custom category is required")
		} else {
			input.EnabledGroups = nil
			input.Rules = nil
		}
	} else {
		return Policy{}, errors.New("invalid policy type")
	}
	input.Preset = false
	return input, nil
}

func policyHasCustomAuthorizations(p Policy) bool {
	for _, c := range p.CustomCategories {
		if len(c.Commands) > 0 {
			return true
		}
	}
	return false
}

func highRiskCommandsIn(commands []string) []string {
	var out []string
	for _, name := range commands {
		if isHighRiskCommand(name) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

func highRiskCommandsInPolicy(p Policy) []string {
	var out []string
	for _, c := range p.CustomCategories {
		for _, name := range c.Commands {
			if isHighRiskCommand(name) && !slices.Contains(out, name) {
				out = append(out, name)
			}
		}
	}
	return out
}
