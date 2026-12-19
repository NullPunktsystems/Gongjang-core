package workbench_test

import (
	"sync"
	"testing"

	"github.com/NullPunktsystems/santokki/io/input"
	"github.com/NullPunktsystems/santokki/io/key"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/widget"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/workbench"
)

func TestShellTextInputFocusTracking(t *testing.T) {
	th := theme.New()
	sh := workbench.New(workbench.ShellConfig{})
	var router input.Router
	var ops op.Ops
	var ed widget.Editor
	ed.SingleLine = true

	render := func(mountEditor, requestFocus bool) {
		ops.Reset()
		gtx := newTestContext(&ops, &router, 800, 600)
		center := noopSlot
		if mountEditor {
			center = func(gtx layout.Context, th *theme.Theme) layout.Dimensions {
				dims := components.TextInput(gtx, th, &ed, "Search...")
				if requestFocus {
					gtx.Execute(key.FocusCmd{Tag: &ed})
				}
				return dims
			}
		}
		sh.Layout(gtx, th, workbench.Frame{Center: center})
		router.Frame(&ops)
	}

	// Frame 1: mount editor and request focus.
	render(true, true)

	// Frame 2: editor is mounted and focused.
	render(true, false)
	if !components.AnyTextInputFocused() {
		t.Fatalf("frame 2: components.AnyTextInputFocused() = false, want true")
	}
	if !sh.AnyTextInputFocused() {
		t.Fatalf("frame 2: shell.AnyTextInputFocused() = false, want true")
	}

	// Frame 3: editor is unmounted; both flags must auto-clear to false.
	render(false, false)
	if components.AnyTextInputFocused() {
		t.Fatalf("frame 3: components.AnyTextInputFocused() = true after unmount, want false")
	}
	if sh.AnyTextInputFocused() {
		t.Fatalf("frame 3: shell.AnyTextInputFocused() = true after unmount, want false")
	}

	// Concurrent reader check under -race.
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_ = sh.AnyTextInputFocused()
				_ = components.AnyTextInputFocused()
			}
		}
	}()
	for i := 0; i < 8; i++ {
		render(i%2 == 0, i%2 == 0)
	}
	close(stop)
	wg.Wait()
}
