package gateway

import (
	"context"
	"errors"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Desktop exposes the minimal desktop management operations that MCP management
// tools may invoke. Implemented in package main and injected before starting MCP.
type Desktop interface {
	ListTunnels(ctx context.Context, input ListTunnelsInput) (ListTunnelsResult, error)
	SetTunnelRunning(ctx context.Context, input SetTunnelRunningInput) (SetTunnelRunningResult, error)
	SaveTunnel(ctx context.Context, input SaveTunnelInput) (SaveTunnelResult, error)
	ListProviders(ctx context.Context, input ListProvidersInput) (ListProvidersResult, error)
	SaveJumper(ctx context.Context, input SaveJumperInput) (SaveJumperResult, error)
}

type ListTunnelsInput struct {
	Provider string `json:"provider,omitempty" jsonschema:"Optional provider filter: ssh, devtunnel, cloudflare, or frp."`
	Status   string `json:"status,omitempty" jsonschema:"Optional status filter: running, stopped, starting, reconnecting, error, or auth_required."`
	Pattern  string `json:"pattern,omitempty" jsonschema:"Optional case-insensitive substring filter matching tunnel name or endpoint."`
	Limit    int    `json:"limit,omitempty" jsonschema:"Maximum tunnels to return (default 100, max 500)."`
	Offset   int    `json:"offset,omitempty" jsonschema:"Zero-based pagination offset."`
}

type DesktopTunnelSummary struct {
	ID         int    `json:"id"`
	Name       string `json:"name"`
	Provider   string `json:"provider"`
	Mode       string `json:"mode"`
	LocalHost  string `json:"localHost,omitempty"`
	LocalPort  int    `json:"localPort,omitempty"`
	RemoteHost string `json:"remoteHost,omitempty"`
	RemotePort int    `json:"remotePort,omitempty"`
	PublicURL  string `json:"publicUrl,omitempty"`
	Status     string `json:"status"`
	AutoStart  bool   `json:"autoStart"`
	JumperIDs  []int  `json:"jumperIds,omitempty"`
}

type ListTunnelsResult struct {
	Tunnels []DesktopTunnelSummary `json:"tunnels"`
	Total   int                    `json:"total"`
	HasMore bool                   `json:"hasMore"`
}

type SetTunnelRunningInput struct {
	TunnelID  int  `json:"tunnel_id" jsonschema:"ID of the saved tunnel to start or stop."`
	Running   bool `json:"running" jsonschema:"Desired running state: true to start, false to stop."`
	Confirmed bool `json:"confirmed" jsonschema:"Must be true only after explaining the target tunnel and obtaining explicit user confirmation."`
}

type SetTunnelRunningResult struct {
	TunnelID int    `json:"tunnel_id"`
	Status   string `json:"status"`
	Changed  bool   `json:"changed"`
}

type SaveTunnelInput struct {
	TunnelID   int    `json:"tunnel_id,omitempty" jsonschema:"Omit to create a new tunnel; set to an existing stopped tunnel ID to update it."`
	Name       string `json:"name,omitempty" jsonschema:"Tunnel display name (required when creating)."`
	Provider   string `json:"provider,omitempty" jsonschema:"Provider: ssh, devtunnel, cloudflare, or frp (required when creating)."`
	Mode       string `json:"mode,omitempty" jsonschema:"Mode: local/remote/dynamic for ssh; http/https/auto for devtunnel; http/https for cloudflare; tcp/http for frp."`
	LocalHost  string `json:"local_host,omitempty" jsonschema:"Local bind or origin host."`
	LocalPort  *int   `json:"local_port,omitempty" jsonschema:"Local bind or origin port (1-65535)."`
	RemoteHost string `json:"remote_host,omitempty" jsonschema:"Remote target host (SSH local/remote modes)."`
	RemotePort *int   `json:"remote_port,omitempty" jsonschema:"Remote target port (SSH local/remote or FRP TCP)."`
	JumperIDs  []int  `json:"jumper_ids,omitempty" jsonschema:"Ordered SSH jumper IDs (required for SSH tunnels)."`
	// Provider-specific fields
	DevTunnelID     string `json:"dev_tunnel_id,omitempty" jsonschema:"Dev Tunnel ID when binding to an existing tunnel."`
	DevTunnelAccess string `json:"dev_tunnel_access,omitempty" jsonschema:"Dev Tunnel access scope (private only when creating via MCP)."`
	CloudflareID    string `json:"cloudflare_tunnel_id,omitempty" jsonschema:"Existing Cloudflare named tunnel ID."`
	Hostname        string `json:"hostname,omitempty" jsonschema:"Public hostname (Cloudflare or FRP HTTP)."`
	FRPServerID     string `json:"frp_server_id,omitempty" jsonschema:"Configured FRP server ID."`
	FRPProxyName    string `json:"frp_proxy_name,omitempty" jsonschema:"FRP proxy name."`
	Confirmed       bool   `json:"confirmed" jsonschema:"Must be true only after explaining the change and obtaining explicit user confirmation."`
}

type SaveTunnelResult struct {
	TunnelID int    `json:"tunnel_id"`
	Created  bool   `json:"created"`
	Status   string `json:"status"`
}

type ListProvidersInput struct {
	Provider string `json:"provider,omitempty" jsonschema:"Optional provider filter: ssh, devtunnel, cloudflare, or frp."`
}

type DesktopProviderSummary struct {
	Provider    string `json:"provider"`
	Configured  bool   `json:"configured"`
	ItemCount   int    `json:"itemCount"`
	StatusNote  string `json:"statusNote,omitempty"`
}

type DesktopJumperSummary struct {
	ID               int    `json:"id"`
	Name             string `json:"name"`
	Host             string `json:"host"`
	Port             int    `json:"port"`
	User             string `json:"user"`
	AuthType         string `json:"authType"`
	NeedsCredentials bool   `json:"needsCredentials,omitempty"`
}

type ListProvidersResult struct {
	Providers []DesktopProviderSummary `json:"providers"`
	Jumpers   []DesktopJumperSummary   `json:"jumpers"`
}

type SaveJumperInput struct {
	JumperID  int    `json:"jumper_id,omitempty" jsonschema:"Omit to create a new SSH Agent jumper; set to an existing jumper ID to update it."`
	Name      string `json:"name,omitempty" jsonschema:"Jumper display name (required when creating)."`
	Host      string `json:"host,omitempty" jsonschema:"SSH host or IP (required when creating)."`
	Port      *int   `json:"port,omitempty" jsonschema:"SSH port (default 22 when creating)."`
	User      string `json:"user,omitempty" jsonschema:"SSH username (required when creating)."`
	Confirmed bool   `json:"confirmed" jsonschema:"Must be true only after explaining the change and obtaining explicit user confirmation."`
}

type SaveJumperResult struct {
	JumperID int  `json:"jumper_id"`
	Created  bool `json:"created"`
}

// SetDesktop injects the desktop adapter used by MCP management tools. Must be
// called before StartConfiguredMCP so auto-started servers register the tools.
func (s *Service) SetDesktop(desktop Desktop) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.desktop = desktop
}

func desktopError(err error) error {
	if err == nil {
		return nil
	}
	var coded *codedError
	if errors.As(err, &coded) {
		return err
	}
	if errors.Is(err, context.Canceled) {
		return errors.New("EXECUTION_CANCELED")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("EXECUTION_TIMEOUT")
	}
	return errors.New("OPERATION_FAILED")
}

// NewDesktopError constructs a coded error with a safe, client-visible detail
// string for desktop adapter implementations in package main.
func NewDesktopError(code, detail string) error {
	return newCodedError(code, detail)
}

func addDesktopTools(server *mcp.Server, desktop Desktop) {
	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_tunnels",
		Description: "List saved desktop tunnels (name, provider, mode, endpoints, running status) with optional provider, status, pattern, limit, and offset filters. Excludes credentials, notes, and private key paths. Seeing a tunnel here does not grant SSH command or database query access.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input ListTunnelsInput) (*mcp.CallToolResult, ListTunnelsResult, error) {
		if err := ctx.Err(); err != nil {
			return toolFailure("", "list_tunnels", desktopError(err)), ListTunnelsResult{}, nil
		}
		res, err := desktop.ListTunnels(ctx, input)
		if err != nil {
			return toolFailure("", "list_tunnels", desktopError(err)), ListTunnelsResult{}, nil
		}
		if res.Tunnels == nil {
			res.Tunnels = []DesktopTunnelSummary{}
		}
		return nil, res, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "set_tunnel_running",
		Description: "Start or stop a saved desktop tunnel by ID to reach the desired running state (idempotent: starting a running tunnel or stopping a stopped tunnel makes no change). Set confirmed=true ONLY after explaining the target tunnel and action to the user and obtaining explicit agreement.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input SetTunnelRunningInput) (*mcp.CallToolResult, SetTunnelRunningResult, error) {
		if !input.Confirmed {
			return toolFailure("", "set_tunnel_running", newCodedError("CONFIRMATION_REQUIRED", "Explicit user confirmation is required before starting or stopping a tunnel.")), SetTunnelRunningResult{}, nil
		}
		if input.TunnelID <= 0 {
			return toolFailure("", "set_tunnel_running", newCodedError("INVALID_ARGUMENT", "tunnel_id must be a positive integer.")), SetTunnelRunningResult{}, nil
		}
		if err := ctx.Err(); err != nil {
			return toolFailure("", "set_tunnel_running", desktopError(err)), SetTunnelRunningResult{}, nil
		}
		res, err := desktop.SetTunnelRunning(ctx, input)
		if err != nil {
			return toolFailure("", "set_tunnel_running", desktopError(err)), SetTunnelRunningResult{}, nil
		}
		return nil, res, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "save_tunnel",
		Description: "Create a new stopped desktop tunnel or partially update an existing stopped tunnel (SSH, Dev Tunnel, Cloudflare, or FRP). Never starts tunnels, enables auto-start, grants Agent remote access, deletes tunnels, or accepts credentials. Set confirmed=true ONLY after explaining the change to the user and obtaining explicit agreement.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input SaveTunnelInput) (*mcp.CallToolResult, SaveTunnelResult, error) {
		if !input.Confirmed {
			return toolFailure("", "save_tunnel", newCodedError("CONFIRMATION_REQUIRED", "Explicit user confirmation is required before creating or modifying a tunnel.")), SaveTunnelResult{}, nil
		}
		if input.TunnelID < 0 {
			return toolFailure("", "save_tunnel", newCodedError("INVALID_ARGUMENT", "tunnel_id cannot be negative.")), SaveTunnelResult{}, nil
		}
		if input.TunnelID == 0 {
			if strings.TrimSpace(input.Name) == "" || strings.TrimSpace(input.Provider) == "" || strings.TrimSpace(input.Mode) == "" {
				return toolFailure("", "save_tunnel", newCodedError("INVALID_ARGUMENT", "name, provider, and mode are required when creating a tunnel.")), SaveTunnelResult{}, nil
			}
		}
		if err := ctx.Err(); err != nil {
			return toolFailure("", "save_tunnel", desktopError(err)), SaveTunnelResult{}, nil
		}
		res, err := desktop.SaveTunnel(ctx, input)
		if err != nil {
			return toolFailure("", "save_tunnel", desktopError(err)), SaveTunnelResult{}, nil
		}
		return nil, res, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "list_providers",
		Description: "List supported tunnel providers, their local configuration summary, and saved SSH jumpers (ID, name, host, port, user, auth type). Read-only: never triggers login, CLI installation, or cloud fetches, and never exposes passwords, tokens, or key paths.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input ListProvidersInput) (*mcp.CallToolResult, ListProvidersResult, error) {
		if err := ctx.Err(); err != nil {
			return toolFailure("", "list_providers", desktopError(err)), ListProvidersResult{}, nil
		}
		res, err := desktop.ListProviders(ctx, input)
		if err != nil {
			return toolFailure("", "list_providers", desktopError(err)), ListProvidersResult{}, nil
		}
		if res.Providers == nil {
			res.Providers = []DesktopProviderSummary{}
		}
		if res.Jumpers == nil {
			res.Jumpers = []DesktopJumperSummary{}
		}
		return nil, res, nil
	})

	mcp.AddTool(server, &mcp.Tool{
		Name:        "save_jumper",
		Description: "Create a new SSH Agent jumper (with strict host verification enabled) or safely update an existing SSH jumper. Never deletes jumpers, accepts passwords/keys, disables host verification, or reassigns existing credentials to a different host/user/port. Set confirmed=true ONLY after explaining the change and obtaining explicit user agreement.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, input SaveJumperInput) (*mcp.CallToolResult, SaveJumperResult, error) {
		if !input.Confirmed {
			return toolFailure("", "save_jumper", newCodedError("CONFIRMATION_REQUIRED", "Explicit user confirmation is required before creating or modifying a jumper.")), SaveJumperResult{}, nil
		}
		if input.JumperID < 0 {
			return toolFailure("", "save_jumper", newCodedError("INVALID_ARGUMENT", "jumper_id cannot be negative.")), SaveJumperResult{}, nil
		}
		if input.JumperID == 0 {
			if strings.TrimSpace(input.Name) == "" || strings.TrimSpace(input.Host) == "" || strings.TrimSpace(input.User) == "" {
				return toolFailure("", "save_jumper", newCodedError("INVALID_ARGUMENT", "name, host, and user are required when creating a jumper.")), SaveJumperResult{}, nil
			}
		}
		if err := ctx.Err(); err != nil {
			return toolFailure("", "save_jumper", desktopError(err)), SaveJumperResult{}, nil
		}
		res, err := desktop.SaveJumper(ctx, input)
		if err != nil {
			return toolFailure("", "save_jumper", desktopError(err)), SaveJumperResult{}, nil
		}
		return nil, res, nil
	})
}
