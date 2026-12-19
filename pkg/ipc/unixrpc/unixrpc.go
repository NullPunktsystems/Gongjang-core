// Package unixrpc implements a domain-agnostic, newline-delimited JSON-RPC
// 2.0 server and client over Unix domain sockets. Applications register
// method handlers by name; the server owns socket lifecycle (private 0700
// directory, 0600 socket, stale-socket cleanup), connection tracking, panic
// isolation, and clean shutdown.
package unixrpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Standard JSON-RPC 2.0 error codes, plus the generic server error code
// used for handler errors that are not *RPCError.
const (
	CodeParseError     = -32700
	CodeInvalidRequest = -32600
	CodeMethodNotFound = -32601
	CodeInvalidParams  = -32602
	CodeInternalError  = -32603
	CodeServerError    = -32000
)

// MaxFrameBytes bounds a single NDJSON frame in either direction.
const MaxFrameBytes = 16 << 20

// DefaultCallTimeout applies to Call when ctx carries no deadline.
const DefaultCallTimeout = 5 * time.Second

const dialTimeout = 1500 * time.Millisecond

var (
	// ErrUnavailable wraps every failure to reach a socket in Call.
	ErrUnavailable = errors.New("unixrpc: socket unavailable")
	// ErrServerClosed is returned by Start after Close.
	ErrServerClosed = errors.New("unixrpc: server closed")
)

// RPCRequest is a JSON-RPC 2.0 request frame.
type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// RPCResponse is a JSON-RPC 2.0 response frame.
type RPCResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *RPCError `json:"error,omitempty"`
}

// RPCError is a JSON-RPC 2.0 error object. Handlers may return one to
// control the code sent to the client.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

func (e *RPCError) Error() string {
	return fmt.Sprintf("jsonrpc error %d: %s", e.Code, e.Message)
}

// Errorf builds an *RPCError with a formatted message.
func Errorf(code int, format string, args ...any) *RPCError {
	return &RPCError{Code: code, Message: fmt.Sprintf(format, args...)}
}

// Handler serves one method. Returning an *RPCError (possibly wrapped)
// sends that error verbatim; any other error becomes CodeServerError.
// Handlers run concurrently across connections and must be goroutine-safe.
type Handler func(ctx context.Context, params json.RawMessage) (any, error)

// DefaultSocketPath returns $XDG_RUNTIME_DIR/<app>/ide-<pid>.sock, or a
// per-UID directory under os.TempDir() when XDG_RUNTIME_DIR is unset.
// appName values that could escape the directory are replaced with "app".
func DefaultSocketPath(appName string) string {
	if appName == "" || appName == "." || appName == ".." || strings.ContainsAny(appName, `/\`+"\x00") {
		appName = "app"
	}
	sock := fmt.Sprintf("ide-%d.sock", os.Getpid())
	if base := os.Getenv("XDG_RUNTIME_DIR"); base != "" {
		return filepath.Join(base, appName, sock)
	}
	if uid := os.Getuid(); uid >= 0 {
		return filepath.Join(os.TempDir(), fmt.Sprintf("%s-%d", appName, uid), sock)
	}
	return filepath.Join(os.TempDir(), appName+"-local", sock)
}

// EnsurePrivateSocketDir creates dir with mode 0700 if needed and verifies it
// is a real directory (not a symlink) owned by the current user, tightening
// group/other permission bits if present.
func EnsurePrivateSocketDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("unixrpc: create socket directory %q: %w", dir, err)
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("unixrpc: stat socket directory %q: %w", dir, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return fmt.Errorf("unixrpc: socket directory %q is not a regular directory", dir)
	}
	if uid, ok := ownerUID(fi); ok && uid != os.Getuid() {
		return fmt.Errorf("unixrpc: socket directory %q owned by uid %d, expected %d", dir, uid, os.Getuid())
	}
	if fi.Mode().Perm()&0o077 != 0 {
		if err := os.Chmod(dir, 0o700); err != nil {
			return fmt.Errorf("unixrpc: restrict socket directory %q permissions: %w", dir, err)
		}
	}
	return nil
}

// Server dispatches NDJSON JSON-RPC 2.0 requests to registered handlers.
// Requests on one connection are handled sequentially, in order.
type Server struct {
	handlersMu sync.RWMutex
	handlers   map[string]Handler

	mu         sync.Mutex
	conns      map[net.Conn]struct{}
	ln         net.Listener
	socketPath string
	closed     bool

	wg     sync.WaitGroup
	ctx    context.Context
	cancel context.CancelFunc
}

// NewServer returns a server with no methods registered.
func NewServer() *Server {
	ctx, cancel := context.WithCancel(context.Background())
	return &Server{
		handlers: make(map[string]Handler),
		conns:    make(map[net.Conn]struct{}),
		ctx:      ctx,
		cancel:   cancel,
	}
}

// Register binds fn to method, replacing any previous handler. It panics on
// an empty method or nil handler, like http.HandleFunc.
func (s *Server) Register(method string, fn Handler) {
	if method == "" {
		panic("unixrpc: empty method name")
	}
	if fn == nil {
		panic("unixrpc: nil handler for " + method)
	}
	s.handlersMu.Lock()
	s.handlers[method] = fn
	s.handlersMu.Unlock()
}

// Methods returns the registered method names in no particular order.
func (s *Server) Methods() []string {
	s.handlersMu.RLock()
	defer s.handlersMu.RUnlock()
	out := make([]string, 0, len(s.handlers))
	for m := range s.handlers {
		out = append(out, m)
	}
	return out
}

// Start binds socketPath (DefaultSocketPath("app") when empty) with mode
// 0600 inside a private directory and serves connections in the background.
// A stale socket file is removed; a live one, a symlink, or a non-socket
// file at the path is an error.
func (s *Server) Start(socketPath string) error {
	if strings.TrimSpace(socketPath) == "" {
		socketPath = DefaultSocketPath("app")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrServerClosed
	}
	if s.ln != nil {
		return fmt.Errorf("unixrpc: server already listening on %q", s.socketPath)
	}
	if err := EnsurePrivateSocketDir(filepath.Dir(socketPath)); err != nil {
		return err
	}
	if err := removeStaleSocket(socketPath); err != nil {
		return err
	}
	ln, err := net.Listen("unix", socketPath)
	if err != nil {
		return fmt.Errorf("unixrpc: listen %q: %w", socketPath, err)
	}
	if err := os.Chmod(socketPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(socketPath)
		return fmt.Errorf("unixrpc: chmod %q: %w", socketPath, err)
	}
	s.ln = ln
	s.socketPath = socketPath
	s.wg.Add(1)
	go s.acceptLoop(ln)
	return nil
}

func removeStaleSocket(path string) error {
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("unixrpc: stat socket %q: %w", path, err)
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("unixrpc: refusing to remove symlink at socket path %q", path)
	}
	if fi.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("unixrpc: refusing to replace non-socket file %q", path)
	}
	if c, err := net.DialTimeout("unix", path, 200*time.Millisecond); err == nil {
		_ = c.Close()
		return fmt.Errorf("unixrpc: socket %q is in use by a live server", path)
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("unixrpc: remove stale socket %q: %w", path, err)
	}
	return nil
}

// SocketPath returns the bound socket path, or "" before Start.
func (s *Server) SocketPath() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.socketPath
}

// Close stops accepting, cancels the context passed to in-flight handlers,
// closes every client connection, waits for connection goroutines started
// by Start, and removes the socket file. It is idempotent.
func (s *Server) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	ln, path := s.ln, s.socketPath
	active := make([]net.Conn, 0, len(s.conns))
	for c := range s.conns {
		active = append(active, c)
	}
	s.mu.Unlock()

	s.cancel()
	var err error
	if ln != nil {
		err = ln.Close()
	}
	for _, c := range active {
		_ = c.Close()
	}
	s.wg.Wait()
	if ln != nil {
		if fi, statErr := os.Lstat(path); statErr == nil && fi.Mode()&os.ModeSocket != 0 {
			_ = os.Remove(path)
		}
	}
	return err
}

func (s *Server) acceptLoop(ln net.Listener) {
	defer s.wg.Done()
	for {
		conn, err := ln.Accept()
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			return
		}
		if !s.track(conn) {
			_ = conn.Close()
			return
		}
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.serve(conn)
		}()
	}
}

func (s *Server) track(conn net.Conn) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	s.conns[conn] = struct{}{}
	return true
}

// ServeConn serves NDJSON requests on conn until EOF, a frame larger than
// MaxFrameBytes, or Close. It takes ownership of conn and closes it on
// return. Use it to serve listeners or pipes the server did not create.
func (s *Server) ServeConn(conn net.Conn) {
	if !s.track(conn) {
		_ = conn.Close()
		return
	}
	s.serve(conn)
}

func (s *Server) serve(conn net.Conn) {
	defer func() {
		s.mu.Lock()
		delete(s.conns, conn)
		s.mu.Unlock()
		_ = conn.Close()
	}()
	sc := bufio.NewScanner(conn)
	bp := getScannerBuf()
	defer putScannerBuf(bp)
	sc.Buffer(*bp, MaxFrameBytes)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var req RPCRequest
		var resp RPCResponse
		if err := json.Unmarshal(line, &req); err != nil {
			resp = RPCResponse{JSONRPC: "2.0", Error: &RPCError{Code: CodeParseError, Message: "parse error: " + err.Error()}}
		} else {
			resp = s.HandleRequest(s.ctx, req)
		}
		if err := writeFrame(conn, resp); err != nil {
			return
		}
	}
	if errors.Is(sc.Err(), bufio.ErrTooLong) {
		_ = writeFrame(conn, RPCResponse{JSONRPC: "2.0", Error: Errorf(CodeInvalidRequest, "frame exceeds %d bytes", MaxFrameBytes)})
	}
}

func writeFrame(conn net.Conn, resp RPCResponse) error {
	raw, err := json.Marshal(resp)
	if err != nil {
		raw, err = json.Marshal(RPCResponse{
			JSONRPC: "2.0",
			ID:      resp.ID,
			Error:   Errorf(CodeInternalError, "encode result: %v", err),
		})
		if err != nil {
			return err
		}
	}
	raw = append(raw, '\n')
	_, err = conn.Write(raw)
	return err
}

// HandleRequest dispatches one parsed request in-process. A panicking
// handler yields CodeInternalError instead of crashing the server.
func (s *Server) HandleRequest(ctx context.Context, req RPCRequest) RPCResponse {
	resp := RPCResponse{JSONRPC: "2.0", ID: req.ID}
	if (req.JSONRPC != "" && req.JSONRPC != "2.0") || req.Method == "" {
		resp.Error = Errorf(CodeInvalidRequest, "invalid JSON-RPC 2.0 request")
		return resp
	}
	s.handlersMu.RLock()
	fn := s.handlers[req.Method]
	s.handlersMu.RUnlock()
	if fn == nil {
		resp.Error = Errorf(CodeMethodNotFound, "method not found: %s", req.Method)
		return resp
	}
	result, err := invoke(ctx, fn, req.Params)
	if err != nil {
		var rpcErr *RPCError
		if errors.As(err, &rpcErr) {
			resp.Error = rpcErr
		} else {
			resp.Error = &RPCError{Code: CodeServerError, Message: err.Error()}
		}
		return resp
	}
	if result == nil {
		result = struct{}{}
	}
	resp.Result = result
	return resp
}

func invoke(ctx context.Context, fn Handler, params json.RawMessage) (result any, err error) {
	defer func() {
		if r := recover(); r != nil {
			result = nil
			err = Errorf(CodeInternalError, "handler panic: %v", r)
		}
	}()
	return fn(ctx, params)
}

var reqSeq atomic.Int64

const scannerInitBufSize = 64 * 1024

var scannerBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 0, scannerInitBufSize)
		return &b
	},
}

func getScannerBuf() *[]byte {
	bp := scannerBufPool.Get().(*[]byte)
	*bp = (*bp)[:0]
	return bp
}

func putScannerBuf(bp *[]byte) {
	if cap(*bp) <= scannerInitBufSize {
		*bp = (*bp)[:0]
		scannerBufPool.Put(bp)
	}
}

// Call sends one request to the server at socketPath and returns the raw
// result. Remote errors are returned as *RPCError; connection failures wrap
// ErrUnavailable. Without a ctx deadline, DefaultCallTimeout applies.
func Call(ctx context.Context, socketPath, method string, params any) (json.RawMessage, error) {
	if strings.TrimSpace(socketPath) == "" {
		return nil, fmt.Errorf("%w: empty socket path", ErrUnavailable)
	}
	if params == nil {
		params = struct{}{}
	}
	rawParams, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("unixrpc: encode params for %s: %w", method, err)
	}
	frame, err := json.Marshal(RPCRequest{JSONRPC: "2.0", ID: reqSeq.Add(1), Method: method, Params: rawParams})
	if err != nil {
		return nil, fmt.Errorf("unixrpc: encode request %s: %w", method, err)
	}
	frame = append(frame, '\n')

	d := net.Dialer{Timeout: dialTimeout}
	conn, err := d.DialContext(ctx, "unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("%w: dial %s: %w", ErrUnavailable, socketPath, err)
	}
	defer conn.Close()

	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(DefaultCallTimeout)
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, fmt.Errorf("unixrpc: set deadline: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()

	if _, err := conn.Write(frame); err != nil {
		return nil, callErr(ctx, method, "write", err)
	}
	sc := bufio.NewScanner(conn)
	bp := getScannerBuf()
	defer putScannerBuf(bp)
	sc.Buffer(*bp, MaxFrameBytes)
	if !sc.Scan() {
		err := sc.Err()
		if err == nil {
			err = errors.New("connection closed before response")
		}
		return nil, callErr(ctx, method, "read", err)
	}
	var resp struct {
		Result json.RawMessage `json:"result"`
		Error  *RPCError       `json:"error"`
	}
	if err := json.Unmarshal(sc.Bytes(), &resp); err != nil {
		return nil, fmt.Errorf("unixrpc: decode response for %s: %w", method, err)
	}
	if resp.Error != nil {
		return nil, resp.Error
	}
	return resp.Result, nil
}

func callErr(ctx context.Context, method, op string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return fmt.Errorf("unixrpc: %s %s: %w", op, method, ctxErr)
	}
	// The conn deadline mirrors ctx's deadline and can fire just before
	// ctx itself reports expiry.
	if _, ok := ctx.Deadline(); ok && errors.Is(err, os.ErrDeadlineExceeded) {
		return fmt.Errorf("unixrpc: %s %s: %w: %w", op, method, context.DeadlineExceeded, err)
	}
	return fmt.Errorf("unixrpc: %s %s: %w", op, method, err)
}

// CallInto is Call followed by decoding the result into out.
func CallInto(ctx context.Context, socketPath, method string, params, out any) error {
	raw, err := Call(ctx, socketPath, method, params)
	if err != nil {
		return err
	}
	if out == nil || len(raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("unixrpc: decode result for %s: %w", method, err)
	}
	return nil
}
