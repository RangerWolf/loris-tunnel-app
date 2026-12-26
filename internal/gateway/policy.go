package gateway

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

func parseLiteralCommand(command string) ([]string, error) {
	invalid := errors.New("expected a single literal command without shell operators")
	if strings.ContainsAny(command, "\r\n\x00") || len(command) > 8192 {
		return nil, invalid
	}
	file, err := syntax.NewParser(syntax.Variant(syntax.LangPOSIX)).Parse(strings.NewReader(command), "")
	if err != nil || len(file.Stmts) != 1 {
		return nil, invalid
	}
	stmt := file.Stmts[0]
	call, ok := stmt.Cmd.(*syntax.CallExpr)
	if !ok || stmt.Negated || stmt.Background || stmt.Semicolon.IsValid() || len(stmt.Redirs) != 0 || len(call.Assigns) != 0 || len(call.Args) == 0 {
		return nil, invalid
	}
	var args []string
	for _, word := range call.Args {
		var arg strings.Builder
		for _, part := range word.Parts {
			switch part := part.(type) {
			case *syntax.Lit:
				if strings.ContainsAny(part.Value, "\\*?[]~{}") {
					return nil, invalid
				}
				arg.WriteString(part.Value)
			case *syntax.SglQuoted:
				arg.WriteString(part.Value)
			default:
				return nil, invalid
			}
		}
		args = append(args, arg.String())
	}
	if args[0] == "" || slices.Contains([]string{"sh", "bash", "dash", "zsh", "ksh", "fish", "sudo", "su", "env", "exec", "eval", "command", "source", ".", "busybox", "xargs", "ssh", "awk", "find", "perl", "ruby", "node", "lua", "vi", "vim", "less", "more", "make"}, path.Base(args[0])) || strings.HasPrefix(path.Base(args[0]), "python") {
		return nil, errors.New("command cannot be used in an allowlist")
	}
	return args, nil
}

// CommandSource describes which authorization rule accepted a command stage.
type CommandSource struct {
	Type         string `json:"type"` // preset | custom | allowlist | unrestricted
	GroupID      string `json:"groupId,omitempty"`
	CategoryID   string `json:"categoryId,omitempty"`
	CategoryName string `json:"categoryName,omitempty"`
	Command      string `json:"command,omitempty"`
	Rule         string `json:"rule,omitempty"`
}

// CommandRisk is a displayable risk note for a policy or a command stage.
type CommandRisk struct {
	Level    string `json:"level"` // none | readonly | allowlist | custom | high
	HighRisk bool   `json:"highRisk"`
	Message  string `json:"message"`
}

// CommandStageDecision describes the authorization result of one pipeline stage.
type CommandStageDecision struct {
	Command    string         `json:"command"`
	Allowed    bool           `json:"allowed"`
	Source     *CommandSource `json:"source,omitempty"`
	Parameters string         `json:"parameters,omitempty"`
	Risk       CommandRisk    `json:"risk"`
	Code       string         `json:"code,omitempty"`
	Reason     string         `json:"reason,omitempty"`
}

// CommandDecision is the shared result used by execution and preflight.
type CommandDecision struct {
	Allowed          bool                   `json:"allowed"`
	Command          string                 `json:"command,omitempty"`
	PolicyID         string                 `json:"policyId"`
	PolicyName       string                 `json:"policyName"`
	PolicyType       string                 `json:"policyType"`
	PolicyMode       string                 `json:"policyMode"`
	PolicyPreset     bool                   `json:"policyPreset"`
	VerifiedReadonly bool                   `json:"verifiedReadonly"`
	CustomAuthorized bool                   `json:"customAuthorized"`
	PolicyRisk       string                 `json:"policyRisk"`
	Risk             CommandRisk            `json:"risk"`
	Stages           []CommandStageDecision `json:"stages,omitempty"`
	Source           *CommandSource         `json:"source,omitempty"`
	Code             string                 `json:"code,omitempty"`
	Reason           string                 `json:"reason,omitempty"`
}

// PolicyDeniedError keeps the stable POLICY_DENIED code while carrying the
// structured denial decision for MCP clients.
type PolicyDeniedError struct {
	Decision CommandDecision
}

func (e *PolicyDeniedError) Error() string { return "POLICY_DENIED" }

func policyRiskInfo(p Policy) (verifiedReadonly bool, message string) {
	preset := isSystemPolicyID(p.ID)
	hasCustom := policyHasCustomAuthorizations(p)
	switch p.Mode {
	case "unrestricted":
		return false, "Unrestricted SSH policy: every command allowed within the SSH account's permissions."
	case "allowlist":
		return false, "Legacy command allowlist policy: only exact literal command matches are allowed; commands are not verified read-only."
	case "readonly":
		if hasCustom {
			return false, "Restricted SSH policy with command-name authorizations: custom categories authorize commands by program name only, are not verified read-only, and may include write or arbitrary code execution capabilities."
		}
		if preset {
			return true, "System restricted preset: commands and parameters are validated by compiled read-only rules."
		}
		return false, "Custom restricted SSH policy using system read-only command groups only: commands and parameters keep compiled read-only validation, but this is not a system preset; adding custom categories authorizes commands by name only."
	default:
		return false, "Invalid or unsupported SSH policy mode."
	}
}

func policyCommandRisk(p Policy) CommandRisk {
	_, _ = policyRiskInfo(p)
	switch p.Mode {
	case "unrestricted":
		return CommandRisk{Level: "high", HighRisk: true, Message: "Unrestricted mode allows any command within the SSH account's permissions."}
	case "allowlist":
		return CommandRisk{Level: "allowlist", HighRisk: false, Message: "Legacy exact literal allowlist matching; commands are not verified read-only."}
	case "readonly":
		if policyHasCustomAuthorizations(p) {
			return CommandRisk{Level: "custom", HighRisk: false, Message: "Custom commands are authorized by name only; arguments are not validated and commands may not be read-only."}
		}
		return CommandRisk{Level: "readonly", HighRisk: false, Message: "Validated by compiled read-only rules."}
	default:
		return CommandRisk{Level: "none", Message: "Invalid or unsupported SSH policy mode."}
	}
}

func baseDecision(policy Policy) CommandDecision {
	verified, riskMessage := policyRiskInfo(policy)
	return CommandDecision{
		PolicyID:         policy.ID,
		PolicyName:       policy.Name,
		PolicyType:       policy.Type,
		PolicyMode:       policy.Mode,
		PolicyPreset:     isSystemPolicyID(policy.ID),
		VerifiedReadonly: verified,
		PolicyRisk:       riskMessage,
	}
}

func denyDecision(d CommandDecision, code, reason string) CommandDecision {
	d.Allowed = false
	d.Code = code
	d.Reason = reason
	return d
}

func customCommandRisk(name string) CommandRisk {
	if isHighRiskCommand(name) {
		return CommandRisk{
			Level:    "high",
			HighRisk: true,
			Message:  fmt.Sprintf("High-risk program %s authorized by name only: arguments are not validated and it may execute arbitrary code, escalate privileges, or modify/delete data.", name),
		}
	}
	return CommandRisk{
		Level:    "custom",
		HighRisk: false,
		Message:  "Authorized by program name only: arguments are not validated and the program may write or modify data.",
	}
}

func combineStageRisk(stages []CommandStageDecision, fallback CommandRisk) CommandRisk {
	rank := map[string]int{"": 0, "none": 0, "readonly": 1, "allowlist": 1, "custom": 2, "high": 3}
	out := CommandRisk{Level: "none"}
	for _, stage := range stages {
		if !stage.Allowed {
			continue
		}
		if rank[stage.Risk.Level] > rank[out.Level] || (rank[stage.Risk.Level] == rank[out.Level] && stage.Risk.HighRisk) {
			out = stage.Risk
		}
	}
	if out.Level == "none" || out.Level == "" {
		return fallback
	}
	return out
}

func evaluateUnrestricted(policy Policy, command string) CommandDecision {
	d := baseDecision(policy)
	d.Risk = policyCommandRisk(policy)
	if command == "" || len(command) > 8192 || strings.ContainsRune(command, 0) {
		return denyDecision(d, "INVALID_COMMAND", "invalid command")
	}
	d.Allowed = true
	d.Command = command
	d.Source = &CommandSource{Type: "unrestricted"}
	name := strings.Fields(command)
	program := ""
	if len(name) > 0 {
		program = path.Base(name[0])
	}
	d.Stages = []CommandStageDecision{{Command: program, Allowed: true, Source: d.Source, Parameters: "unrestricted", Risk: d.Risk}}
	return d
}

func evaluateAllowlist(policy Policy, command string) CommandDecision {
	d := baseDecision(policy)
	d.Risk = policyCommandRisk(policy)
	if command == "" || len(command) > 8192 || strings.ContainsRune(command, 0) {
		return denyDecision(d, "INVALID_COMMAND", "invalid command")
	}
	args, err := parseLiteralCommand(command)
	if err != nil {
		return denyDecision(d, "INVALID_COMMAND", "command must be a single literal command without shell operators")
	}
	for _, rule := range policy.Rules {
		allowed, err := parseLiteralCommand(rule)
		if err == nil && slices.Equal(args, allowed) {
			quoted := make([]string, len(args))
			for i, arg := range args {
				quoted[i] = shellQuote(arg)
			}
			d.Allowed = true
			d.Command = strings.Join(quoted, " ")
			d.Source = &CommandSource{Type: "allowlist", Rule: rule}
			d.Stages = []CommandStageDecision{{
				Command: path.Base(args[0]), Allowed: true, Source: d.Source,
				Parameters: "exact literal command match only", Risk: d.Risk,
			}}
			return d
		}
	}
	return denyDecision(d, "COMMAND_NOT_AUTHORIZED", "command is outside the allowlist")
}

// evaluatePolicyCommand is the single authorization judgment shared by SSH
// execution and preflight. It never performs I/O.
func evaluatePolicyCommand(policy Policy, command string) CommandDecision {
	switch policy.Mode {
	case "unrestricted":
		return evaluateUnrestricted(policy, command)
	case "allowlist":
		return evaluateAllowlist(policy, command)
	case "readonly":
		return evaluateReadonlyCommand(policy, command)
	default:
		d := baseDecision(policy)
		d.Risk = policyCommandRisk(policy)
		return denyDecision(d, "POLICY_INVALID", "invalid SSH policy mode")
	}
}

func authorizedCommand(policy Policy, command string) (string, error) {
	decision := evaluatePolicyCommand(policy, command)
	if !decision.Allowed {
		return "", &PolicyDeniedError{Decision: decision}
	}
	return decision.Command, nil
}
