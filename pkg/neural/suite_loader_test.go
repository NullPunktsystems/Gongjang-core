package neural

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"testing"
	"testing/fstest"
)

func TestEmbeddedSuite_LazyLoadSHA256GateAndRace(t *testing.T) {
	t.Parallel()

	ens := NewResNetEnsemble(ResNetConfig{
		Name:         "AirfoilTest-v1",
		Version:      "1.0.0",
		InputNames:   []string{"aoa", "mach", "re"},
		OutputNames:  []string{"cl", "cd"},
		HiddenDim:    8,
		NumBlocks:    1,
		EnsembleSize: 2,
		Seed:         42,
	})
	ens.Checkpoint.ValR2 = 0.994
	ens.Checkpoint.NumSamples = 1000
	gzBytes, err := ens.SaveResNetCheckpointGZ()
	if err != nil {
		t.Fatalf("SaveResNetCheckpointGZ: %v", err)
	}
	sum := sha256.Sum256(gzBytes)
	goodSHA := hex.EncodeToString(sum[:])

	memFS := fstest.MapFS{
		"weights/airfoil.json.gz": &fstest.MapFile{Data: gzBytes},
	}

	// 1. Fail-closed GateCheck blocks loading.
	errLocked := errors.New("locked in evaluation mode")
	locked := true
	suite := NewEmbeddedSuite(EmbeddedSuiteConfig[string]{
		FS:  memFS,
		Dir: "weights",
		Specs: []EmbeddedModelSpec[string]{
			{
				ID:             "airfoil",
				Domain:         "aero",
				Filename:       "airfoil.json.gz",
				ExpectedSHA256: goodSHA,
				InputDim:       3,
				OutputDim:      2,
			},
		},
		GateCheck: func() error {
			if locked {
				return errLocked
			}
			return nil
		},
	})

	if _, err := suite.Get("airfoil"); !errors.Is(err, errLocked) {
		t.Fatalf("expected GateCheck error while locked, got %v", err)
	}
	if st := suite.Status(); len(st) != 1 || st[0].Loaded {
		t.Fatalf("expected unloaded status while gated, got %+v", st)
	}

	// 2. Unlock and verify concurrent lazy loading + caching + Status metadata.
	locked = false
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := suite.Get("airfoil")
			if err != nil {
				t.Errorf("Get airfoil failed: %v", err)
				return
			}
			if got.Checkpoint.Name != "AirfoilTest-v1" {
				t.Errorf("unexpected checkpoint name %q", got.Checkpoint.Name)
			}
		}()
	}
	wg.Wait()

	st := suite.Status()
	if len(st) != 1 || !st[0].Loaded || st[0].Name != "AirfoilTest-v1" || st[0].ValR2 != 0.994 {
		t.Fatalf("unexpected loaded status: %+v", st)
	}

	// 3. SHA-256 mismatch is rejected.
	badSuite := NewEmbeddedSuite(EmbeddedSuiteConfig[string]{
		FS:  memFS,
		Dir: "weights",
		Specs: []EmbeddedModelSpec[string]{
			{
				ID:             "airfoil",
				Filename:       "airfoil.json.gz",
				ExpectedSHA256: "0000000000000000000000000000000000000000000000000000000000000000",
			},
		},
	})
	if _, err := badSuite.Get("airfoil"); err == nil {
		t.Fatalf("expected sha256 mismatch error")
	}
}
