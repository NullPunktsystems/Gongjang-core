package userplugin

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultRPCTimeout = 5 * time.Second
	maxRPCStdoutBytes = 4 << 20  // 4 MiB
	maxRPCStderrBytes = 64 << 10 // 64 KiB
)

type boundedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	total := len(p)
	if rem := b.max - b.buf.Len(); rem > 0 {
		if len(p) > rem {
			p = p[:rem]
		}
		_, _ = b.buf.Write(p)
	}
	return total, nil
}

// ExecRPCRuntime invokes an opt-in polyglot out-of-process plugin over stdin/stdout
// NDJSON JSON-RPC 2.0 with strict timeout and output size bounds.
type ExecRPCRuntime struct {
	Timeout time.Duration
}

// DefaultExecRPCRuntime returns an ExecRPCRuntime with a 5s per-call timeout.
func DefaultExecRPCRuntime() *ExecRPCRuntime {
	return &ExecRPCRuntime{Timeout: defaultRPCTimeout}
}

// Run launches entrypointPath (verified inside pluginDir) with one JSON-RPC 2.0
// request on stdin and parses the single JSON-RPC 2.0 response from stdout.
func (rt *ExecRPCRuntime) Run(ctx context.Context, pluginDir, entrypointPath string, hctx HookContext) (*HookResult, error) {
	timeout := rt.Timeout
	if timeout <= 0 {
		timeout = defaultRPCTimeout
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	reqBytes, err := json.Marshal(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  hctx.Hook,
		"params":  hctx,
	})
	if err != nil {
		return nil, fmt.Errorf("userplugin exec-rpc encode request: %w", err)
	}
	reqBytes = append(reqBytes, '\n')

	cmdName, cmdArgs := resolveExecCommand(entrypointPath)
	cmd := exec.CommandContext(callCtx, cmdName, cmdArgs...)
	cmd.Dir = pluginDir
	cmd.Stdin = bytes.NewReader(reqBytes)

	stderr := boundedBuffer{max: maxRPCStderrBytes}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("userplugin exec-rpc stdout pipe: %w", err)
	}
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("userplugin exec-rpc start %q: %w", entrypointPath, err)
	}

	limited := io.LimitReader(stdoutPipe, maxRPCStdoutBytes+1)
	readBytes, readErr := io.ReadAll(limited)
	oversize := len(readBytes) > maxRPCStdoutBytes
	if oversize {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = stdoutPipe.Close()
	}
	waitErr := cmd.Wait()

	if callCtx.Err() != nil {
		return nil, fmt.Errorf("userplugin exec-rpc timeout/canceled: %w", callCtx.Err())
	}
	if readErr != nil && !oversize {
		return nil, fmt.Errorf("userplugin exec-rpc read stdout: %w", readErr)
	}
	if oversize {
		return nil, fmt.Errorf("userplugin exec-rpc stdout exceeded %d bytes", maxRPCStdoutBytes)
	}
	if waitErr != nil {
		return nil, fmt.Errorf("userplugin exec-rpc exit: %w (stderr: %s)", waitErr, strings.TrimSpace(stderr.buf.String()))
	}

	line := strings.TrimSpace(string(readBytes))
	if nl := strings.IndexByte(line, '\n'); nl >= 0 {
		line = strings.TrimSpace(line[:nl])
	}
	if line == "" {
		return nil, fmt.Errorf("userplugin exec-rpc: empty response from %q", entrypointPath)
	}

	var rpcResp struct {
		Result *HookResult `json:"result"`
		Error  *struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(line), &rpcResp); err != nil {
		return nil, fmt.Errorf("userplugin exec-rpc decode response: %w", err)
	}
	if rpcResp.Error != nil {
		return nil, fmt.Errorf("userplugin exec-rpc error %d: %s", rpcResp.Error.Code, rpcResp.Error.Message)
	}
	if rpcResp.Result == nil {
		return &HookResult{OK: true}, nil
	}
	rpcResp.Result.OK = true
	return rpcResp.Result, nil
}

func resolveExecCommand(entrypointPath string) (string, []string) {
	switch strings.ToLower(filepath.Ext(entrypointPath)) {
	case ".py":
		return "python3", []string{entrypointPath}
	case ".sh":
		return "/bin/sh", []string{entrypointPath}
	case ".js", ".mjs":
		return "node", []string{entrypointPath}
	default:
		return entrypointPath, nil
	}
}
