package backendprobe

import (
	"strings"
	"testing"
)

func TestSelectRenderBackendMatrix(t *testing.T) {
	okProbe := func(id string) BackendCapabilityReport {
		return BackendCapabilityReport{
			BackendID:         id,
			HardwareAvailable: true,
			DeviceName:        "TestGPU",
			MSAA:              4,
		}
	}
	failProbe := func(id string) BackendCapabilityReport {
		return BackendCapabilityReport{
			BackendID:         id,
			HardwareAvailable: false,
			Reason:            "no ICD",
		}
	}

	cases := []struct {
		name         string
		goos         string
		override     string
		probe        BackendProbeFunc
		wantSelected string
		wantHW       bool
		wantFallback bool
	}{
		{"linux_vulkan_ok", "linux", "", okProbe, RenderBackendVulkan, true, false},
		{"darwin_metal_ok", "darwin", "", okProbe, RenderBackendMetal, true, false},
		{"windows_d3d11_ok", "windows", "", okProbe, RenderBackendD3D11, true, false},
		{"linux_vulkan_fail", "linux", "", failProbe, RenderBackendSWRast, false, true},
		{"forced_swrast", "linux", "swrast", okProbe, RenderBackendSWRast, false, false},
		{"cross_os_metal_on_linux", "linux", "metal", okProbe, RenderBackendSWRast, false, true},
		{"unknown_override", "linux", "opengl", okProbe, RenderBackendSWRast, false, true},
		{"unsupported_os", "plan9", "", okProbe, RenderBackendSWRast, false, false},
		{"nil_probe_fallback", "linux", "", nil, RenderBackendSWRast, false, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sel := SelectRenderBackend(tc.goos, "amd64", tc.override, tc.probe)
			if sel.SelectedBackend != tc.wantSelected {
				t.Fatalf("SelectedBackend = %q, want %q", sel.SelectedBackend, tc.wantSelected)
			}
			if sel.HardwareAccelerated != tc.wantHW {
				t.Fatalf("HardwareAccelerated = %v, want %v", sel.HardwareAccelerated, tc.wantHW)
			}
			if sel.IsFallback != tc.wantFallback {
				t.Fatalf("IsFallback = %v, want %v", sel.IsFallback, tc.wantFallback)
			}
			if sel.StatusLabel == "" {
				t.Fatal("StatusLabel must not be empty")
			}
		})
	}
}

func TestMultiBackendProbeDispatch(t *testing.T) {
	mp := MultiBackendProbe{
		Vulkan: func() BackendCapabilityReport {
			return BackendCapabilityReport{BackendID: RenderBackendVulkan, HardwareAvailable: true, MSAA: 4}
		},
		Metal: func() BackendCapabilityReport {
			return BackendCapabilityReport{BackendID: RenderBackendMetal, HardwareAvailable: false, Reason: "not darwin"}
		},
	}
	if !mp.ProbeCapabilities("vk").HardwareAvailable {
		t.Fatal("expected vulkan alias to resolve")
	}
	if mp.ProbeCapabilities("d3d11").HardwareAvailable {
		t.Fatal("expected unlinked d3d11 to be unavailable")
	}
	if !strings.Contains(mp.ProbeCapabilities("d3d11").Reason, "not linked") {
		t.Fatalf("unexpected reason: %q", mp.ProbeCapabilities("d3d11").Reason)
	}
}

func TestPackagingManifestForTarget(t *testing.T) {
	spec := PackagingAppSpec{
		AppName:            "VectorStudio",
		Vendor:             "Nullpunkt Systems",
		BundleID:           "systems.nullpunkt.vectorstudio",
		Executable:         "vectorstudio",
		GenericName:        "Parametric Engineering CAD IDE",
		PrimaryProjectExt:  ".npproj",
		PrimaryProjectUTI:  "systems.nullpunkt.vectorstudio.project",
		RequiredExtensions: []string{".npproj", ".step"},
		Associations: []FileAssociationSpec{
			{
				Extension:   ".npproj",
				MIMEType:    "application/vnd.nullpunkt.project",
				UTIType:     "systems.nullpunkt.vectorstudio.project",
				Role:        "Editor",
				Description: "Nullpunkt Project",
			},
			{
				Extension:   ".step",
				MIMEType:    "model/step",
				UTIType:     "systems.nullpunkt.vectorstudio.step",
				Role:        "Viewer",
				Description: "ISO 10303-21 STEP CAD Geometry",
			},
		},
	}

	for _, targetOS := range []string{"linux", "darwin", "windows"} {
		m, err := PackagingManifestForTarget(spec, targetOS, "amd64", "v1.2.3")
		if err != nil {
			t.Fatalf("PackagingManifestForTarget(%s): %v", targetOS, err)
		}
		if m.Version != "1.2.3" {
			t.Fatalf("Version = %q, want 1.2.3", m.Version)
		}
		if targetOS == "windows" && m.Executable != "vectorstudio.exe" {
			t.Fatalf("windows Executable = %q, want vectorstudio.exe", m.Executable)
		}
	}

	if _, err := PackagingManifestForTarget(spec, "linux", "mips", "1.0.0"); err == nil {
		t.Fatal("expected unsupported arch error")
	}
	if _, err := PackagingManifestForTarget(spec, "solaris", "amd64", "1.0.0"); err == nil {
		t.Fatal("expected unsupported OS error")
	}
}

func BenchmarkSelectRenderBackend(b *testing.B) {
	probe := func(id string) BackendCapabilityReport {
		return BackendCapabilityReport{
			BackendID:         id,
			HardwareAvailable: true,
			DeviceName:        "BenchmarkGPU",
			MSAA:              4,
		}
	}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		_ = SelectRenderBackend("linux", "amd64", "", probe)
	}
}
