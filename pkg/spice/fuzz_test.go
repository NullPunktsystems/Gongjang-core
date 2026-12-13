package spice

import (
	"encoding/binary"
	"fmt"
	"math"
	"testing"
)

func FuzzSpiceNetlistAndDC(f *testing.F) {
	f.Add([]byte("Variables:\n\t0\tv(1)\tvoltage\nValues:\n0\t1.5\n"), uint8(3))
	f.Add([]byte("* shorted vsource\nV1 1 0 DC 5\nV2 1 0 DC 10\n.end\n"), uint8(2))
	f.Add([]byte("* shell attack\n.shell id\n.end\n"), uint8(1))
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19}, uint8(6))
	f.Add([]byte{0xff, 0xff, 0xff, 0x7f, 0x00, 0x00, 0x80, 0x7f, 0x01, 0x02, 0x03, 0x04}, uint8(4))
	f.Add([]byte{}, uint8(0))

	f.Fuzz(func(t *testing.T, raw []byte, nElems uint8) {
		// 1. Fuzz netlist safety validator and ASCII raw parser (must never panic).
		s := string(raw)
		_ = validateNetlistSafety(s)
		_, vecs := parseASCIIRaw(s)
		for _, vs := range vecs {
			for _, v := range vs {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					t.Fatalf("parseASCIIRaw emitted non-finite value %v", v)
				}
			}
		}

		// 2. Build fuzzed circuit topology including degenerate/extreme/NaN/Inf values.
		count := int(nElems % 12)
		if count == 0 || len(raw) < 4 {
			return
		}
		c := NewCircuit("fuzz")
		c.AddModel(DefaultDiodeModel("D1"))
		c.AddModel(DefaultBJTModel("Q1", false))
		c.AddModel(DefaultMOSFETModel("M1", false))

		nodeNames := []string{"0", "n1", "n2", "n3", "n4", "float"}
		specialVals := []float64{
			0, -100, 1e-18, 1e-6, 1.0, 1000.0, 1e12, 1e30,
			math.NaN(), math.Inf(1), math.Inf(-1),
		}

		pos := 0
		nextByte := func() byte {
			b := raw[pos%len(raw)]
			pos++
			return b
		}

		for i := 0; i < count; i++ {
			kind := nextByte() % 10
			n0 := nodeNames[int(nextByte())%len(nodeNames)]
			n1 := nodeNames[int(nextByte())%len(nodeNames)]
			n2 := nodeNames[int(nextByte())%len(nodeNames)]
			n3 := nodeNames[int(nextByte())%len(nodeNames)]

			var val float64
			if nextByte()%3 == 0 {
				val = specialVals[int(nextByte())%len(specialVals)]
			} else {
				var buf [8]byte
				for k := range buf {
					buf[k] = nextByte()
				}
				val = math.Float64frombits(binary.LittleEndian.Uint64(buf[:]))
			}
			name := fmt.Sprintf("E%d", i)
			switch kind {
			case 0:
				c.AddResistor(name, n0, n1, val)
			case 1:
				c.AddCapacitor(name, n0, n1, val)
			case 2:
				c.AddInductor(name, n0, n1, val)
			case 3:
				c.AddVSource(name, n0, n1, val, 1.0)
			case 4:
				c.AddISource(name, n0, n1, val, 0)
			case 5:
				c.AddDiode(name, n0, n1, "D1")
			case 6:
				c.AddBJT(name, n0, n1, n2, "Q1")
			case 7:
				c.AddMOSFET(name, n0, n1, n2, "M1")
			case 8:
				c.Elements = append(c.Elements, Element{Name: name, Kind: ElemVCVS, Nodes: []string{n0, n1, n2, n3}, Value: val})
			case 9:
				c.Elements = append(c.Elements, Element{Name: name, Kind: ElemVCCS, Nodes: []string{n0, n1, n2, n3}, Value: val})
			}
		}

		dc, err := c.SolveDC()
		if err == nil && dc != nil {
			for node, v := range dc.NodeVoltages {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					t.Fatalf("SolveDC returned err==nil with non-finite V(%s)=%v", node, v)
				}
			}
			for br, cur := range dc.BranchCurrents {
				if math.IsNaN(cur) || math.IsInf(cur, 0) {
					t.Fatalf("SolveDC returned err==nil with non-finite I(%s)=%v", br, cur)
				}
			}
		}

		ac, acErr := c.SweepAC(ACSweepConfig{StartHz: 1000, StopHz: 1000, LinearPoints: 1})
		if acErr == nil && ac != nil {
			for node, mags := range ac.MagDB {
				for _, m := range mags {
					if math.IsNaN(m) || math.IsInf(m, 0) {
						t.Fatalf("SweepAC returned err==nil with non-finite MagDB(%s)=%v", node, m)
					}
				}
			}
		}
	})
}
