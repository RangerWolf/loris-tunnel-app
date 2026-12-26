package gateway

import (
	"context"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// ToolPermissions controls which MCP tool categories are exposed and executable
// in the current environment. Stored separately from MCPSettings so changing
// the port or rotating the token cannot reset permissions.
type ToolPermissions struct {
	ViewTunnels   bool `json:"viewTunnels" toml:"view_tunnels"`
	RunTunnels    bool `json:"runTunnels" toml:"run_tunnels"`
	EditTunnels   bool `json:"editTunnels" toml:"edit_tunnels"`
	ViewProviders bool `json:"viewProviders" toml:"view_providers"`
	ManageJumpers bool `json:"manageJumpers" toml:"manage_jumpers"`
	SSH           bool `json:"ssh" toml:"ssh"`
	Database      bool `json:"database" toml:"database"`
}

func (p ToolPermissions) allowsResource(kind string) bool {
	if kind == "ssh" {
		return p.SSH
	}
	return p.Database
}

func isSharedRemoteReadTool(name string) bool {
	switch name {
	case "list_resources", "get_resource", "list_policies", "get_policy":
		return true
	default:
		return false
	}
}

func (p ToolPermissions) allows(name string) bool {
	switch name {
	case "list_tunnels":
		return p.ViewTunnels
	case "set_tunnel_running":
		return p.RunTunnels
	case "save_tunnel":
		return p.EditTunnels
	case "list_providers":
		return p.ViewProviders
	case "save_jumper":
		return p.ManageJumpers
	case "list_resources", "get_resource", "list_policies", "get_policy":
		return p.SSH || p.Database
	case "create_ssh_connection", "preflight_ssh", "execute_ssh", "draft_policy_change", "submit_policy_change", "discard_policy_change":
		return p.SSH
	case "list_databases", "list_tables", "describe_table", "execute_query":
		return p.Database
	default:
		return false
	}
}

// SetToolPermission updates a single permission switch on the latest persisted
// state. Only the local Wails API can grant capabilities; stale UI snapshots
// never overwrite other switches.
func (s *Service) SetToolPermission(key string, enabled bool) (State, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return State{}, errors.New("gateway unavailable")
	}
	next := s.copyData()
	prev := next.ToolPermissions
	p := &next.ToolPermissions
	switch key {
	case "viewTunnels":
		p.ViewTunnels = enabled
		next.ViewTunnelsDefaultPending = false
	case "runTunnels":
		p.RunTunnels = enabled
	case "editTunnels":
		p.EditTunnels = enabled
	case "viewProviders":
		p.ViewProviders = enabled
	case "manageJumpers":
		p.ManageJumpers = enabled
	case "ssh":
		p.SSH = enabled
	case "database":
		p.Database = enabled
	default:
		return State{}, errors.New("UNKNOWN_TOOL_PERMISSION")
	}
	if err := s.save(next); err != nil {
		return State{}, err
	}
	remoteNarrowed := (prev.SSH && !p.SSH) || (prev.Database && !p.Database)
	for call := range s.toolCalls {
		if !p.allows(call.name) || (remoteNarrowed && isSharedRemoteReadTool(call.name)) {
			call.revoked = true
			call.cancel()
		}
	}
	if !p.SSH {
		clear(s.policyDrafts)
	}
	state, err := s.stateLocked()
	if err != nil {
		return State{}, errors.New("SAVED_REFRESH_FAILED")
	}
	return state, nil
}

func (s *Service) cancelAllToolCallsLocked() {
	for call := range s.toolCalls {
		call.revoked = true
		call.cancel()
	}
}

type toolCall struct {
	name    string
	cancel  context.CancelFunc
	revoked bool
}

// authorizeTools enforces permissions on both tools/list discovery and
// tools/call execution. Discovery is advisory; every call is re-checked even
// if a client cached an older tool list before revocation.
func (s *Service) authorizeTools(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		switch method {
		case "tools/list":
			result, err := next(ctx, method, req)
			if err != nil {
				return nil, err
			}
			list, ok := result.(*mcp.ListToolsResult)
			if !ok || list == nil {
				return result, nil
			}
			copyList := *list
			copyList.Tools = []*mcp.Tool{}
			s.mu.Lock()
			if !s.closed {
				perms := s.data.ToolPermissions
				for _, t := range list.Tools {
					if t != nil && perms.allows(t.Name) {
						copyList.Tools = append(copyList.Tools, t)
					}
				}
			}
			s.mu.Unlock()
			return &copyList, nil
		case "tools/call":
			params, ok := req.GetParams().(*mcp.CallToolParamsRaw)
			if !ok || params == nil || params.Name == "" {
				return nil, errors.New("INVALID_TOOL_REQUEST")
			}
			s.mu.Lock()
			if s.closed || !s.data.ToolPermissions.allows(params.Name) {
				s.mu.Unlock()
				return toolFailure("", params.Name, errors.New("TOOL_PERMISSION_DENIED")), nil
			}
			callCtx, cancel := context.WithCancel(ctx)
			call := &toolCall{name: params.Name, cancel: cancel}
			if s.toolCalls == nil {
				s.toolCalls = make(map[*toolCall]struct{})
			}
			s.toolCalls[call] = struct{}{}
			s.mu.Unlock()
			defer func() {
				cancel()
				s.mu.Lock()
				delete(s.toolCalls, call)
				s.mu.Unlock()
			}()
			res, err := next(callCtx, method, req)
			s.mu.Lock()
			revoked := call.revoked || s.closed || !s.data.ToolPermissions.allows(params.Name) || callCtx.Err() != nil
			s.mu.Unlock()
			if revoked {
				return toolFailure("", params.Name, errors.New("TOOL_PERMISSION_DENIED")), nil
			}
			return res, err
		}
		return next(ctx, method, req)
	}
}
