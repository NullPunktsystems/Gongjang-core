package projectingest

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const arduinoSketch = `#include <Wire.h>
#include <Servo.h>
void setup() {
  Wire.begin();
  pinMode(13, OUTPUT);
  analogWrite(9, 128);
}
void loop() { /* BMP390 and INA228 on bus, 16 MHz */ }
`

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEmbeddedRegistryLoads(t *testing.T) {
	r, err := DefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Languages) < 10 || len(r.Sensors) == 0 || len(r.PinPatterns) == 0 {
		t.Fatalf("registry underpopulated: %d langs", len(r.Languages))
	}
	if !r.IsRelevant("src/main.rs") || !r.IsRelevant("Cargo.toml") || r.IsRelevant("logo.png") {
		t.Fatal("relevance rules wrong")
	}
}

func TestLoadRegistryRejectsBadRules(t *testing.T) {
	bad := []string{
		`{`,
		`{"pin_patterns":[{"name":"x","regex":"(","pin_group":1}]}`,
		`{"pin_patterns":[{"name":"x","regex":"a(b)","pin_group":2}]}`,
		`{"languages":[{"extensions":[".x"]}]}`,
		`{"clock_regex":"no group"}`,
	}
	for i, b := range bad {
		if _, err := LoadRegistry([]byte(b)); err == nil {
			t.Errorf("case %d accepted", i)
		}
	}
}

func TestCustomRegistryDrivesDetection(t *testing.T) {
	reg, err := LoadRegistry([]byte(`{
	  "languages":[{"name":"fortran","extensions":[".f90"]}],
	  "sensors":[{"part_number":"ZZ9","kind":"Test","bus":"i2c","address":7,"keywords":["zz9"]}]
	}`))
	if err != nil {
		t.Fatal(err)
	}
	rep, err := IngestSnippet("a.f90", "call init_zz9()", Options{Registry: reg})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rep.Languages, []string{"fortran"}) || len(rep.Sensors) != 1 || rep.Sensors[0].Address != 7 {
		t.Fatalf("%+v", rep)
	}
}

func TestIngestDirectoryEmbeddedRust(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{
		"Cargo.toml":                  "[package]\nname = \"fc\"\n[dependencies]\nembassy-stm32 = \"0.1\"\n",
		"src/main.rs":                 "let spi = Spi::new(p.SPI1);\nlet led = p.PA5;\nlet imu = \"icm42688\";\n",
		"node_modules/pkg/ignored.py": "import machine",
		".git/config":                 "x",
		"docs/readme.md":              "not relevant",
	})
	rep, err := IngestDirectory(dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(rep.Languages, "rust") || !slices.Contains(rep.BuildSystems, "cargo") {
		t.Fatalf("lang/build: %v %v", rep.Languages, rep.BuildSystems)
	}
	if !slices.Contains(rep.Frameworks, "embassy-stm32") || rep.MCUFamily != "stm32h743" {
		t.Fatalf("framework/mcu: %v %q", rep.Frameworks, rep.MCUFamily)
	}
	if !slices.ContainsFunc(rep.Pins, func(p PinAssignment) bool { return p.Pin == "PA5" }) {
		t.Fatalf("pins: %+v", rep.Pins)
	}
	if len(rep.Sensors) != 1 || rep.Sensors[0].PartNumber != "ICM-42688-P" || rep.Sensors[0].Bus != "spi" {
		t.Fatalf("sensors: %+v", rep.Sensors)
	}
	if slices.Contains(rep.Languages, "python") {
		t.Fatal("skipped dir was scanned")
	}
	if rep.Confidence <= 0.5 {
		t.Fatalf("confidence %v", rep.Confidence)
	}
}

func TestIngestSnippetArduino(t *testing.T) {
	rep, err := IngestSnippet("sketch.ino", arduinoSketch, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.MCUFamily != "atmega328p" {
		t.Fatalf("mcu %q", rep.MCUFamily)
	}
	names := map[string]bool{}
	for _, p := range rep.Peripherals {
		names[p.Kind] = true
	}
	if !names["i2c"] || !names["pwm"] {
		t.Fatalf("peripherals: %+v", rep.Peripherals)
	}
	if len(rep.Sensors) != 2 {
		t.Fatalf("sensors: %+v", rep.Sensors)
	}
	if rep.ClockFreqMHz != 16 {
		t.Fatalf("clock %v", rep.ClockFreqMHz)
	}
	var pins []string
	for _, p := range rep.Pins {
		pins = append(pins, p.Pin)
	}
	if !slices.Equal(pins, []string{"D13", "D9"}) && !slices.Equal(pins, []string{"D9", "D13"}) {
		t.Fatalf("pins %v", pins)
	}
}

func TestCubeMXSignalPins(t *testing.T) {
	ioc := "Mcu.Name=STM32H743VITx\nPA9.Signal=USART1_TX\nPB6.Signal=I2C1_SCL\n"
	rep, err := IngestSnippet("board.ioc", ioc, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.MCUFamily != "stm32h743" || len(rep.Pins) != 2 {
		t.Fatalf("%q %+v", rep.MCUFamily, rep.Pins)
	}
	if !slices.Contains(rep.BuildSystems, "stm32cubemx") {
		t.Fatalf("build: %v", rep.BuildSystems)
	}
}

func TestDeterministicReport(t *testing.T) {
	a, _ := IngestSnippet("s.ino", arduinoSketch, Options{})
	for range 20 {
		b, _ := IngestSnippet("s.ino", arduinoSketch, Options{})
		if !slices.Equal(a.Languages, b.Languages) || !slices.EqualFunc(a.Pins, b.Pins, func(x, y PinAssignment) bool { return x == y }) {
			t.Fatal("report order unstable")
		}
	}
}

func TestDirectoryLimitsAndSymlinks(t *testing.T) {
	dir := t.TempDir()
	writeTree(t, dir, map[string]string{"a.py": "x", "b.py": "y", "c.py": "z"})
	if _, err := IngestDirectory(dir, Options{MaxFiles: 2}); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("file limit: %v", err)
	}
	writeTree(t, dir, map[string]string{"big.c": strings.Repeat("a", 100)})
	if _, err := IngestDirectory(dir, Options{MaxFileBytes: 50}); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("size limit: %v", err)
	}
	if err := os.Symlink("/etc/passwd", filepath.Join(dir, "link.py")); err == nil {
		if _, err := IngestDirectory(dir, Options{}); !errors.Is(err, ErrSymlinkRejected) {
			t.Fatalf("symlink: %v", err)
		}
	}
	deep := t.TempDir()
	writeTree(t, deep, map[string]string{"a/b/c/d/e.py": "x"})
	if _, err := IngestDirectory(deep, Options{MaxDepth: 3}); !errors.Is(err, ErrLimitExceeded) {
		t.Fatalf("depth: %v", err)
	}
	if _, err := IngestDirectory("", Options{}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("empty path: %v", err)
	}
	if _, err := IngestDirectory(filepath.Join(dir, "a.py"), Options{}); !errors.Is(err, ErrInvalidPath) {
		t.Fatalf("file as dir: %v", err)
	}
}

func makeZip(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestIngestZip(t *testing.T) {
	data := makeZip(t, map[string]string{
		"proj/main.py":         "import machine\nspi = machine.SPI(0)\nled = Pin(25)\n",
		"proj/platformio.ini":  "[env:pico]\nboard = pico\n",
		"proj/assets/logo.png": "binary",
	})
	rep, err := IngestZip(data, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.SourceKind != "zip" || rep.FilesScanned != 3 {
		t.Fatalf("%+v", rep)
	}
	if !slices.Contains(rep.Frameworks, "micropython") || rep.MCUFamily != "rp2040" {
		t.Fatalf("%v %q", rep.Frameworks, rep.MCUFamily)
	}
	if !slices.ContainsFunc(rep.Pins, func(p PinAssignment) bool { return p.Pin == "GP25" }) {
		t.Fatalf("pins %+v", rep.Pins)
	}
}

func TestZipRejectsHostileArchives(t *testing.T) {
	for _, name := range []string{"../evil.py", "/abs.py", "a/../../b.py", "C:/x.py", "a\\..\\b.py"} {
		if _, err := IngestZip(makeZip(t, map[string]string{name: "x"}), Options{}); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("%q: %v", name, err)
		}
	}
	bomb := makeZip(t, map[string]string{"data.bin": strings.Repeat("A", 1<<20)})
	if _, err := IngestZip(bomb, Options{MaxFileBytes: 1024}); !errors.Is(err, ErrLimitExceeded) {
		t.Errorf("bomb: %v", err)
	}
	if _, err := IngestZip(nil, Options{}); err == nil {
		t.Error("empty zip accepted")
	}
	if _, err := IngestZip([]byte("not a zip"), Options{}); err == nil {
		t.Error("garbage accepted")
	}
}

func TestSnippetValidation(t *testing.T) {
	if _, err := IngestSnippet("a.c", "   ", Options{}); err == nil {
		t.Error("blank snippet accepted")
	}
	if _, err := IngestSnippet("a.c", strings.Repeat("x", 100), Options{MaxFileBytes: 10}); !errors.Is(err, ErrLimitExceeded) {
		t.Error("oversize snippet accepted")
	}
	if _, err := IngestSnippet("..", "x", Options{}); err == nil {
		t.Error("bad name accepted")
	}
	rep, err := IngestSnippet("dir/sub/blob.c", "\x00\x01binary", Options{})
	if err != nil || len(rep.Languages) != 0 {
		t.Fatalf("binary content should be ignored: %v %+v", err, rep)
	}
}
