package humanaudit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

// Standard JSON-RPC 2.0 and Gongjang human-mode IPC error codes.
const (
	RPCErrParse          = -32700
	RPCErrInvalidRequest = -32600
	RPCErrMethodNotFound = -32601
	RPCErrInvalidParams  = -32602
	RPCErrInternal       = -32603
	RPCErrHumanDisabled  = -32010

	maxRPCBodyBytes       = 4 << 20
	maxHumanBatchSteps    = 64
	maxHumanDragSteps     = 200
	maxHumanScreenshotDim = 2560
	maxHumanScreenshotPx  = 2560 * 1440
)

// RPCRequest is a JSON-RPC 2.0 request envelope.
type RPCRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      any             `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// RPCError is a JSON-RPC 2.0 error object.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// RPCResponse is a JSON-RPC 2.0 response envelope.
type RPCResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *RPCError `json:"error,omitempty"`
}

// WidgetBounds describes one laid-out UI widget's screen-space rectangle for
// automated widget-bounds probes and layout audits.
type WidgetBounds struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Label       string `json:"label,omitempty"`
	MinX        int    `json:"min_x"`
	MinY        int    `json:"min_y"`
	MaxX        int    `json:"max_x"`
	MaxY        int    `json:"max_y"`
	Visible     bool   `json:"visible"`
	Interactive bool   `json:"interactive"`
}

// LayoutAuditFinding reports one geometric UI defect discovered by AuditLayoutBounds.
type LayoutAuditFinding struct {
	Rule     string `json:"rule"`
	WidgetID string `json:"widget_id"`
	Severity string `json:"severity"` // "ERROR" or "WARN"
	Message  string `json:"message"`
}

// LayoutAuditReport summarizes an automated UI geometry & overlap audit.
type LayoutAuditReport struct {
	Pass           bool                 `json:"pass"`
	ViewportWidth  int                  `json:"viewport_width"`
	ViewportHeight int                  `json:"viewport_height"`
	WidgetCount    int                  `json:"widget_count"`
	Findings       []LayoutAuditFinding `json:"findings"`
}

// AuditLayoutBounds checks visible WidgetBounds for clipping outside the
// viewport, degenerate zero-area boxes, and overlapping interactive controls.
func AuditLayoutBounds(widgets []WidgetBounds, viewW, viewH int) LayoutAuditReport {
	rep := LayoutAuditReport{
		Pass:           true,
		ViewportWidth:  viewW,
		ViewportHeight: viewH,
		WidgetCount:    len(widgets),
		Findings:       []LayoutAuditFinding{},
	}

	visibleInteractive := make([]WidgetBounds, 0, len(widgets))
	for _, w := range widgets {
		if !w.Visible {
			continue
		}
		if w.MaxX <= w.MinX || w.MaxY <= w.MinY {
			rep.Findings = append(rep.Findings, LayoutAuditFinding{
				Rule:     "ZERO_AREA",
				WidgetID: w.ID,
				Severity: "ERROR",
				Message:  fmt.Sprintf("widget %q has non-positive dimensions (%d,%d)-(%d,%d)", w.ID, w.MinX, w.MinY, w.MaxX, w.MaxY),
			})
			rep.Pass = false
			continue
		}
		if viewW > 0 && viewH > 0 && (w.MinX < 0 || w.MinY < 0 || w.MaxX > viewW || w.MaxY > viewH) {
			rep.Findings = append(rep.Findings, LayoutAuditFinding{
				Rule:     "CLIPPED_OUTSIDE_VIEWPORT",
				WidgetID: w.ID,
				Severity: "ERROR",
				Message:  fmt.Sprintf("widget %q bounds (%d,%d)-(%d,%d) exceed viewport %dx%d", w.ID, w.MinX, w.MinY, w.MaxX, w.MaxY, viewW, viewH),
			})
			rep.Pass = false
		}
		if w.Interactive {
			visibleInteractive = append(visibleInteractive, w)
		}
	}

	for i := 0; i < len(visibleInteractive); i++ {
		a := visibleInteractive[i]
		for j := i + 1; j < len(visibleInteractive); j++ {
			b := visibleInteractive[j]
			if rectsOverlap(a, b) {
				rep.Findings = append(rep.Findings, LayoutAuditFinding{
					Rule:     "INTERACTIVE_OVERLAP",
					WidgetID: a.ID + ":" + b.ID,
					Severity: "ERROR",
					Message:  fmt.Sprintf("interactive widgets %q and %q overlap", a.ID, b.ID),
				})
				rep.Pass = false
			}
		}
	}
	return rep
}

func rectsOverlap(a, b WidgetBounds) bool {
	return a.MinX < b.MaxX && a.MaxX > b.MinX && a.MinY < b.MaxY && a.MaxY > b.MinY
}

// AppHooks decouples the shared JSON-RPC human automation server from host
// applications (Aperture, Trace, Keel, Camber).
type AppHooks struct {
	AppName        string
	AllowHumanMCP  func() bool
	Driver         SyntheticDriver
	CameraSnapshot func() *CameraSnapshot
	ActiveTab      func() string
	SetTab         func(tab string) error
	SelectedIDs    func() []string
	DarkTheme      func() bool
	SetTheme       func(dark bool) error
	SendKey        func(keyName string, shift bool) error
	TypeText       func(text string) error
	SeekKeyframe   func(timeSec float64) error
	WidgetBounds   func() []WidgetBounds
	Metrics        func() map[string]any
	CustomAction   func(act HumanActionSpec) (ActionResult, error)
	RunAudit       func(ctx context.Context, params HumanAuditParams) (AuditReport, error)
	OnMutation     func()
}

// RPCHandler handles a single JSON-RPC 2.0 method.
type RPCHandler func(ctx context.Context, req RPCRequest) RPCResponse

// IPCServer serves JSON-RPC 2.0 human-interaction automation, screenshot,
// widget-bounds probe, and layout-audit commands for any Gongjang desktop app.
type IPCServer struct {
	hooks   AppHooks
	mu      sync.RWMutex
	methods map[string]RPCHandler
}

// NewIPCServer constructs an IPCServer wired to hooks.
func NewIPCServer(hooks AppHooks) *IPCServer {
	s := &IPCServer{
		hooks:   hooks,
		methods: make(map[string]RPCHandler),
	}
	s.methods["ide.human_interact"] = s.handleHumanInteract
	s.methods["ide.human_usability_audit"] = s.handleHumanAudit
	s.methods["ide.widget_bounds"] = s.handleWidgetBounds
	s.methods["ide.layout_audit"] = s.handleLayoutAudit
	s.methods["ide.screenshot"] = s.handleScreenshot
	return s
}

// RegisterMethod registers an additional host-specific JSON-RPC method.
func (s *IPCServer) RegisterMethod(method string, h RPCHandler) {
	method = strings.TrimSpace(method)
	if method == "" || h == nil {
		return
	}
	s.mu.Lock()
	s.methods[method] = h
	s.mu.Unlock()
}

// HandleRequest dispatches one parsed JSON-RPC 2.0 request.
func (s *IPCServer) HandleRequest(ctx context.Context, req RPCRequest) RPCResponse {
	if req.Method == "" {
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: RPCErrInvalidRequest, Message: "missing JSON-RPC method"},
		}
	}
	s.mu.RLock()
	h, ok := s.methods[req.Method]
	s.mu.RUnlock()
	if !ok {
		return RPCResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Error:   &RPCError{Code: RPCErrMethodNotFound, Message: fmt.Sprintf("unknown method %q", req.Method)},
		}
	}
	return h(ctx, req)
}

// ServeHTTP handles JSON-RPC 2.0 POST requests.
func (s *IPCServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		_ = json.NewEncoder(w).Encode(RPCResponse{
			JSONRPC: "2.0",
			Error:   &RPCError{Code: RPCErrInvalidRequest, Message: "POST required"},
		})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRPCBodyBytes+1))
	if err != nil || len(body) > maxRPCBodyBytes {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(RPCResponse{
			JSONRPC: "2.0",
			Error:   &RPCError{Code: RPCErrParse, Message: "invalid or oversized request body"},
		})
		return
	}
	var req RPCRequest
	if err := json.Unmarshal(body, &req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(RPCResponse{
			JSONRPC: "2.0",
			Error:   &RPCError{Code: RPCErrParse, Message: "malformed JSON: " + err.Error()},
		})
		return
	}
	resp := s.HandleRequest(r.Context(), req)
	_ = json.NewEncoder(w).Encode(resp)
}

func (s *IPCServer) humanEnabled() bool {
	return s.hooks.AllowHumanMCP != nil && s.hooks.AllowHumanMCP()
}

func (s *IPCServer) disabledError(id any) RPCResponse {
	app := s.hooks.AppName
	if strings.TrimSpace(app) == "" {
		app = "Gongjang"
	}
	return RPCResponse{
		JSONRPC: "2.0",
		ID:      id,
		Error: &RPCError{
			Code:    RPCErrHumanDisabled,
			Message: fmt.Sprintf("human-interaction MCP input injection is disabled on this %s instance; launch with --allow-human-mcp to opt in", app),
		},
	}
}

func (s *IPCServer) handleWidgetBounds(_ context.Context, req RPCRequest) RPCResponse {
	resp := RPCResponse{JSONRPC: "2.0", ID: req.ID}
	if !s.humanEnabled() {
		return s.disabledError(req.ID)
	}
	var bounds []WidgetBounds
	if s.hooks.WidgetBounds != nil {
		bounds = s.hooks.WidgetBounds()
	}
	if bounds == nil {
		bounds = []WidgetBounds{}
	}
	w, h := 0, 0
	if s.hooks.Driver != nil {
		w, h = s.hooks.Driver.ViewportSize()
	}
	resp.Result = map[string]any{
		"viewport_width":  w,
		"viewport_height": h,
		"widgets":         bounds,
	}
	return resp
}

func (s *IPCServer) handleLayoutAudit(_ context.Context, req RPCRequest) RPCResponse {
	resp := RPCResponse{JSONRPC: "2.0", ID: req.ID}
	if !s.humanEnabled() {
		return s.disabledError(req.ID)
	}
	var bounds []WidgetBounds
	if s.hooks.WidgetBounds != nil {
		bounds = s.hooks.WidgetBounds()
	}
	w, h := 0, 0
	if s.hooks.Driver != nil {
		w, h = s.hooks.Driver.ViewportSize()
	}
	resp.Result = AuditLayoutBounds(bounds, w, h)
	return resp
}
