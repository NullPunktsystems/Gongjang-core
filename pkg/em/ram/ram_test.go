package ram

import (
	"math"
	"math/cmplx"
	"sync"
	"testing"
)

func TestPECReflection(t *testing.T) {
	pec := PEC()
	for _, thetaDeg := range []float64{0, 20, 45, 70} {
		resp := pec.Evaluate(10e9, thetaDeg*math.Pi/180.0)
		if math.Abs(cmplx.Abs(resp.RTE)-1.0) > 1e-12 {
			t.Fatalf("PEC |R_TE| at %v deg = %g, want 1", thetaDeg, cmplx.Abs(resp.RTE))
		}
		if math.Abs(cmplx.Abs(resp.RTM)-1.0) > 1e-12 {
			t.Fatalf("PEC |R_TM| at %v deg = %g, want 1", thetaDeg, cmplx.Abs(resp.RTM))
		}
		if math.Abs(resp.ReflectAvgDB) > 1e-9 {
			t.Fatalf("PEC reflection dB = %g, want 0", resp.ReflectAvgDB)
		}
		if real(resp.RTE) > -0.999999 || real(resp.RTM) < 0.999999 {
			t.Fatalf("PEC Fresnel sign convention violated: R_TE=%v R_TM=%v", resp.RTE, resp.RTM)
		}
	}
}

func TestSalisburyScreenQuarterWaveNull(t *testing.T) {
	// Analytical V&V: Exact Salisbury Screen quarter-wave null at design frequency (>20 dB reduction, theoretically -inf dB).
	f0 := 10e9
	s := SalisburyScreen(f0, 1.0)
	resp := s.Evaluate(f0, 0)
	if resp.ReflectAvgDB > -40.0 {
		t.Fatalf("Salisbury screen at f0=10GHz gave %.2f dB, want < -40 dB (exact quarter-wave null)", resp.ReflectAvgDB)
	}
	// Away from f0 (at 2*f0, half-wave spacer shorts out resistive sheet -> 0 dB reflection!)
	resp2 := s.Evaluate(2*f0, 0)
	if math.Abs(resp2.ReflectAvgDB) > 1e-6 {
		t.Fatalf("Salisbury screen at 2*f0 should return ~0 dB (half-wave short), got %.4f dB", resp2.ReflectAvgDB)
	}
}

func TestJaumannAndBroadbandRAM(t *testing.T) {
	jaumann := JaumannAbsorber(10e9, 3)
	for _, fGHz := range []float64{6.0, 8.0, 10.0, 12.0, 14.0} {
		r := jaumann.Evaluate(fGHz*1e9, 0)
		if r.ReflectAvgDB > -10.0 {
			t.Errorf("Jaumann 3-layer at %.1f GHz = %.2f dB, want < -10 dB", fGHz, r.ReflectAvgDB)
		}
	}

	stealth := BroadbandStealthRAM()
	rX := stealth.Evaluate(10e9, 0)
	if rX.ReflectAvgDB > -10.0 {
		t.Errorf("BroadbandStealthRAM at 10 GHz = %.2f dB, want < -10 dB", rX.ReflectAvgDB)
	}

	cip := CarbonylIronRAM(0.0018)
	rCIP := cip.Evaluate(10e9, 0)
	if rCIP.ReflectAvgDB > -6.0 {
		t.Errorf("CarbonylIronRAM at 10 GHz = %.2f dB, want < -6 dB", rCIP.ReflectAvgDB)
	}
}

func TestQuartzRadomeAndITOCanopyPassivity(t *testing.T) {
	radome := QuartzRadome(10e9)
	resp := radome.Evaluate(10e9, 30.0*math.Pi/180.0)
	if resp.InsertLossDB > 0.5 || resp.InsertLossDB < 0 {
		t.Fatalf("Quartz half-wave radome insertion loss at 10GHz, 30deg = %.3f dB, want in [0, 0.5]", resp.InsertLossDB)
	}
	// Verify passivity: |R|^2 + |T|^2 <= 1 + 1e-12
	pTE := math.Pow(cmplx.Abs(resp.RTE), 2) + math.Pow(cmplx.Abs(resp.TTE), 2)
	pTM := math.Pow(cmplx.Abs(resp.RTM), 2) + math.Pow(cmplx.Abs(resp.TTM), 2)
	if pTE > 1.0+1e-10 || pTM > 1.0+1e-10 {
		t.Fatalf("Passivity violated: TE=%g TM=%g", pTE, pTM)
	}
	bse := radome.RadomeBoresightErrorRad(10e9, 30.0*math.Pi/180.0, 0.75)
	if bse <= 0 || bse > 0.05 {
		t.Fatalf("Radome boresight error = %.6f rad, expected realistic milliradian value", bse)
	}

	canopy := ITOGoldCanopy()
	cResp := canopy.Evaluate(10e9, 20.0*math.Pi/180.0)
	if cResp.InsertLossDB < 15.0 {
		t.Fatalf("ITO/Gold canopy shielding loss = %.2f dB, want >= 15 dB", cResp.InsertLossDB)
	}
}

func TestBandClassification(t *testing.T) {
	if got := BandForFreq(10e9); got != BandX {
		t.Fatalf("BandForFreq(10GHz) = %s, want X", got)
	}
	if got := BandForFreq(150e6); got != BandVHF {
		t.Fatalf("BandForFreq(150MHz) = %s, want VHF", got)
	}
	if got := BandForFreq(3.0e9); got != BandS {
		t.Fatalf("BandForFreq(3GHz) = %s, want S", got)
	}
}

func TestConcurrentPresetStacksIsolatedLayers(t *testing.T) {
	t.Parallel()

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			thick := 0.001 + 0.0002*float64(idx)
			s := CarbonylIronRAM(thick)
			if s.Layers[0].ThicknessM != thick {
				t.Errorf("CarbonylIronRAM ThicknessM = %g, want %g", s.Layers[0].ThicknessM, thick)
			}
			_ = BroadbandStealthRAM().Evaluate(10e9, 0.2)
		}(i)
	}
	wg.Wait()
}
