package fastjson

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type nestedPayload struct {
	ID       string             `json:"id"`
	Version  int                `json:"version"`
	Active   bool               `json:"active"`
	HTML     string             `json:"html"`
	Unicode  string             `json:"unicode"`
	OmitZero string             `json:"omit_zero,omitempty"`
	Metrics  map[string]float64 `json:"metrics"`
	Tags     []string           `json:"tags"`
	Raw      json.RawMessage    `json:"raw,omitempty"`
	Items    []nestedItem       `json:"items"`
}

type nestedItem struct {
	Name   string    `json:"name"`
	Coords [3]float64 `json:"coords"`
	Flags  uint32    `json:"flags"`
}

func makeSamplePayload(nItems int) nestedPayload {
	items := make([]nestedItem, nItems)
	for i := range items {
		items[i] = nestedItem{
			Name:   fmt.Sprintf("component_%04d", i),
			Coords: [3]float64{float64(i) * 1.25, -float64(i) * 0.5, 42.125},
			Flags:  uint32(i % 16),
		}
	}
	return nestedPayload{
		ID:      "np-doc-001",
		Version: 7,
		Active:  true,
		HTML:    `<script>a < b & c > d</script>`,
		Unicode: "산토끼 Nullpunkt Ω±0.01mm 日本語 🚀",
		Metrics: map[string]float64{
			"alpha": 0.9942,
			"beta":  -12.5,
			"gamma": 1024.75,
		},
		Tags:  []string{"cad", "mesh", "industrial"},
		Raw:   json.RawMessage(`{"nested":[1,2,3]}`),
		Items: items,
	}
}

func TestEquivalenceWithStdlib(t *testing.T) {
	in := makeSamplePayload(16)

	stdBytes, err := json.Marshal(in)
	if err != nil {
		t.Fatalf("stdlib Marshal: %v", err)
	}
	fastBytes, err := Marshal(in)
	if err != nil {
		t.Fatalf("fastjson Marshal: %v", err)
	}
	if !bytes.Equal(stdBytes, fastBytes) {
		t.Fatalf("Marshal mismatch:\nstdlib:   %s\nfastjson: %s", stdBytes, fastBytes)
	}

	stdIndent, err := json.MarshalIndent(in, "", "  ")
	if err != nil {
		t.Fatalf("stdlib MarshalIndent: %v", err)
	}
	fastIndent, err := MarshalIndent(in, "", "  ")
	if err != nil {
		t.Fatalf("fastjson MarshalIndent: %v", err)
	}
	if !bytes.Equal(stdIndent, fastIndent) {
		t.Fatalf("MarshalIndent mismatch")
	}

	var outStd, outFast, outStr, outFastest nestedPayload
	if err := json.Unmarshal(stdBytes, &outStd); err != nil {
		t.Fatalf("stdlib Unmarshal: %v", err)
	}
	if err := Unmarshal(fastBytes, &outFast); err != nil {
		t.Fatalf("fastjson Unmarshal: %v", err)
	}
	if err := UnmarshalString(string(fastBytes), &outStr); err != nil {
		t.Fatalf("fastjson UnmarshalString: %v", err)
	}
	fBytes, err := MarshalFast(in)
	if err != nil {
		t.Fatalf("fastjson MarshalFast: %v", err)
	}
	if err := UnmarshalFast(fBytes, &outFastest); err != nil {
		t.Fatalf("fastjson UnmarshalFast: %v", err)
	}
	if !reflect.DeepEqual(outStd, outFast) {
		t.Fatalf("Unmarshal mismatch: got %+v, want %+v", outFast, outStd)
	}
	if !reflect.DeepEqual(outStd, outStr) {
		t.Fatalf("UnmarshalString mismatch")
	}
	if !reflect.DeepEqual(outStd, outFastest) {
		t.Fatalf("MarshalFast/UnmarshalFast roundtrip mismatch")
	}
}

func TestNaNInfAndMalformedRejection(t *testing.T) {
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := Marshal(bad); err == nil {
			t.Fatalf("Marshal(%v) succeeded, want error", bad)
		}
		if _, err := MarshalFast(bad); err == nil {
			t.Fatalf("MarshalFast(%v) succeeded, want error", bad)
		}
	}

	malformed := []string{
		"",
		"{",
		`{"a": }`,
		`{"a": [1, 2,]}`,
		`{"a": NaN}`,
		`{"a": "unterminated}`,
		`[1 2 3]`,
	}
	for _, s := range malformed {
		b := []byte(s)
		if Valid(b) != json.Valid(b) {
			t.Fatalf("Valid(%q) = %v, stdlib = %v", s, Valid(b), json.Valid(b))
		}
		var dst any
		if err := Unmarshal(b, &dst); err == nil {
			t.Fatalf("Unmarshal(%q) succeeded, want error", s)
		}
	}
}

func TestStreamEncoderDecoderAndBufferPool(t *testing.T) {
	in := makeSamplePayload(4)
	var buf bytes.Buffer
	enc := NewEncoder(&buf)
	enc.SetIndent("", "  ")
	if err := enc.Encode(in); err != nil {
		t.Fatalf("Encode: %v", err)
	}
	var stdBuf bytes.Buffer
	stdEnc := json.NewEncoder(&stdBuf)
	stdEnc.SetIndent("", "  ")
	if err := stdEnc.Encode(in); err != nil {
		t.Fatalf("stdlib Encode: %v", err)
	}
	dec := NewDecoder(strings.NewReader(buf.String()))
	var out, stdOut nestedPayload
	if err := dec.Decode(&out); err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if err := json.NewDecoder(strings.NewReader(stdBuf.String())).Decode(&stdOut); err != nil {
		t.Fatalf("stdlib Decode: %v", err)
	}
	if !reflect.DeepEqual(stdOut, out) {
		t.Fatalf("Encoder/Decoder mismatch:\ngot:  %+v\nwant: %+v", out, stdOut)
	}

	b1, err := MarshalToBuffer(in)
	if err != nil {
		t.Fatalf("MarshalToBuffer: %v", err)
	}
	if !Valid(b1.Bytes()) {
		t.Fatal("MarshalToBuffer produced invalid JSON")
	}
	PutBuffer(b1)

	b2, err := MarshalFastToBuffer(in)
	if err != nil {
		t.Fatalf("MarshalFastToBuffer: %v", err)
	}
	if !Valid(b2.Bytes()) {
		t.Fatal("MarshalFastToBuffer produced invalid JSON")
	}
	PutBuffer(b2)
}

func TestConcurrentRace(t *testing.T) {
	in := makeSamplePayload(32)
	raw, err := Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 40; i++ {
				b, err := Marshal(in)
				if err != nil {
					t.Errorf("Marshal: %v", err)
					return
				}
				var out nestedPayload
				if err := Unmarshal(b, &out); err != nil {
					t.Errorf("Unmarshal: %v", err)
					return
				}
				if !Valid(raw) {
					t.Errorf("Valid returned false")
					return
				}
				pb, err := MarshalFastToBuffer(in)
				if err != nil {
					t.Errorf("MarshalFastToBuffer: %v", err)
					return
				}
				PutBuffer(pb)
			}
		}()
	}
	wg.Wait()
}

func BenchmarkMarshalStdlib(b *testing.B) {
	in := makeSamplePayload(200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := json.Marshal(in); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMarshalFastJSON(b *testing.B) {
	in := makeSamplePayload(200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := Marshal(in); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkMarshalFastest(b *testing.B) {
	in := makeSamplePayload(200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := MarshalFast(in); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnmarshalStdlib(b *testing.B) {
	in := makeSamplePayload(200)
	raw, err := json.Marshal(in)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var out nestedPayload
		if err := json.Unmarshal(raw, &out); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnmarshalFastJSON(b *testing.B) {
	in := makeSamplePayload(200)
	raw, err := Marshal(in)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var out nestedPayload
		if err := Unmarshal(raw, &out); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkUnmarshalFastest(b *testing.B) {
	in := makeSamplePayload(200)
	raw, err := MarshalFast(in)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		var out nestedPayload
		if err := UnmarshalFast(raw, &out); err != nil {
			b.Fatal(err)
		}
	}
}
