// Package compute provides local GPU hardware probing (AMD RDNA4 Vulkan/ROCm,
// NVIDIA CUDA/Vulkan, Apple Metal), deterministic BackendAuto workload routing,
// and an embedded GLSL 450 Vulkan compute shader with safe headless CPU parity.
package compute

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// BackendKind selects the compute execution target for evolutionary optimization.
type BackendKind string

const (
	BackendAuto     BackendKind = "auto"
	BackendCPU      BackendKind = "cpu"
	BackendLocalGPU BackendKind = "local_gpu"
	BackendColabGPU BackendKind = "colab_gpu"
)

// AutoOffloadPolicy controls automatic hybrid routing between Local GPU, Colab GPU, and CPU.
type AutoOffloadPolicy struct {
	PreferLocalGPU            bool          `json:"prefer_local_gpu"`
	AutoEscalateWhenNoLocalGPU bool         `json:"auto_escalate_when_no_local_gpu"`
	ColabEscalationThreshold  int           `json:"colab_escalation_threshold"` // Workload score above which Colab GPU is preferred
	MinWorkloadForColab       int           `json:"min_workload_for_colab"`     // Minimum workload score to justify Colab VM spin-up
	MaxWallTime               time.Duration `json:"max_wall_time"`
	AutoStopOnFinish          bool          `json:"auto_stop_on_finish"`
	FallbackToCPUOnError      bool          `json:"fallback_to_cpu_on_error"`
}

// DefaultAutoOffloadPolicy returns sensible production defaults for hybrid workstation + Colab offload.
func DefaultAutoOffloadPolicy() AutoOffloadPolicy {
	return AutoOffloadPolicy{
		PreferLocalGPU:             true,
		AutoEscalateWhenNoLocalGPU: true,
		ColabEscalationThreshold:   1500,
		MinWorkloadForColab:        200,
		MaxWallTime:                15 * time.Minute,
		AutoStopOnFinish:           true,
		FallbackToCPUOnError:       true,
	}
}

// GPUProbe describes detected local GPU hardware and compute APIs.
type GPUProbe struct {
	Available   bool   `json:"available"`
	OS          string `json:"os"`
	Vendor      string `json:"vendor"`       // "AMD", "NVIDIA", "Intel", "Apple", ""
	DeviceName  string `json:"device_name"`  // e.g. "AMD Radeon RX 9060 XT"
	PCIID       string `json:"pci_id"`       // e.g. "0x1002:0x7590"
	VRAMBytes   uint64 `json:"vram_bytes"`   // Dedicated VRAM in bytes
	Vulkan      bool   `json:"vulkan"`       // Vulkan compute device available
	ROCm        bool   `json:"rocm"`         // AMD ROCm / HIP runtime available
	CUDA        bool   `json:"cuda"`         // NVIDIA CUDA runtime available
	Metal       bool   `json:"metal"`        // Apple Metal available
	GLSLCPath   string `json:"glslc_path"`   // Path to glslc shader compiler if installed
	ProbeNotes  string `json:"probe_notes"`  // Diagnostic summary
}

// RouteConfig captures the routing inputs for RouteCompute.
type RouteConfig struct {
	RequestedBackend BackendKind       `json:"requested_backend"`
	WorkloadScore    int               `json:"workload_score"` // PopSize * Generations * PartCostMultiplier
	Policy           AutoOffloadPolicy `json:"policy"`
}

// RouteDecision is the deterministic output of RouteCompute.
type RouteDecision struct {
	SelectedBackend BackendKind `json:"selected_backend"`
	Reason          string      `json:"reason"`
	WorkloadScore   int         `json:"workload_score"`
	Escalated       bool        `json:"escalated"`
}

// RouteCompute deterministically chooses the compute backend given the user config,
// local GPU probe, and Colab CLI availability.
func RouteCompute(cfg RouteConfig, probe GPUProbe, colabAvail bool) RouteDecision {
	policy := cfg.Policy
	if policy.ColabEscalationThreshold <= 0 {
		policy.ColabEscalationThreshold = DefaultAutoOffloadPolicy().ColabEscalationThreshold
	}
	if policy.MinWorkloadForColab <= 0 {
		policy.MinWorkloadForColab = DefaultAutoOffloadPolicy().MinWorkloadForColab
	}

	req := cfg.RequestedBackend
	if req == "" {
		req = BackendAuto
	}

	switch req {
	case BackendCPU:
		return RouteDecision{
			SelectedBackend: BackendCPU,
			Reason:          "explicitly requested local CPU backend",
			WorkloadScore:   cfg.WorkloadScore,
		}

	case BackendLocalGPU:
		if probe.Available {
			return RouteDecision{
				SelectedBackend: BackendLocalGPU,
				Reason:          fmt.Sprintf("explicitly requested local GPU (%s)", nonEmpty(probe.DeviceName, probe.Vendor)),
				WorkloadScore:   cfg.WorkloadScore,
			}
		}
		return RouteDecision{
			SelectedBackend: BackendCPU,
			Reason:          "local GPU requested but no Vulkan/ROCm/CUDA GPU detected; falling back to local CPU",
			WorkloadScore:   cfg.WorkloadScore,
		}

	case BackendColabGPU:
		if colabAvail {
			return RouteDecision{
				SelectedBackend: BackendColabGPU,
				Reason:          "explicitly requested Colab GPU offload via colab-cli",
				WorkloadScore:   cfg.WorkloadScore,
			}
		}
		if policy.FallbackToCPUOnError {
			return RouteDecision{
				SelectedBackend: BackendCPU,
				Reason:          "Colab GPU requested but colab-cli unavailable; falling back to local CPU",
				WorkloadScore:   cfg.WorkloadScore,
			}
		}
		return RouteDecision{
			SelectedBackend: BackendColabGPU,
			Reason:          "Colab GPU requested (colab-cli unavailable; strict mode without CPU fallback)",
			WorkloadScore:   cfg.WorkloadScore,
		}

	case BackendAuto:
		fallthrough
	default:
		// 1. Heavy workload exceeding escalation threshold -> escalate to Colab GPU if available.
		if cfg.WorkloadScore > policy.ColabEscalationThreshold && colabAvail {
			return RouteDecision{
				SelectedBackend: BackendColabGPU,
				Reason: fmt.Sprintf("auto-escalated to Colab GPU: workload score %d exceeds threshold %d",
					cfg.WorkloadScore, policy.ColabEscalationThreshold),
				WorkloadScore: cfg.WorkloadScore,
				Escalated:     true,
			}
		}
		// 2. Local GPU preferred and available -> use Local GPU.
		if policy.PreferLocalGPU && probe.Available {
			return RouteDecision{
				SelectedBackend: BackendLocalGPU,
				Reason: fmt.Sprintf("auto-routed to local GPU (%s, VRAM %.1f GiB) for workload score %d",
					nonEmpty(probe.DeviceName, probe.Vendor), float64(probe.VRAMBytes)/(1024*1024*1024), cfg.WorkloadScore),
				WorkloadScore: cfg.WorkloadScore,
			}
		}
		// 3. No local GPU -> escalate to Colab if policy permits and workload justifies VM spin-up.
		if !probe.Available && policy.AutoEscalateWhenNoLocalGPU && colabAvail && cfg.WorkloadScore >= policy.MinWorkloadForColab {
			return RouteDecision{
				SelectedBackend: BackendColabGPU,
				Reason: fmt.Sprintf("auto-escalated to Colab GPU: no local GPU available and workload score %d >= %d",
					cfg.WorkloadScore, policy.MinWorkloadForColab),
				WorkloadScore: cfg.WorkloadScore,
				Escalated:     true,
			}
		}
		// 4. If local GPU is available even when PreferLocalGPU is false (and Colab unavailable).
		if probe.Available {
			return RouteDecision{
				SelectedBackend: BackendLocalGPU,
				Reason:          fmt.Sprintf("auto-routed to local GPU (%s)", nonEmpty(probe.DeviceName, probe.Vendor)),
				WorkloadScore:   cfg.WorkloadScore,
			}
		}
		// 5. Clean deterministic CPU fallback.
		return RouteDecision{
			SelectedBackend: BackendCPU,
			Reason:          fmt.Sprintf("auto-routed to local CPU (workload score %d, local_gpu=%v, colab=%v)", cfg.WorkloadScore, probe.Available, colabAvail),
			WorkloadScore:   cfg.WorkloadScore,
		}
	}
}

// ProbeLocalGPU inspects the local machine for Vulkan/ROCm/CUDA/Metal GPU hardware.
// It is always non-blocking (bounded timeouts) and never panics on headless hosts.
func ProbeLocalGPU(ctx context.Context) GPUProbe {
	p := GPUProbe{
		OS: runtime.GOOS,
	}
	if glslc, err := exec.LookPath("glslc"); err == nil {
		p.GLSLCPath = glslc
	}

	switch runtime.GOOS {
	case "linux":
		probeLinuxDRM(&p)
		probeVulkanInfo(ctx, &p)
		probeROCmInfo(ctx, &p)
		probeNvidiaSMI(ctx, &p)
	case "darwin":
		probeDarwinMetal(ctx, &p)
	case "windows":
		probeVulkanInfo(ctx, &p)
		probeNvidiaSMI(ctx, &p)
	}

	if p.Vendor != "" || p.DeviceName != "" || p.Vulkan || p.ROCm || p.CUDA || p.Metal {
		p.Available = true
	}
	if p.ProbeNotes == "" {
		if p.Available {
			p.ProbeNotes = fmt.Sprintf("detected %s (%s)", nonEmpty(p.DeviceName, "GPU"), nonEmpty(p.Vendor, "unknown"))
		} else {
			p.ProbeNotes = "no local GPU detected (headless or CPU-only host)"
		}
	}
	return p
}

func probeLinuxDRM(p *GPUProbe) {
	cards, err := filepath.Glob("/sys/class/drm/card[0-9]*/device/vendor")
	if err != nil || len(cards) == 0 {
		return
	}
	for _, vendorPath := range cards {
		devDir := filepath.Dir(vendorPath)
		vRaw, err := os.ReadFile(vendorPath)
		if err != nil {
			continue
		}
		vendorHex := strings.TrimSpace(strings.ToLower(string(vRaw)))
		devHex := ""
		if dRaw, err := os.ReadFile(filepath.Join(devDir, "device")); err == nil {
			devHex = strings.TrimSpace(strings.ToLower(string(dRaw)))
		}
		var vram uint64
		if memRaw, err := os.ReadFile(filepath.Join(devDir, "mem_info_vram_total")); err == nil {
			if parsed, perr := strconv.ParseUint(strings.TrimSpace(string(memRaw)), 10, 64); perr == nil {
				vram = parsed
			}
		}

		vendorName := ""
		switch vendorHex {
		case "0x1002":
			vendorName = "AMD"
		case "0x10de":
			vendorName = "NVIDIA"
		case "0x8086":
			vendorName = "Intel"
		default:
			continue
		}

		// Prefer discrete GPU with highest VRAM (e.g. RX 9060 XT over integrated GPU)
		if p.Vendor == "" || vram > p.VRAMBytes {
			p.Vendor = vendorName
			p.PCIID = vendorHex
			if devHex != "" {
				p.PCIID = vendorHex + ":" + devHex
			}
			p.VRAMBytes = vram
			if p.DeviceName == "" {
				p.DeviceName = fmt.Sprintf("%s GPU (%s)", vendorName, p.PCIID)
			}
		}
	}
}

func runQuickCmd(ctx context.Context, timeout time.Duration, name string, args ...string) (string, bool) {
	path, err := exec.LookPath(name)
	if err != nil {
		return "", false
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, path, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return "", false
	}
	return out.String(), true
}

func probeVulkanInfo(ctx context.Context, p *GPUProbe) {
	out, ok := runQuickCmd(ctx, 2*time.Second, "vulkaninfo", "--summary")
	if !ok {
		return
	}
	for _, line := range strings.Split(out, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "deviceName") {
			parts := strings.SplitN(trim, "=", 2)
			if len(parts) == 2 {
				name := strings.TrimSpace(parts[1])
				if name != "" && !strings.Contains(strings.ToLower(name), "llvmpipe") {
					p.Vulkan = true
					p.DeviceName = name
					low := strings.ToLower(name)
					if strings.Contains(low, "amd") || strings.Contains(low, "radeon") {
						p.Vendor = "AMD"
					} else if strings.Contains(low, "nvidia") || strings.Contains(low, "geforce") || strings.Contains(low, "rtx") {
						p.Vendor = "NVIDIA"
					} else if strings.Contains(low, "intel") {
						p.Vendor = "Intel"
					}
				}
			}
		}
	}
}

func probeROCmInfo(ctx context.Context, p *GPUProbe) {
	out, ok := runQuickCmd(ctx, 2*time.Second, "rocminfo")
	if !ok {
		return
	}
	if strings.Contains(out, "Device Type:") && strings.Contains(out, "GPU") {
		p.ROCm = true
		if p.Vendor == "" {
			p.Vendor = "AMD"
		}
		for _, line := range strings.Split(out, "\n") {
			trim := strings.TrimSpace(line)
			if strings.HasPrefix(trim, "Marketing Name:") {
				name := strings.TrimSpace(strings.TrimPrefix(trim, "Marketing Name:"))
				if name != "" && !strings.Contains(strings.ToLower(name), "cpu") {
					p.DeviceName = name
					break
				}
			}
		}
	}
}

func probeNvidiaSMI(ctx context.Context, p *GPUProbe) {
	out, ok := runQuickCmd(ctx, 2*time.Second, "nvidia-smi", "--query-gpu=name,memory.total", "--format=csv,noheader,nounits")
	if !ok {
		return
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) == 0 || lines[0] == "" {
		return
	}
	parts := strings.Split(lines[0], ",")
	if len(parts) >= 1 {
		p.CUDA = true
		p.Vendor = "NVIDIA"
		p.DeviceName = strings.TrimSpace(parts[0])
	}
	if len(parts) >= 2 {
		if mib, err := strconv.ParseUint(strings.TrimSpace(parts[1]), 10, 64); err == nil {
			p.VRAMBytes = mib * 1024 * 1024
		}
	}
}

func probeDarwinMetal(ctx context.Context, p *GPUProbe) {
	out, ok := runQuickCmd(ctx, 2*time.Second, "system_profiler", "SPDisplaysDataType")
	if !ok {
		return
	}
	for _, line := range strings.Split(out, "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "Chipset Model:") {
			p.DeviceName = strings.TrimSpace(strings.TrimPrefix(trim, "Chipset Model:"))
			p.Vendor = "Apple"
			p.Metal = true
			break
		}
	}
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
