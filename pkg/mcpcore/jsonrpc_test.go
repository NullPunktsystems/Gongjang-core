package mcpcore

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
)

func TestCheckFinite(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		v       any
		wantErr bool
	}{
		{"finite", 1.5, false},
		{"nan", math.NaN(), true},
		{"inf32", float32(math.Inf(1)), true},
		{"nested ok", map[string]any{"a": []any{1.0, "x"}}, false},
		{"nested nan", map[string]any{"a": []any{1.0, map[string]any{"b": math.Inf(-1)}}}, true},
		{"float slice", []float64{1, math.NaN()}, true},
		{"float map", map[string]float64{"x": math.Inf(1)}, true},
		{"other", "text", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := CheckFinite(tt.v); (err != nil) != tt.wantErr {
				t.Fatalf("CheckFinite = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}

func TestTextAndErrorResult(t *testing.T) {
	t.Parallel()
	res, err := TextResult(map[string]any{"b": 2, "a": 1})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError || res.Content[0].Text != `{"a":1,"b":2}` {
		t.Fatalf("TextResult = %+v", res)
	}

	res, err = TextResult(map[string]any{"x": math.NaN()})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(res.Content[0].Text, ErrSolverNonFinite) {
		t.Fatalf("NaN result = %+v", res)
	}

	if _, err := TextResult(make(chan int)); err == nil {
		t.Fatal("unencodable payload accepted")
	}

	er := ErrorResult(&DomainError{Code: ErrNotFound, Message: "gone", Remediation: "retry"})
	var body struct {
		Error DomainError `json:"error"`
	}
	if err := json.Unmarshal([]byte(er.Content[0].Text), &body); err != nil {
		t.Fatal(err)
	}
	if !er.IsError || body.Error.Code != ErrNotFound || body.Error.Remediation != "retry" {
		t.Fatalf("ErrorResult = %+v", er)
	}
}

func TestErrorStrings(t *testing.T) {
	t.Parallel()
	if got := (&RPCError{Code: -1, Message: "m"}).Error(); got != "jsonrpc error -1: m" {
		t.Fatal(got)
	}
	if got := (&DomainError{Code: "C", Message: "m"}).Error(); got != "C: m" {
		t.Fatal(got)
	}
	var target *DomainError
	if !errors.As(error(&DomainError{Code: "C"}), &target) {
		t.Fatal("errors.As failed")
	}
}

func TestParseRequest(t *testing.T) {
	t.Parallel()
	tests := []struct {
		raw      string
		wantCode int
		notif    bool
	}{
		{`{"jsonrpc":"2.0","id":1,"method":"ping"}`, 0, false},
		{`{"jsonrpc":"2.0","method":"notifications/initialized"}`, 0, true},
		{`{"jsonrpc":"2.0","id":null,"method":"x"}`, 0, true},
		{`{bad`, CodeParseError, false},
		{`{"jsonrpc":"1.0","id":1,"method":"ping"}`, CodeInvalidRequest, false},
		{`{"jsonrpc":"2.0","id":1}`, CodeInvalidRequest, false},
	}
	for _, tt := range tests {
		req, resp := ParseRequest([]byte(tt.raw))
		if tt.wantCode != 0 {
			if resp == nil || resp.Error == nil || resp.Error.Code != tt.wantCode {
				t.Errorf("%s: resp = %+v, want code %d", tt.raw, resp, tt.wantCode)
			}
			continue
		}
		if resp != nil {
			t.Errorf("%s: unexpected error %+v", tt.raw, resp.Error)
			continue
		}
		if req.IsNotification() != tt.notif {
			t.Errorf("%s: IsNotification = %v", tt.raw, req.IsNotification())
		}
	}
}

func TestMarshalFrameFallback(t *testing.T) {
	t.Parallel()
	raw, err := marshalFrame(&Response{JSONRPC: "2.0", ID: json.RawMessage("3"), Result: math.NaN()})
	if err != nil {
		t.Fatal(err)
	}
	var resp Response
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Error == nil || resp.Error.Code != CodeInternalError || string(resp.ID) != "3" {
		t.Fatalf("fallback = %s", raw)
	}
	if _, err := marshalFrame(Notification{Params: math.NaN()}); err == nil {
		t.Fatal("non-response encode error swallowed")
	}
}

func TestRegistry(t *testing.T) {
	t.Parallel()
	r := NewRegistry()
	echo := func(_ context.Context, args json.RawMessage) (any, error) { return string(args), nil }
	if err := r.Register(ToolSpec{}, echo); err == nil {
		t.Fatal("empty name accepted")
	}
	if err := r.Register(ToolSpec{Name: "x"}, nil); err == nil {
		t.Fatal("nil handler accepted")
	}
	for _, n := range []string{"b", "a"} {
		if err := r.Register(ToolSpec{Name: n}, echo); err != nil {
			t.Fatal(err)
		}
	}
	list := r.List()
	if len(list) != 2 || list[0].Name != "a" || string(list[0].InputSchema) != `{"type":"object","properties":{}}` {
		t.Fatalf("List = %+v", list)
	}
	if !r.Has("a") || r.Has("zz") || r.Len() != 2 {
		t.Fatal("Has/Len mismatch")
	}
	if spec, ok := r.Spec("b"); !ok || spec.Name != "b" {
		t.Fatal("Spec lookup failed")
	}
	got, err := r.Call(context.Background(), "a", json.RawMessage(`{"k":1}`))
	if err != nil || got != `{"k":1}` {
		t.Fatalf("Call = %v, %v", got, err)
	}
	if _, err := r.Call(context.Background(), "zz", nil); err == nil {
		t.Fatal("unknown tool call succeeded")
	}
	if !r.Unregister("a") || r.Unregister("a") || r.Len() != 1 {
		t.Fatal("Unregister mismatch")
	}
}
