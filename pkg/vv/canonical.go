package vv

import (
	"bytes"
	"encoding/json"
	"math"
	"sort"
)

// ProvenanceHash identifies a deterministic solver execution (e.g. "prov:<sha256>").
type ProvenanceHash string

// SolverDiagnostics is the standardized convergence and numerical health report
// attached to V&V cases.
type SolverDiagnostics struct {
	Converged      bool           `json:"converged"`
	Iterations     int            `json:"iterations"`
	FinalResidual  float64        `json:"final_residual"`
	CondEst        float64        `json:"cond_est,omitempty"`
	ElapsedNs      int64          `json:"elapsed_ns"`
	ProvenanceHash ProvenanceHash `json:"provenance_hash"`
	Warnings       []string       `json:"warnings,omitempty"`
}

// CanonicalJSON serializes any Go value to deterministic compact JSON with sorted
// object keys and normalized -0.0 -> 0.0 numbers (RFC 8785 compatible subset).
func CanonicalJSON(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var generic any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&generic); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := writeCanonical(&buf, generic); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeCanonical(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case nil:
		buf.WriteString("null")
	case bool:
		if x {
			buf.WriteString("true")
		} else {
			buf.WriteString("false")
		}
	case string:
		b, err := json.Marshal(x)
		if err != nil {
			return err
		}
		buf.Write(b)
	case json.Number:
		f, err := x.Float64()
		if err != nil {
			buf.WriteString(x.String())
			return nil
		}
		if f == 0 {
			buf.WriteByte('0')
			return nil
		}
		if math.Trunc(f) == f && math.Abs(f) < 1e15 {
			buf.WriteString(x.String())
			return nil
		}
		b, err := json.Marshal(f)
		if err != nil {
			return err
		}
		buf.Write(b)
	case []any:
		buf.WriteByte('[')
		for i, elem := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonical(buf, elem); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			kb, _ := json.Marshal(k)
			buf.Write(kb)
			buf.WriteByte(':')
			if err := writeCanonical(buf, x[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return err
		}
		buf.Write(b)
	}
	return nil
}
