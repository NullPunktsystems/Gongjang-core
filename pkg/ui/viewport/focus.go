package viewport

import (
	"math"
	"sync"
	"time"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
	"github.com/NullPunktsystems/Gongjang-core/pkg/render/camera"
)

const (
	// FocusDimTargetAlpha is the subtle studio ghost opacity applied to non-focused
	// parts while Part Focus Isolation is active.
	FocusDimTargetAlpha float32 = 0.08

	// FocusGlideDuration is the default easeOutCubic camera and opacity glide duration.
	FocusGlideDuration = 350 * time.Millisecond
)

// FocusTarget describes a 3D entity to isolate and frame.
type FocusTarget struct {
	BBox      math3d.BBox3
	CompID    uint32
	SymCompID uint32
	ItemID    string
	Label     string
	// Aspect is the viewport width/height aspect ratio used by FitBBoxAspect.
	// Values <= 0.05 default to 1.0.
	Aspect float64
}

// FocusSnapshot is an immutable snapshot of a FocusController's state.
type FocusSnapshot struct {
	Active       bool
	Exiting      bool
	CompID       uint32
	SymCompID    uint32
	ItemID       string
	Label        string
	DimAlpha     float32
	Animating    bool
	ReturnCamera camera.State
}

// FocusController manages smooth easeOutCubic camera glides and dim-ghost part
// focus isolation (F-key focus / Esc unfocus) in a concurrency-safe state machine.
type FocusController struct {
	mu          sync.Mutex
	active      bool
	exiting     bool
	compID      uint32
	symCompID   uint32
	itemID      string
	label       string
	dimAlpha    float32
	returnCam   camera.State
	camStart    camera.State
	camTarget   camera.State
	alphaStart  float32
	alphaTarget float32
	animStart   time.Time
	animDur     time.Duration
	animating   bool
	initialized bool
}

// NewFocusController constructs an idle FocusController with full opacity (1.0).
func NewFocusController() *FocusController {
	return &FocusController{dimAlpha: 1.0, initialized: true}
}

func (f *FocusController) initLocked() {
	if !f.initialized {
		f.dimAlpha = 1.0
		f.initialized = true
	}
}

// Snapshot returns a race-free snapshot of the current focus state.
func (f *FocusController) Snapshot() FocusSnapshot {
	if f == nil {
		return FocusSnapshot{DimAlpha: 1.0}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.initLocked()
	return FocusSnapshot{
		Active:       f.active,
		Exiting:      f.exiting,
		CompID:       f.compID,
		SymCompID:    f.symCompID,
		ItemID:       f.itemID,
		Label:        f.label,
		DimAlpha:     f.dimAlpha,
		Animating:    f.animating,
		ReturnCamera: f.returnCam,
	}
}

// Active reports whether focus isolation is currently active (and not gliding out).
func (f *FocusController) Active() bool {
	if f == nil {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.active && !f.exiting
}

// Animating reports whether a focus or unfocus camera glide is currently running.
func (f *FocusController) Animating() bool {
	if f == nil {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.animating
}

// FocusWithAspect begins a smooth easeOutCubic glide from curCam to frame
// target using FitBBoxAspect for the given viewport width/height aspect ratio.
func (f *FocusController) FocusWithAspect(curCam camera.State, target FocusTarget, aspect float64, now time.Time) bool {
	target.Aspect = aspect
	return f.Focus(curCam, target, now)
}

// Focus begins a smooth easeOutCubic glide from curCam to frame target while
// dimming non-focused geometry to FocusDimTargetAlpha.
func (f *FocusController) Focus(curCam camera.State, target FocusTarget, now time.Time) bool {
	if f == nil || target.BBox.IsEmpty() || (target.CompID == 0 && target.ItemID == "") {
		return false
	}
	diag := target.BBox.Max.Sub(target.BBox.Min).Norm()
	if math.IsNaN(diag) || math.IsInf(diag, 0) {
		return false
	}
	aspect := target.Aspect
	if !(aspect > 0.05) || math.IsInf(aspect, 0) {
		aspect = 1.0
	}
	targetCam := curCam
	targetCam.FitBBoxAspect(target.BBox, aspect)

	f.mu.Lock()
	defer f.mu.Unlock()
	f.initLocked()
	if !f.active {
		f.returnCam = curCam
		f.dimAlpha = 1.0
	}
	f.active = true
	f.exiting = false
	f.compID = target.CompID
	f.symCompID = target.SymCompID
	f.itemID = target.ItemID
	f.label = target.Label
	f.camStart = curCam
	f.camTarget = targetCam
	f.alphaStart = f.dimAlpha
	f.alphaTarget = FocusDimTargetAlpha
	f.animStart = now
	f.animDur = FocusGlideDuration
	f.animating = true
	return true
}

// Unfocus begins a smooth glide from curCam back to the saved pre-focus pose
// while restoring full opacity (1.0). Returns false if focus is not active.
func (f *FocusController) Unfocus(curCam camera.State, now time.Time) bool {
	if f == nil {
		return false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.initLocked()
	if !f.active || f.exiting {
		return false
	}
	f.exiting = true
	f.camStart = curCam
	f.camTarget = f.returnCam
	f.alphaStart = f.dimAlpha
	f.alphaTarget = 1.0
	f.animStart = now
	f.animDur = FocusGlideDuration
	f.animating = true
	return true
}

// StopGlide cancels any in-progress camera glide while keeping the current
// camera pose (e.g. when the user starts orbiting manually).
func (f *FocusController) StopGlide() {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.animating {
		return
	}
	f.animating = false
	if f.exiting {
		f.active = false
		f.exiting = false
		f.compID = 0
		f.symCompID = 0
		f.itemID = ""
		f.label = ""
		f.dimAlpha = 1.0
	} else if f.active {
		f.dimAlpha = FocusDimTargetAlpha
	}
}

// Step advances any active focus/unfocus glide to now. It returns the
// interpolated camera, whether the camera changed, and whether the animation
// is still running.
func (f *FocusController) Step(now time.Time) (nextCam camera.State, updated bool, stillAnimating bool) {
	if f == nil {
		return camera.State{}, false, false
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.animating {
		return camera.State{}, false, false
	}
	durSec := f.animDur.Seconds()
	if durSec <= 1e-6 {
		durSec = FocusGlideDuration.Seconds()
	}
	u := now.Sub(f.animStart).Seconds() / durSec
	if u < 0 {
		u = 0
	}
	done := u >= 1.0
	if done {
		u = 1.0
	}
	inv := 1.0 - u
	ease := 1.0 - inv*inv*inv

	nextCam = LerpCameraState(f.camStart, f.camTarget, ease)
	f.dimAlpha = f.alphaStart + float32(ease)*(f.alphaTarget-f.alphaStart)

	if done {
		nextCam = f.camTarget
		f.dimAlpha = f.alphaTarget
		f.animating = false
		if f.exiting {
			f.active = false
			f.exiting = false
			f.compID = 0
			f.symCompID = 0
			f.itemID = ""
			f.label = ""
			f.dimAlpha = 1.0
		}
	}
	return nextCam, true, f.animating
}

// LerpCameraState smoothly interpolates between two camera poses using
// shortest-arc angular interpolation for yaw.
func LerpCameraState(a, b camera.State, t float64) camera.State {
	out := b
	out.Target = math3d.Vec3{
		X: a.Target.X + (b.Target.X-a.Target.X)*t,
		Y: a.Target.Y + (b.Target.Y-a.Target.Y)*t,
		Z: a.Target.Z + (b.Target.Z-a.Target.Z)*t,
	}
	dYaw := math.Mod(b.YawRad-a.YawRad+math.Pi, 2*math.Pi)
	if dYaw < 0 {
		dYaw += 2 * math.Pi
	}
	dYaw -= math.Pi
	out.YawRad = a.YawRad + dYaw*t
	out.PitchRad = a.PitchRad + (b.PitchRad-a.PitchRad)*t
	out.Distance = a.Distance + (b.Distance-a.Distance)*t
	out.OrthoHalfH = a.OrthoHalfH + (b.OrthoHalfH-a.OrthoHalfH)*t
	out.FOVDeg = a.FOVDeg + (b.FOVDeg-a.FOVDeg)*t
	return out
}
