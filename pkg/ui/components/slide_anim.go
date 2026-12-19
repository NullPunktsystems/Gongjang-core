package components

import (
	"math"
	"sync"
	"time"
	"weak"

	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/widget"
)

const pillSlideDuration = 160 * time.Millisecond

type pillSlideState struct {
	initialized bool
	lastActive  int
	fromX       float64
	fromW       float64
	toX         float64
	toW         float64
	curX        float64
	curW        float64
	startTime   time.Time
	animating   bool
}

var (
	pillSlideMu  sync.Mutex
	pillSlideMap = map[weak.Pointer[widget.Clickable]]*pillSlideState{}
)

// stepPillSlide advances a 160ms easeOutCubic sliding indicator keyed by key
// toward target (targetX, targetW) for activeIdx. It issues op.InvalidateCmd{}
// ONLY while actively animating (<160ms) and schedules zero idle redraws.
func stepPillSlide(
	gtx layout.Context,
	key *widget.Clickable,
	activeIdx int,
	targetX, targetW int,
) (drawX, drawW int) {
	if key == nil || targetW <= 0 {
		return targetX, targetW
	}
	wp := weak.Make(key)

	pillSlideMu.Lock()
	st, ok := pillSlideMap[wp]
	if !ok {
		if len(pillSlideMap) > 256 {
			for k := range pillSlideMap {
				if k.Value() == nil {
					delete(pillSlideMap, k)
				}
			}
		}
		st = &pillSlideState{}
		pillSlideMap[wp] = st
	}

	tx, tw := float64(targetX), float64(targetW)
	if !st.initialized {
		st.initialized = true
		st.lastActive = activeIdx
		st.fromX, st.fromW = tx, tw
		st.toX, st.toW = tx, tw
		st.curX, st.curW = tx, tw
		st.animating = false
		pillSlideMu.Unlock()
		return targetX, targetW
	}

	if activeIdx != st.lastActive {
		st.lastActive = activeIdx
		st.fromX, st.fromW = st.curX, st.curW
		st.toX, st.toW = tx, tw
		if !gtx.Now.IsZero() && (math.Abs(st.toX-st.fromX) > 0.5 || math.Abs(st.toW-st.fromW) > 0.5) {
			st.startTime = gtx.Now
			st.animating = true
		} else {
			st.curX, st.curW = tx, tw
			st.animating = false
		}
	} else {
		st.toX, st.toW = tx, tw
	}

	needInvalidate := false
	if st.animating {
		elapsed := gtx.Now.Sub(st.startTime)
		if elapsed >= pillSlideDuration || elapsed < 0 || gtx.Now.IsZero() {
			st.curX, st.curW = st.toX, st.toW
			st.animating = false
		} else {
			t := float64(elapsed) / float64(pillSlideDuration)
			u := 1.0 - math.Pow(1.0-t, 3.0) // easeOutCubic
			st.curX = st.fromX + (st.toX-st.fromX)*u
			st.curW = st.fromW + (st.toW-st.fromW)*u
			needInvalidate = true
		}
	} else {
		st.curX, st.curW = tx, tw
	}
	rx := int(math.Round(st.curX))
	rw := max(1, int(math.Round(st.curW)))
	pillSlideMu.Unlock()

	if needInvalidate {
		gtx.Execute(op.InvalidateCmd{})
	}
	return rx, rw
}
