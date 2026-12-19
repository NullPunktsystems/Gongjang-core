package mcpcore

import (
	"context"
	"encoding/json"
	"github.com/NullPunktsystems/Gongjang-core/pkg/fastjson"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ipc/unixrpc"
)

// DefaultIPCTimeout bounds an IPC call whose context has no deadline.
const DefaultIPCTimeout = 5 * time.Second

// IPCClient bridges MCP tools to a live desktop IDE over its unixrpc socket.
type IPCClient struct {
	// SocketPath is the default socket; Discover is consulted when it is
	// empty and no per-call path is given.
	SocketPath string
	Discover   func() (string, error)
	// Timeout overrides DefaultIPCTimeout; MethodTimeouts overrides it per
	// method (e.g. long renders or usability audits).
	Timeout        time.Duration
	MethodTimeouts map[string]time.Duration
	// AppName labels error messages (e.g. "Aperture IDE").
	AppName string
}

func (c *IPCClient) appName() string {
	if c.AppName != "" {
		return c.AppName
	}
	return "desktop IDE"
}

func (c *IPCClient) resolve(override string) (string, error) {
	if p := strings.TrimSpace(override); p != "" {
		return p, nil
	}
	if c.SocketPath != "" {
		return c.SocketPath, nil
	}
	if c.Discover != nil {
		p, err := c.Discover()
		if err != nil {
			return "", &DomainError{
				Code:    ErrBackendUnavailable,
				Message: fmt.Sprintf("no running %s found: %v", c.appName(), err),
			}
		}
		return p, nil
	}
	return "", &DomainError{Code: ErrBackendUnavailable, Message: fmt.Sprintf("no %s socket configured", c.appName())}
}

func (c *IPCClient) timeout(method string) time.Duration {
	if d, ok := c.MethodTimeouts[method]; ok && d > 0 {
		return d
	}
	if c.Timeout > 0 {
		return c.Timeout
	}
	return DefaultIPCTimeout
}

// CallAt sends method to socketPath (or the client's default) and returns
// the resolved socket and the decoded result object. A non-object result is
// returned under the "result" key. Unreachable sockets yield a *DomainError
// with ErrBackendUnavailable; remote errors yield *RPCError.
func (c *IPCClient) CallAt(ctx context.Context, socketPath, method string, params any) (string, map[string]any, error) {
	sock, err := c.resolve(socketPath)
	if err != nil {
		return "", nil, err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.timeout(method))
		defer cancel()
	}
	raw, err := unixrpc.Call(ctx, sock, method, params)
	if err != nil {
		var remote *unixrpc.RPCError
		switch {
		case errors.As(err, &remote):
			return sock, nil, &RPCError{Code: remote.Code, Message: remote.Message, Data: remote.Data}
		case errors.Is(err, unixrpc.ErrUnavailable):
			return sock, nil, &DomainError{
				Code:    ErrBackendUnavailable,
				Message: fmt.Sprintf("failed to connect to %s socket %s: %v", c.appName(), sock, err),
			}
		default:
			return sock, nil, err
		}
	}
	out := map[string]any{}
	if len(raw) > 0 && string(raw) != "null" {
		if err := fastjson.Unmarshal(raw, &out); err != nil {
			var v any
			if err2 := fastjson.Unmarshal(raw, &v); err2 != nil {
				return sock, nil, fmt.Errorf("mcpcore: decode %s result: %w", method, err2)
			}
			out = map[string]any{"result": v}
		}
	}
	return sock, out, nil
}

// Call is CallAt with the client's default socket.
func (c *IPCClient) Call(ctx context.Context, method string, params any) (map[string]any, error) {
	_, out, err := c.CallAt(ctx, "", method, params)
	return out, err
}

// ForwardTool relays MCP tool arguments to ipcMethod and wraps the outcome
// as a CallToolResult. The reserved socket_path argument selects the socket
// and, like human_mode, is not forwarded. Successful results are annotated
// with attached, human_mode, and socket_path.
func (c *IPCClient) ForwardTool(ctx context.Context, ipcMethod string, args map[string]any) *CallToolResult {
	sockArg, _ := args[SocketPathArg].(string)
	sock, result, err := c.CallAt(ctx, sockArg, ipcMethod, StripHumanArgs(args))
	if err != nil {
		var rpcErr *RPCError
		var domErr *DomainError
		switch {
		case errors.As(err, &rpcErr):
			return ErrorResult(&DomainError{
				Code:        ErrInvalidParameter,
				Message:     rpcErr.Message,
				Details:     map[string]any{"rpc_code": rpcErr.Code},
				Remediation: fmt.Sprintf("Ensure the %s was launched with --allow-human-mcp and parameters are valid.", c.appName()),
			})
		case errors.As(err, &domErr):
			return ErrorResult(domErr)
		default:
			return ErrorResult(&DomainError{
				Code:        ErrBackendUnavailable,
				Message:     fmt.Sprintf("live %s IPC %s failed: %v", c.appName(), ipcMethod, err),
				Remediation: fmt.Sprintf("Start the %s with --allow-human-mcp.", c.appName()),
			})
		}
	}
	result["attached"] = true
	result[HumanModeArg] = true
	result[SocketPathArg] = sock
	return mustText(result)
}

// ToolHandler adapts ForwardTool into a ToolHandler for RegisterTool or
// HandleTool, typically combined with HumanOnly().
func (c *IPCClient) ToolHandler(ipcMethod string) ToolHandler {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		args := map[string]any{}
		if len(raw) > 0 {
			if err := fastjson.Unmarshal(raw, &args); err != nil {
				return nil, &DomainError{Code: ErrInvalidParameter, Message: "arguments must be a JSON object: " + err.Error()}
			}
		}
		return c.ForwardTool(ctx, ipcMethod, args), nil
	}
}
