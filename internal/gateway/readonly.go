package gateway

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// ReadonlyGroup is the shared capability catalog for UI and MCP discovery.
// Command descriptions are not authorization rules: validation below is authoritative.
type ReadonlyGroup struct {
	ID       string `json:"id"`
	Commands string `json:"commands"`
}

var readonlyGroups = []ReadonlyGroup{
	{"system", "hostname, whoami, date, uptime, uname, id"},
	{"cpu_memory", "free, top, vmstat, mpstat, lscpu"},
	{"disk", "df, du, lsblk, iostat"},
	{"process", "ps, pgrep, pidstat"},
	{"network", "ip addr/route/link, ss, netstat"},
	{"filesystem", "ls, stat, file, cat, head, tail, find"},
	{"text_filter", "grep, egrep, fgrep, wc, sort, uniq, cut"},
	{"compressed_logs", "zcat, zgrep"},
	{"system_logs", "journalctl, dmesg"},
	{"systemd", "systemctl status/is-active/is-enabled/list-units"},
	{"docker", "docker ps/logs/stats/inspect/images"},
	{"kubernetes", "kubectl get/describe/logs/top/rollout/cluster-info/version"},
	{"sudo_dmesg", "sudo -n dmesg"},
}

func defaultReadonlyGroups() []string {
	out := make([]string, 0, len(readonlyGroups)-2)
	for _, group := range readonlyGroups {
		if group.ID != "sudo_dmesg" && group.ID != "kubernetes" {
			out = append(out, group.ID)
		}
	}
	return out
}

func validReadonlyGroup(id string) bool {
	return slices.ContainsFunc(readonlyGroups, func(g ReadonlyGroup) bool { return g.ID == id })
}

type readArg struct {
	value string
	glob  bool
}

var (
	errReadonly = errors.New("command or parameters are outside the read-only policy")
	safeGlob    = regexp.MustCompile(`^/(?:[A-Za-z0-9_.-]+/)+[A-Za-z0-9_.-]*\*[A-Za-z0-9_.-]*\.log(?:\.[0-9]+)?(?:\.gz)?$`)
	safeName    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.:@-]{0,255}$`)
	safeLogName = regexp.MustCompile(`(?i)\.log(?:\.[0-9]+)?(?:\.gz)?$`)
)

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func literalReadWord(word *syntax.Word, allowGlob bool) (readArg, error) {
	var out readArg
	var b strings.Builder
	for _, part := range word.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			if strings.ContainsAny(p.Value, "\\?[]~{}") {
				return out, errReadonly
			}
			if strings.Contains(p.Value, "*") {
				out.glob = true
			}
			b.WriteString(p.Value)
		case *syntax.SglQuoted:
			if p.Dollar {
				return out, errReadonly
			}
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			if p.Dollar {
				return out, errReadonly
			}
			for _, inner := range p.Parts {
				lit, ok := inner.(*syntax.Lit)
				if !ok || strings.Contains(lit.Value, "\\") {
					return out, errReadonly
				}
				b.WriteString(lit.Value)
			}
		default:
			return out, errReadonly
		}
	}
	out.value = b.String()
	if out.glob && (!allowGlob || len(word.Parts) != 1 || !safeGlob.MatchString(out.value)) {
		return out, errReadonly
	}
	return out, nil
}

// Every option is explicitly accepted, including its argument arity.
// No negative-only lists, option abbreviations or arbitrary short-option clusters.
func scanReadArgs(args []readArg, flags string, options map[string]func(readArg) bool, operand func(readArg) bool, maxOperands int) bool {
	known := strings.Fields(flags)
	n := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.HasPrefix(a.value, "-") {
			if a.glob {
				return false
			}
			if slices.Contains(known, a.value) {
				continue
			}
			key, value, joined := strings.Cut(a.value, "=")
			if validate, ok := options[key]; ok && (!joined || strings.HasPrefix(key, "--")) {
				if joined {
					if !validate(readArg{value: value}) {
						return false
					}
				} else {
					i++
					if i >= len(args) || !validate(args[i]) {
						return false
					}
				}
				continue
			}
			return false
		}
		n++
		if operand == nil || !operand(a) || (maxOperands >= 0 && n > maxOperands) {
			return false
		}
	}
	return true
}

func numberArg(a readArg) bool {
	if a.glob || a.value == "" || len(a.value) > 7 || strings.Trim(a.value, "0123456789") != "" {
		return false
	}
	n, e := strconv.Atoi(a.value)
	return e == nil && n <= 1000000
}
func nameArg(a readArg) bool { return !a.glob && safeName.MatchString(a.value) }
func plainArg(a readArg) bool {
	return !a.glob && len(a.value) <= 2048 && !strings.ContainsAny(a.value, "\r\n\x00")
}
func nonOption(a readArg) bool {
	return plainArg(a) && a.value != "" && !strings.HasPrefix(a.value, "-")
}
func noArgs(a []readArg) bool { return len(a) == 0 }
func oneOf(values ...string) func(readArg) bool {
	return func(a readArg) bool { return !a.glob && slices.Contains(values, a.value) }
}

func cleanAbsolute(a readArg) bool {
	if !strings.HasPrefix(a.value, "/") {
		return false
	}
	for _, part := range strings.Split(a.value, "/") {
		if part == ".." || part == "." {
			return false
		}
	}
	return true
}
func under(p, root string) bool { return p == root || strings.HasPrefix(p, root+"/") }
func diagnosticPath(a readArg) bool {
	if a.glob || !cleanAbsolute(a) {
		return false
	}
	p := path.Clean(a.value)
	for _, root := range []string{"/var/log", "/opt", "/srv", "/tmp", "/var/lib", "/etc", "/proc", "/sys", "/run", "/dev", "/home", "/root"} {
		if under(p, root) {
			return true
		}
	}
	return p == "/"
}

// File contents are deliberately narrower than directory/metadata inspection.
// This is a lexical guard, not a remote filesystem sandbox (symlinks and OS
// permissions remain the responsibility of the target account).
func logFile(a readArg) bool {
	if !cleanAbsolute(a) {
		return false
	}
	p := path.Clean(a.value)
	if !a.glob && slices.Contains([]string{"/etc/hostname", "/etc/os-release", "/proc/meminfo", "/proc/cpuinfo", "/proc/loadavg", "/proc/uptime"}, p) {
		return true
	}
	if !(under(p, "/var/log") || under(p, "/opt") || under(p, "/srv")) {
		return false
	}
	for _, part := range strings.Split(strings.ToLower(p), "/") {
		if strings.HasPrefix(part, ".") || strings.Contains(part, "secret") || strings.Contains(part, "credential") || strings.Contains(part, "private") || strings.Contains(part, "token") {
			return false
		}
	}
	return safeLogName.MatchString(p) || (!a.glob && slices.Contains([]string{"/var/log/messages", "/var/log/syslog", "/var/log/kern.log", "/var/log/dmesg"}, p))
}

func flagsOnly(args []readArg, flags string) bool { return scanReadArgs(args, flags, nil, nil, 0) }

func filterArgs(args []readArg, grep bool) bool {
	// First non-option is a literal pattern, subsequent operands are log files.
	// -e/--regexp is intentionally not needed: a pattern starting with '-' is
	// denied rather than relying on ambiguous option parsing.
	n := 0
	if grep {
		flags := "-i -v -n -c -l -L -H -h -w -x -E -F -G -q -s -Ei -iE -En -in -ni -Ev -iv -Fi -A -B -C"
		flags = strings.TrimSuffix(flags, " -A -B -C")
		ok := scanReadArgs(args, flags, map[string]func(readArg) bool{"-A": numberArg, "-B": numberArg, "-C": numberArg, "-m": numberArg, "--max-count": numberArg}, func(a readArg) bool {
			n++
			if n == 1 {
				return plainArg(a)
			}
			return logFile(a)
		}, -1)
		return ok && n >= 1
	}
	return false
}

func headTailArgs(args []readArg) bool {
	for i, a := range args {
		if !a.glob && strings.HasPrefix(a.value, "-") && numberArg(readArg{value: strings.TrimPrefix(a.value, "-")}) {
			args = slices.Clone(args)
			args[i].value = "-n"
			args = slices.Insert(args, i+1, readArg{value: a.value[1:]})
			break
		}
	}
	return scanReadArgs(args, "-q -v --quiet --silent --verbose", map[string]func(readArg) bool{"-n": numberArg, "--lines": numberArg, "-c": numberArg, "--bytes": numberArg}, logFile, -1)
}

func findArgs(args []readArg) bool {
	if len(args) == 0 || !diagnosticPath(args[0]) || !(under(args[0].value, "/opt") || under(args[0].value, "/srv") || under(args[0].value, "/var/log") || under(args[0].value, "/tmp")) {
		return false
	}
	for i := 1; i < len(args); i++ {
		a := args[i]
		if a.glob {
			return false
		}
		switch a.value {
		case "-print":
			continue
		case "-name", "-iname", "-type", "-mtime", "-mmin", "-maxdepth", "-mindepth", "-newer":
			i++
			if i >= len(args) {
				return false
			}
			v := args[i]
			switch a.value {
			case "-name", "-iname":
				if !nonOption(v) || strings.Contains(v.value, "/") {
					return false
				}
			case "-type":
				if !oneOf("f", "d", "l")(v) {
					return false
				}
			case "-newer":
				if !diagnosticPath(v) {
					return false
				}
			default:
				v.value = strings.TrimPrefix(strings.TrimPrefix(v.value, "+"), "-")
				if !numberArg(v) {
					return false
				}
			}
		default:
			return false
		}
	}
	return true
}

func readCommandGroup(cmd string, args []readArg) (string, bool) {
	noOpt := func(flags string) bool { return flagsOnly(args, flags) }
	pathOpt := func(flags string) bool { return scanReadArgs(args, flags, nil, diagnosticPath, -1) }
	nums := func(flags string, max int) bool { return scanReadArgs(args, flags, nil, numberArg, max) }
	names := func(flags string, max int) bool { return scanReadArgs(args, flags, nil, nameArg, max) }
	switch cmd {
	case "hostname":
		return "system", noOpt("-s -f -I -i --short --fqdn --all-ip-addresses")
	case "whoami", "uptime":
		return "system", noArgs(args)
	case "date":
		return "system", scanReadArgs(args, "-u --utc --iso-8601 -I", nil, func(a readArg) bool { return plainArg(a) && strings.HasPrefix(a.value, "+") }, 1)
	case "uname":
		return "system", noOpt("-a -s -n -r -v -m -p -i -o")
	case "id":
		return "system", noOpt("-u -g -G -n")
	case "free":
		return "cpu_memory", noOpt("-h -m -g -k -b -w -t --human --mega")
	case "top":
		return "cpu_memory", len(args) == 1 && args[0].value == "-bn1" || len(args) == 3 && args[0].value == "-b" && args[1].value == "-n" && numberArg(args[2]) && args[2].value == "1"
	case "vmstat":
		return "cpu_memory", nums("-s -d -w", 2)
	case "mpstat":
		return "cpu_memory", scanReadArgs(args, "", map[string]func(readArg) bool{"-P": func(a readArg) bool { return oneOf("ALL")(a) || numberArg(a) }}, numberArg, 2)
	case "lscpu":
		return "cpu_memory", noOpt("-J --json")
	case "df":
		return "disk", pathOpt("-h -H -i -T -k -m -Th -hT --human-readable --inodes")
	case "du":
		return "disk", scanReadArgs(args, "-h -s -sh -hs -a -ah -xh -x", map[string]func(readArg) bool{"--max-depth": numberArg, "-d": numberArg}, diagnosticPath, -1)
	case "lsblk":
		return "disk", noOpt("-a -f -J -p -d")
	case "iostat":
		return "disk", nums("-x -d -c -h -m -k", 2)
	case "ps":
		return "process", scanReadArgs(args, "-e -f -ef -aux -A -a -x -u", map[string]func(readArg) bool{"-p": numberArg, "-o": oneOf("pid,ppid,comm,%cpu,%mem", "pid,comm", "pid,ppid,cmd", "pid,ppid,cmd,%cpu,%mem")}, oneOf("aux", "ax", "auxf"), 1) && !slices.ContainsFunc(args, func(a readArg) bool { return a.value == "-u" })
	case "pgrep":
		return "process", scanReadArgs(args, "-a -l -f -x -i -c -af -fa -fl -lf", nil, nonOption, 1)
	case "pidstat":
		return "process", scanReadArgs(args, "-u -r -d -w", map[string]func(readArg) bool{"-p": func(a readArg) bool { return numberArg(a) || oneOf("ALL")(a) }}, numberArg, 2)
	case "ip":
		i := 0
		for i < len(args) && oneOf("-4", "-6", "-br", "-s")(args[i]) {
			i++
		}
		if i >= len(args) || !oneOf("addr", "address", "route", "link")(args[i]) {
			return "network", false
		}
		i++
		return "network", i == len(args) || i+1 == len(args) && oneOf("show", "list")(args[i])
	case "ss":
		return "network", noOpt("-l -n -t -u -p -a -s -ln -lnt -lntp -lnu -tunap -tuna -ant -nt -ntp -an")
	case "netstat":
		return "network", noOpt("-a -n -t -u -l -p -r -i -s -an -rn -lntp -tulnp -ntlp")
	case "ls":
		return "filesystem", pathOpt("-l -a -h -la -al -lh -lah -lha -alh -R -d -ld -1 -t -lt --color=never")
	case "stat", "file":
		return "filesystem", len(args) > 0 && pathOpt("")
	case "cat":
		return "filesystem", scanReadArgs(args, "-n -b -s", nil, logFile, -1)
	case "head", "tail":
		return "filesystem", headTailArgs(args)
	case "find":
		return "filesystem", findArgs(args)
	case "grep", "egrep", "fgrep":
		return "text_filter", filterArgs(args, true)
	case "wc":
		return "text_filter", scanReadArgs(args, "-l -w -c -m -L", nil, logFile, -1)
	case "sort":
		return "text_filter", scanReadArgs(args, "-n -r -u -h -nr -rn", nil, logFile, -1)
	case "uniq":
		return "text_filter", flagsOnly(args, "-c -d -u -i")
	case "cut":
		return "text_filter", scanReadArgs(args, "-s", map[string]func(readArg) bool{"-d": func(a readArg) bool { return plainArg(a) && len([]rune(a.value)) == 1 }, "-f": numberArg, "-c": numberArg}, logFile, -1)
	case "zcat":
		return "compressed_logs", len(args) > 0 && scanReadArgs(args, "", nil, logFile, -1)
	case "zgrep":
		return "compressed_logs", filterArgs(args, true)
	case "journalctl":
		return "system_logs", scanReadArgs(args, "--no-pager -k -b -r -x -q --utc", map[string]func(readArg) bool{"-u": nameArg, "--unit": nameArg, "--since": nonOption, "--until": nonOption, "-n": numberArg, "--lines": numberArg, "-p": oneOf("emerg", "alert", "crit", "err", "warning", "notice", "info", "debug", "0", "1", "2", "3", "4", "5", "6", "7"), "-o": oneOf("short", "short-iso", "short-precise", "cat", "json", "json-pretty")}, nil, 0)
	case "dmesg":
		return "system_logs", noOpt("-T --ctime -x --decode --color=never")
	case "systemctl":
		if len(args) == 0 {
			return "systemd", false
		}
		sub := args[0].value
		if !oneOf("status", "is-active", "is-enabled", "list-units", "list-unit-files")(args[0]) {
			return "systemd", false
		}
		args = args[1:]
		if sub == "list-units" || sub == "list-unit-files" {
			return "systemd", scanReadArgs(args, "--no-pager --no-legend --all -a", map[string]func(readArg) bool{"--type": oneOf("service", "socket", "timer", "mount", "target"), "--state": oneOf("active", "inactive", "failed", "running", "loaded", "enabled", "disabled")}, nil, 0)
		}
		return "systemd", scanReadArgs(args, "--no-pager --no-legend --full -l", nil, nameArg, 16)
	case "docker":
		if len(args) == 0 {
			return "docker", false
		}
		sub := args[0].value
		args = args[1:]
		switch sub {
		case "ps":
			return "docker", flagsOnly(args, "-a --all -q --quiet --no-trunc")
		case "images":
			return "docker", flagsOnly(args, "-a --all -q --quiet --no-trunc")
		case "stats":
			return "docker", slices.ContainsFunc(args, func(a readArg) bool { return a.value == "--no-stream" }) && names("--no-stream --no-trunc --all -a", 16)
		case "inspect":
			return "docker", len(args) > 0 && names("", 16)
		case "logs":
			n := 0
			ok := scanReadArgs(args, "-t --timestamps --details", map[string]func(readArg) bool{"--tail": numberArg, "-n": numberArg, "--since": nonOption, "--until": nonOption}, func(a readArg) bool { n++; return nameArg(a) }, 1)
			return "docker", ok && n == 1
		}
	case "kubectl":
		return "kubernetes", validateKubectlReadonly(args)
	case "sudo":
		if len(args) < 2 || !oneOf("-n")(args[0]) || !oneOf("dmesg", "/usr/bin/dmesg", "/bin/dmesg")(args[1]) {
			return "sudo_dmesg", false
		}
		return "sudo_dmesg", flagsOnly(args[2:], "-T --ctime")
	}
	return "", false
}

var (
	k8sSafeNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,252}$`)
	k8sSafeResources   = map[string]bool{
		"pod": true, "pods": true, "po": true,
		"deployment": true, "deployments": true, "deploy": true,
		"statefulset": true, "statefulsets": true, "sts": true,
		"daemonset": true, "daemonsets": true, "ds": true,
		"replicaset": true, "replicasets": true, "rs": true,
		"service": true, "services": true, "svc": true,
		"ingress": true, "ingresses": true, "ing": true,
		"endpoints": true, "ep": true,
		"node": true, "nodes": true, "no": true,
		"namespace": true, "namespaces": true, "ns": true,
		"event": true, "events": true, "ev": true,
		"job": true, "jobs": true,
		"cronjob": true, "cronjobs": true, "cj": true,
		"horizontalpodautoscaler": true, "horizontalpodautoscalers": true, "hpa": true,
		"persistentvolumeclaim": true, "persistentvolumeclaims": true, "pvc": true,
		"persistentvolume": true, "persistentvolumes": true, "pv": true,
		"storageclass": true, "storageclasses": true, "sc": true,
		"ingressclass": true, "ingressclasses": true,
		"poddisruptionbudget": true, "poddisruptionbudgets": true, "pdb": true,
		"networkpolicy": true, "networkpolicies": true, "netpol": true,
		"all": true,
	}
	k8sLogWorkloads = map[string]bool{
		"pod": true, "pods": true, "po": true,
		"deployment": true, "deployments": true, "deploy": true,
		"statefulset": true, "statefulsets": true, "sts": true,
		"daemonset": true, "daemonsets": true, "ds": true,
		"replicaset": true, "replicasets": true, "rs": true,
		"job": true, "jobs": true,
		"service": true, "services": true, "svc": true,
	}
	k8sRolloutWorkloads = map[string]bool{
		"deployment": true, "deployments": true, "deploy": true,
		"statefulset": true, "statefulsets": true, "sts": true,
		"daemonset": true, "daemonsets": true, "ds": true,
	}
)

func k8sNameArg(a readArg) bool {
	return !a.glob && k8sSafeNamePattern.MatchString(a.value)
}

func k8sSafeResourceType(raw string) bool {
	return k8sSafeResources[strings.ToLower(strings.TrimSpace(raw))]
}

func k8sSafeResourceSpec(a readArg) bool {
	if a.glob || a.value == "" {
		return false
	}
	if left, right, hasSlash := strings.Cut(a.value, "/"); hasSlash {
		return k8sSafeResourceType(left) && k8sNameArg(readArg{value: right})
	}
	parts := strings.Split(a.value, ",")
	if len(parts) == 0 || len(parts) > 8 {
		return false
	}
	for _, p := range parts {
		if !k8sSafeResourceType(p) {
			return false
		}
	}
	return true
}

func k8sSafeLogTarget(a readArg) bool {
	if a.glob || a.value == "" {
		return false
	}
	if left, right, hasSlash := strings.Cut(a.value, "/"); hasSlash {
		return k8sLogWorkloads[strings.ToLower(strings.TrimSpace(left))] && k8sNameArg(readArg{value: right})
	}
	return k8sNameArg(a)
}

func validateKubectlReadonly(args []readArg) bool {
	if len(args) == 0 {
		return false
	}
	// Accept safe namespace/context options placed before the subcommand.
	i := 0
	for i < len(args) && strings.HasPrefix(args[i].value, "-") {
		a := args[i]
		if a.glob {
			return false
		}
		if a.value == "-A" || a.value == "--all-namespaces" {
			i++
			continue
		}
		key, val, joined := strings.Cut(a.value, "=")
		var validator func(readArg) bool
		switch key {
		case "-n", "--namespace", "--context":
			validator = k8sNameArg
		case "--request-timeout":
			validator = nonOption
		default:
			return false
		}
		if joined {
			if !strings.HasPrefix(key, "--") || !validator(readArg{value: val}) {
				return false
			}
			i++
		} else {
			if i+1 >= len(args) || !validator(args[i+1]) {
				return false
			}
			i += 2
		}
	}
	if i >= len(args) {
		return false
	}
	sub := args[i].value
	rest := args[i+1:]
	switch sub {
	case "get":
		var operands []readArg
		ok := scanReadArgs(rest, "-A --all-namespaces --show-labels --no-headers --show-kind --show-managed-fields=false",
			map[string]func(readArg) bool{
				"-n":                k8sNameArg,
				"--namespace":       k8sNameArg,
				"--context":         k8sNameArg,
				"--request-timeout": nonOption,
				"-l":                nonOption,
				"--selector":        nonOption,
				"--field-selector":  nonOption,
				"--sort-by":         nonOption,
				"-o":                oneOf("wide", "name", "json", "yaml"),
				"--output":          oneOf("wide", "name", "json", "yaml"),
			},
			func(a readArg) bool {
				operands = append(operands, a)
				return true
			}, 17)
		if !ok || len(operands) == 0 {
			return false
		}
		if !k8sSafeResourceSpec(operands[0]) {
			return false
		}
		firstHasSlash := strings.Contains(operands[0].value, "/")
		for _, op := range operands[1:] {
			if firstHasSlash {
				if !k8sSafeResourceSpec(op) {
					return false
				}
			} else if !k8sNameArg(op) {
				return false
			}
		}
		return true
	case "describe":
		var operands []readArg
		ok := scanReadArgs(rest, "-A --all-namespaces --show-events --show-events=true --show-events=false",
			map[string]func(readArg) bool{
				"-n":                k8sNameArg,
				"--namespace":       k8sNameArg,
				"--context":         k8sNameArg,
				"--request-timeout": nonOption,
				"-l":                nonOption,
				"--selector":        nonOption,
			},
			func(a readArg) bool {
				operands = append(operands, a)
				return true
			}, 17)
		if !ok || len(operands) == 0 {
			return false
		}
		if !k8sSafeResourceSpec(operands[0]) {
			return false
		}
		firstHasSlash := strings.Contains(operands[0].value, "/")
		for _, op := range operands[1:] {
			if firstHasSlash {
				if !k8sSafeResourceSpec(op) {
					return false
				}
			} else if !k8sNameArg(op) {
				return false
			}
		}
		return true
	case "logs":
		hasSelector := false
		var operands []readArg
		ok := scanReadArgs(rest, "-p --previous --timestamps --all-containers --prefix --ignore-errors",
			map[string]func(readArg) bool{
				"-n":                 k8sNameArg,
				"--namespace":        k8sNameArg,
				"--context":          k8sNameArg,
				"--request-timeout":  nonOption,
				"-c":                 k8sNameArg,
				"--container":        k8sNameArg,
				"-l":                 func(a readArg) bool { hasSelector = true; return nonOption(a) },
				"--selector":         func(a readArg) bool { hasSelector = true; return nonOption(a) },
				"--tail":             numberArg,
				"--since":            nonOption,
				"--since-time":       nonOption,
				"--limit-bytes":      numberArg,
				"--max-log-requests": numberArg,
			},
			func(a readArg) bool {
				operands = append(operands, a)
				return true
			}, 2)
		if !ok {
			return false
		}
		if hasSelector {
			return len(operands) == 0
		}
		if len(operands) == 0 || !k8sSafeLogTarget(operands[0]) {
			return false
		}
		if len(operands) == 2 && !k8sNameArg(operands[1]) {
			return false
		}
		return true
	case "top":
		var operands []readArg
		ok := scanReadArgs(rest, "-A --all-namespaces --containers --no-headers --sum --use-protocol-buffers",
			map[string]func(readArg) bool{
				"-n":                k8sNameArg,
				"--namespace":       k8sNameArg,
				"--context":         k8sNameArg,
				"--request-timeout": nonOption,
				"-l":                nonOption,
				"--selector":        nonOption,
				"--sort-by":         oneOf("cpu", "memory"),
			},
			func(a readArg) bool {
				operands = append(operands, a)
				return true
			}, 2)
		if !ok || len(operands) == 0 {
			return false
		}
		if !oneOf("node", "nodes", "no", "pod", "pods", "po")(operands[0]) {
			return false
		}
		if len(operands) == 2 && !k8sNameArg(operands[1]) {
			return false
		}
		return true
	case "rollout":
		if len(rest) < 2 || !oneOf("status", "history")(rest[0]) {
			return false
		}
		var operands []readArg
		ok := scanReadArgs(rest[1:], "--watch=false",
			map[string]func(readArg) bool{
				"-n":                k8sNameArg,
				"--namespace":       k8sNameArg,
				"--context":         k8sNameArg,
				"--request-timeout": nonOption,
				"--revision":        numberArg,
			},
			func(a readArg) bool {
				operands = append(operands, a)
				return true
			}, 2)
		if !ok || len(operands) == 0 {
			return false
		}
		if len(operands) == 1 {
			left, right, hasSlash := strings.Cut(operands[0].value, "/")
			return hasSlash && k8sRolloutWorkloads[strings.ToLower(left)] && k8sNameArg(readArg{value: right})
		}
		return k8sRolloutWorkloads[strings.ToLower(operands[0].value)] && k8sNameArg(operands[1])
	case "cluster-info":
		return scanReadArgs(rest, "", map[string]func(readArg) bool{
			"--context":         k8sNameArg,
			"--request-timeout": nonOption,
		}, nil, 0)
	case "version":
		return scanReadArgs(rest, "--client --short", map[string]func(readArg) bool{
			"-o":                oneOf("json", "yaml"),
			"--output":          oneOf("json", "yaml"),
			"--context":         k8sNameArg,
			"--request-timeout": nonOption,
		}, nil, 0)
	case "api-resources":
		return scanReadArgs(rest, "--namespaced --namespaced=true --namespaced=false --no-headers --cached", map[string]func(readArg) bool{
			"-o":                oneOf("wide", "name"),
			"--output":          oneOf("wide", "name"),
			"--api-group":       nonOption,
			"--context":         k8sNameArg,
			"--request-timeout": nonOption,
		}, nil, 0)
	case "config":
		if len(rest) == 0 {
			return false
		}
		if rest[0].value == "current-context" {
			return len(rest) == 1
		}
		if rest[0].value == "get-contexts" {
			return scanReadArgs(rest[1:], "--no-headers", map[string]func(readArg) bool{
				"-o":       oneOf("name"),
				"--output": oneOf("name"),
			}, k8sNameArg, 1)
		}
		return false
	}
	return false
}

// Additional commands are opt-in exact matches, with a compiled parameter guard.
func extraCommandGroup(cmd string, args []readArg) (string, bool) {
	switch cmd {
	case "supervisorctl":
		return "systemd", len(args) >= 1 && len(args) <= 2 && args[0].value == "status" && (len(args) == 1 || nameArg(args[1]))
	case "nproc", "sensors":
		return "cpu_memory", len(args) == 0
	case "lsmod":
		return "system", len(args) == 0
	case "w", "who":
		return "system", len(args) == 0
	}
	return "", false
}

func validateCustomCommands(custom map[string][]string) error {
	for group, rules := range custom {
		if !validReadonlyGroup(group) || len(rules) > 50 {
			return errors.New("invalid custom command group or too many commands")
		}
		for _, rule := range rules {
			argv, err := parseLiteralCommand(rule)
			if err != nil || len(argv) == 0 {
				return fmt.Errorf("invalid custom command: %s", rule)
			}
			args := make([]readArg, 0, len(argv)-1)
			for _, v := range argv[1:] {
				args = append(args, readArg{value: v})
			}
			actual, ok := extraCommandGroup(argv[0], args)
			if !ok || actual != group {
				return fmt.Errorf("custom command has no compatible read-only validator: %s", argv[0])
			}
		}
	}
	return nil
}

func customAllowed(policy Policy, group, cmd string, args []readArg) bool {
	values := []string{cmd}
	for _, arg := range args {
		if arg.glob {
			return false
		}
		values = append(values, arg.value)
	}
	for _, rule := range policy.CustomCommands[group] {
		argv, err := parseLiteralCommand(rule)
		if err == nil && slices.Equal(argv, values) {
			return true
		}
	}
	return false
}

func customCategoryForCommand(policy Policy, cmd string) (CustomCategory, bool) {
	for _, category := range policy.CustomCategories {
		if slices.Contains(category.Commands, cmd) {
			return category, true
		}
	}
	return CustomCategory{}, false
}

// authorizeReadonlyStage applies custom command-name authorization first
// (explicit custom authorization wins for the same command name), then the
// compiled read-only validators and their enabled command groups.
func authorizeReadonlyStage(policy Policy, cmd string, args []readArg) (CommandSource, CommandRisk, string, string, string, bool) {
	if category, ok := customCategoryForCommand(policy, cmd); ok {
		return CommandSource{Type: "custom", CategoryID: category.ID, CategoryName: category.Name, Command: cmd},
			customCommandRisk(cmd),
			"any literal arguments accepted without parameter validation; shell variables, command substitution, disallowed globs and redirects are still rejected",
			"", "", true
	}
	group, ok := readCommandGroup(cmd, args)
	if group == "" {
		if extraGroup, extraOK := extraCommandGroup(cmd, args); extraGroup != "" {
			group = extraGroup
			ok = extraOK && customAllowed(policy, group, cmd, args)
		}
	}
	if group == "" {
		return CommandSource{}, CommandRisk{}, "", "COMMAND_NOT_AUTHORIZED", "command is not authorized by this policy", false
	}
	source := CommandSource{Type: "preset", GroupID: group, Command: cmd}
	if !ok {
		return source, CommandRisk{}, "", "PARAMETERS_NOT_ALLOWED", fmt.Sprintf("parameters for %s are outside the read-only policy", cmd), false
	}
	if !slices.Contains(policy.EnabledGroups, group) {
		return source, CommandRisk{}, "", "GROUP_DISABLED", fmt.Sprintf("command group %s is disabled in this policy", group), false
	}
	return source, CommandRisk{Level: "readonly", HighRisk: false, Message: "Validated by compiled read-only rules."},
		"validated by compiled read-only rules (options and operands are checked)", "", "", true
}

func evaluateReadonlyCommand(policy Policy, command string) CommandDecision {
	d := baseDecision(policy)
	if strings.ContainsAny(command, "\r\n\x00") || len(command) > 8192 {
		return denyDecision(d, "INVALID_COMMAND", "command contains unsupported characters or is too long")
	}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangPOSIX)).Parse(strings.NewReader(command), "")
	if err != nil || len(file.Stmts) != 1 {
		return denyDecision(d, "INVALID_COMMAND", "command must be a single literal shell command")
	}
	var stages []string
	var decisions []CommandStageDecision
	var sudoPresetStage bool
	var failCode, failReason string
	denyStage := func(cmd string, source *CommandSource, code, reason string) bool {
		decisions = append(decisions, CommandStageDecision{Command: cmd, Allowed: false, Source: source, Code: code, Reason: reason, Risk: CommandRisk{Level: "none"}})
		failCode, failReason = code, reason
		return false
	}
	var walk func(*syntax.Stmt) bool
	walk = func(stmt *syntax.Stmt) bool {
		if stmt.Negated || stmt.Background || stmt.Coprocess || stmt.Disown || stmt.Semicolon.IsValid() {
			return denyStage("", nil, "INVALID_COMMAND", "shell operators and background jobs are not allowed")
		}
		if pipe, ok := stmt.Cmd.(*syntax.BinaryCmd); ok {
			if pipe.Op != syntax.Pipe {
				return denyStage("", nil, "INVALID_COMMAND", "shell operators other than pipes are not allowed")
			}
			if !policy.AllowPipeline || len(stmt.Redirs) != 0 {
				return denyStage("", nil, "PIPELINE_NOT_ALLOWED", "pipelines are not allowed by this policy")
			}
			if !walk(pipe.X) {
				return false
			}
			return walk(pipe.Y)
		}
		if len(stages) >= 8 {
			return denyStage("", nil, "TOO_MANY_STAGES", "command has too many pipeline stages")
		}
		call, ok := stmt.Cmd.(*syntax.CallExpr)
		if !ok || len(call.Assigns) != 0 || len(call.Args) == 0 {
			return denyStage("", nil, "INVALID_COMMAND", "only direct commands with literal arguments are allowed")
		}
		words := make([]readArg, 0, len(call.Args))
		for _, word := range call.Args {
			a, err := literalReadWord(word, policy.AllowGlob)
			if err != nil {
				return denyStage("", nil, "INVALID_ARGUMENT", "arguments contain shell variables, command substitution, or disallowed glob patterns")
			}
			words = append(words, a)
		}
		cmd := words[0].value
		if words[0].glob {
			return denyStage("", nil, "INVALID_COMMAND", "command name cannot be a glob")
		}
		if strings.Contains(cmd, "/") {
			if !slices.Contains([]string{"/bin", "/usr/bin", "/sbin", "/usr/sbin"}, path.Dir(cmd)) {
				return denyStage(cmd, nil, "COMMAND_PATH_NOT_ALLOWED", "command path is not allowed")
			}
			cmd = path.Base(cmd)
		}
		source, risk, parameters, code, reason, allowed := authorizeReadonlyStage(policy, cmd, words[1:])
		if !allowed {
			return denyStage(cmd, &source, code, reason)
		}
		if sudoPresetStage && !slices.Contains([]string{"grep", "egrep", "fgrep", "head", "tail"}, cmd) {
			return denyStage(cmd, &source, "SUDO_STAGE_NOT_ALLOWED", "after restricted sudo only read-only filter stages are allowed")
		}
		if cmd == "sudo" && source.Type == "preset" {
			if len(stages) != 0 {
				return denyStage(cmd, &source, "SUDO_STAGE_NOT_ALLOWED", "restricted sudo must be the first pipeline stage")
			}
			sudoPresetStage = true
		}
		// Rebuild from validated values, never execute the original source.
		// A fixed PATH and POSIX command prevent aliases/functions from taking
		// precedence over ordinary command lookup on a cooperative remote shell.
		parts := []string{"PATH=/usr/bin:/bin:/usr/sbin:/sbin", "command", shellQuote(cmd)}
		if cmd == "journalctl" || cmd == "systemctl" {
			parts = append(parts, "'--no-pager'")
		}
		for _, a := range words[1:] {
			if a.glob {
				parts = append(parts, a.value)
			} else {
				parts = append(parts, shellQuote(a.value))
			}
		}
		if len(stmt.Redirs) > 0 {
			if !policy.AllowStderrMerge || len(stmt.Redirs) != 1 {
				return denyStage(cmd, &source, "REDIRECT_NOT_ALLOWED", "output redirection is not allowed by this policy")
			}
			r := stmt.Redirs[0]
			if r.Op != syntax.DplOut || r.N == nil || r.N.Value != "2" || r.Hdoc != nil {
				return denyStage(cmd, &source, "REDIRECT_NOT_ALLOWED", "only 2>&1 output redirection is allowed")
			}
			v, e := literalReadWord(r.Word, false)
			if e != nil || v.value != "1" {
				return denyStage(cmd, &source, "REDIRECT_NOT_ALLOWED", "only 2>&1 output redirection is allowed")
			}
			parts = append(parts, "2>&1")
		}
		stages = append(stages, strings.Join(parts, " "))
		decisions = append(decisions, CommandStageDecision{Command: cmd, Allowed: true, Source: &source, Parameters: parameters, Risk: risk})
		return true
	}
	if !walk(file.Stmts[0]) {
		d.Allowed = false
		d.Code = failCode
		d.Reason = failReason
		d.Stages = decisions
		return d
	}
	d.Allowed = true
	d.Command = strings.Join(stages, " | ")
	d.Stages = decisions
	var firstPreset, firstCustom *CommandSource
	for i := range decisions {
		if decisions[i].Source == nil {
			continue
		}
		if decisions[i].Source.Type == "custom" {
			if firstCustom == nil {
				s := *decisions[i].Source
				firstCustom = &s
			}
			d.CustomAuthorized = true
		} else if decisions[i].Source.Type == "preset" && firstPreset == nil {
			s := *decisions[i].Source
			firstPreset = &s
		}
	}
	if firstCustom != nil {
		d.Source = firstCustom
	} else {
		d.Source = firstPreset
	}
	d.Risk = combineStageRisk(decisions, policyCommandRisk(policy))
	return d
}
