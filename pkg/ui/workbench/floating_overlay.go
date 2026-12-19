package workbench

import (
	"image"

	"github.com/NullPunktsystems/santokki/font"
	"github.com/NullPunktsystems/santokki/layout"
	"github.com/NullPunktsystems/santokki/op"
	"github.com/NullPunktsystems/santokki/op/paint"
	"github.com/NullPunktsystems/santokki/unit"

	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/components"
	"github.com/NullPunktsystems/Gongjang-core/pkg/ui/theme"
)

func (s *Shell) layoutFloatingOverlayWorkspace(
	gtx layout.Context,
	th *theme.Theme,
	frame Frame,
	originY int,
	metrics *LayoutMetrics,
) layout.Dimensions {
	totalW := gtx.Constraints.Max.X
	totalH := gtx.Constraints.Max.Y
	if totalW <= 0 || totalH <= 0 {
		return layout.Dimensions{Size: image.Pt(max(0, totalW), max(0, totalH))}
	}

	// 1. Lay out Center FULL-BLEED edge-to-edge first so 3D viewport renders fresh pixels.
	metrics.Center = image.Rect(0, originY, totalW, originY+totalH)
	layoutDockPane(gtx, th, image.Point{}, image.Pt(totalW, totalH), th.Pal.BgCanvas, frame.Center)

	// 2. Fetch live same-frame backdrop sources (0ms idle overhead).
	var backdropOp paint.ImageOp
	var sharpImg, frostedImg *image.RGBA
	var backdropVer uint64
	backdropSize := image.Pt(totalW, totalH)
	if frame.BackdropSourcesProvider != nil {
		var sz image.Point
		sharpImg, frostedImg, backdropVer, sz = frame.BackdropSourcesProvider()
		if sz.X > 0 && sz.Y > 0 {
			backdropSize = sz
		}
	} else if frame.BackdropRGBAProvider != nil {
		var sz image.Point
		frostedImg, backdropVer, sz = frame.BackdropRGBAProvider()
		if sz.X > 0 && sz.Y > 0 {
			backdropSize = sz
		}
	}
	if sharpImg == nil && frostedImg == nil && frame.BackdropProvider != nil {
		var sz image.Point
		backdropOp, sz = frame.BackdropProvider()
		if sz.X > 0 && sz.Y > 0 {
			backdropSize = sz
		}
	}
	extHandle, _, extVer := components.FrameExternalBackdrop()
	if backdropVer == 0 {
		backdropVer = extVer
	}
	lens := floatingBackdrop{
		op:       backdropOp,
		sharp:    sharpImg,
		img:      frostedImg,
		external: extHandle,
		version:  backdropVer,
		fullSize: backdropSize,
	}

	margin := gtx.Dp(unit.Dp(12))
	gap := gtx.Dp(unit.Dp(8))
	splitPx := max(6, gtx.Dp(unit.Dp(6)))
	railW := gtx.Dp(unit.Dp(42))
	railPadY := gtx.Dp(unit.Dp(4))

	showLeft := s.left.open && frame.Left != nil
	showRight := s.right.open && frame.Right != nil
	showBottom := s.bottom.open && frame.Bottom != nil

	// Reserve horizontal bounds for Left Rail, Left Explorer Sheet, Right Inspector Sheet.
	leftX := margin
	if frame.LeftRailSlot != nil {
		leftX = margin + railW + gap
	}

	maxSideW := max(0, totalW/3)
	leftPx := 0
	if showLeft {
		leftPx = clampInt(
			gtx.Dp(unit.Dp(s.left.sizeDp)),
			min(gtx.Dp(unit.Dp(s.left.spec.MinDp)), maxSideW),
			min(gtx.Dp(unit.Dp(s.left.spec.MaxDp)), maxSideW),
		)
	}
	rightPx := 0
	if showRight {
		rightPx = clampInt(
			gtx.Dp(unit.Dp(s.right.sizeDp)),
			min(gtx.Dp(unit.Dp(s.right.spec.MinDp)), maxSideW),
			min(gtx.Dp(unit.Dp(s.right.spec.MaxDp)), maxSideW),
		)
	}
	s.left.lastAppliedPx = leftPx
	s.right.lastAppliedPx = rightPx

	sheetTop := margin
	sheetH := max(0, totalH-margin*2)

	// Floating splitters are completely invisible while idle (hover/drag reveals a subtle pill).
	s.left.splitter.InvisibleIdle = true
	s.right.splitter.InvisibleIdle = true
	s.bottom.splitter.InvisibleIdle = true

	// 3A. Left Floating Tool Rail (42dp vertical shrink-wrapped full capsule with 4dp vertical padding).
	if frame.LeftRailSlot != nil && sheetH > 0 {
		// Measure with Max.Y=0 first so widgets like SchemaToolRail shrink-wrap to
		// their natural content height instead of stretching across the full viewport.
		m := op.Record(gtx.Ops)
		rgtx := gtx
		rgtx.Constraints = layout.Constraints{Min: image.Pt(0, 0), Max: image.Pt(railW, 0)}
		rd := frame.LeftRailSlot(rgtx, th)
		call := m.Stop()
		if rd.Size.Y <= 0 {
			m = op.Record(gtx.Ops)
			rgtx = gtx
			rgtx.Constraints = layout.Constraints{Min: image.Pt(0, 0), Max: image.Pt(railW, max(1, sheetH-railPadY*2))}
			rd = frame.LeftRailSlot(rgtx, th)
			call = m.Stop()
		}
		if rd.Size.Y > 0 {
			railH := min(rd.Size.Y+railPadY*2, sheetH)
			railY := max(margin, (totalH-railH)/2)
			offX := max(0, (railW-rd.Size.X)/2)
			offY := max(railPadY, (railH-rd.Size.Y)/2)
			s.layoutFloatingPillWithRadius(gtx, th, originY, image.Pt(margin, railY), image.Pt(railW, railH), th.RadiusPill, lens, func(gtx layout.Context) layout.Dimensions {
				off := op.Offset(image.Pt(offX, offY)).Push(gtx.Ops)
				call.Add(gtx.Ops)
				off.Pop()
				return layout.Dimensions{Size: image.Pt(railW, railH)}
			})
		}
	}

	// 3B. Left Floating Explorer Sheet + subtle resize splitter.
	if showLeft && leftPx > 0 && sheetH > 0 {
		metrics.LeftDock = image.Rect(leftX, originY+sheetTop, leftX+leftPx, originY+sheetTop+sheetH)
		s.layoutFloatingGlassSheet(gtx, th, originY, image.Pt(leftX, sheetTop), image.Pt(leftPx, sheetH), lens, frame.Left)

		splitX := leftX + leftPx
		off := op.Offset(image.Pt(splitX, sheetTop)).Push(gtx.Ops)
		sgtx := gtx
		sgtx.Constraints = layout.Exact(image.Pt(splitPx, sheetH))
		var delta int
		s.left.splitter.LayoutVertical(sgtx, th, &delta)
		off.Pop()
		if s.left.splitter.ResetRequested() {
			s.left.setSizeDp(s.left.spec.DefaultDp)
			gtx.Execute(op.InvalidateCmd{})
		} else if delta != 0 {
			s.applyLeftDrag(gtx, delta, totalW, splitPx, showRight)
		}
	}

	// 3C. Right Floating Inspector Sheet + subtle resize splitter.
	rightX := max(margin, totalW-margin-rightPx)
	if showRight && rightPx > 0 && sheetH > 0 {
		metrics.RightDock = image.Rect(rightX, originY+sheetTop, rightX+rightPx, originY+sheetTop+sheetH)
		s.layoutFloatingGlassSheet(gtx, th, originY, image.Pt(rightX, sheetTop), image.Pt(rightPx, sheetH), lens, frame.Right)

		splitX := max(0, rightX-splitPx)
		off := op.Offset(image.Pt(splitX, sheetTop)).Push(gtx.Ops)
		sgtx := gtx
		sgtx.Constraints = layout.Exact(image.Pt(splitPx, sheetH))
		var delta int
		s.right.splitter.LayoutVertical(sgtx, th, &delta)
		off.Pop()
		if s.right.splitter.ResetRequested() {
			s.right.setSizeDp(s.right.spec.DefaultDp)
			gtx.Execute(op.InvalidateCmd{})
		} else if delta != 0 {
			s.applyRightDrag(gtx, delta, totalW, splitPx, showLeft)
		}
	}

	// Clear horizontal span between Left and Right floating islands.
	availLeftX := margin
	if showLeft && leftPx > 0 {
		availLeftX = leftX + leftPx + gap
	} else if frame.LeftRailSlot != nil {
		availLeftX = margin + railW + gap
	}
	availRightX := totalW - margin
	if showRight && rightPx > 0 {
		availRightX = rightX - gap
	}
	availCenterW := max(0, availRightX-availLeftX)

	// 3D. Top Floating Row: TopLeftSlot + Centered 34dp Workspace Pill (pinned at Y=10dp) + TopRightSlot.
	topBarY := gtx.Dp(unit.Dp(10))
	s.layoutFloatingTopBar(gtx, th, frame, originY, totalW, availLeftX, availRightX, topBarY, gap, lens, metrics)

	// 3E. Bottom Drawer Sheet (when expanded) + BottomCenterSlot Action Pill.
	bottomPx, _ := s.computeVerticalSplit(gtx, totalH-margin*2, splitPx, showBottom)
	s.bottom.lastAppliedPx = bottomPx
	bottomClearY := totalH - margin
	if showBottom && bottomPx > 0 && availCenterW > 0 {
		botY := max(margin+gtx.Dp(unit.Dp(48)), totalH-margin-bottomPx)
		actualBotH := max(0, totalH-margin-botY)
		if actualBotH > 0 {
			splitY := max(0, botY-splitPx)
			off := op.Offset(image.Pt(availLeftX, splitY)).Push(gtx.Ops)
			sgtx := gtx
			sgtx.Constraints = layout.Exact(image.Pt(availCenterW, splitPx))
			var delta int
			s.bottom.splitter.LayoutHorizontal(sgtx, th, &delta)
			off.Pop()
			if s.bottom.splitter.ResetRequested() {
				s.bottom.setSizeDp(s.bottom.spec.DefaultDp)
				gtx.Execute(op.InvalidateCmd{})
			} else if delta != 0 {
				s.applyBottomDrag(gtx, delta, totalH-margin*2, splitPx)
			}

			metrics.BottomDock = image.Rect(availLeftX, originY+botY, availLeftX+availCenterW, originY+botY+actualBotH)
			s.layoutFloatingGlassSheet(gtx, th, originY, image.Pt(availLeftX, botY), image.Pt(availCenterW, actualBotH), lens, frame.Bottom)
			bottomClearY = splitY - gap
		}
	}

	if (frame.BottomLeftSlot != nil || frame.BottomCenterSlot != nil || frame.BottomSecondarySlot != nil) && availCenterW > 0 {
		padX := gtx.Dp(unit.Dp(3))
		padY := gtx.Dp(unit.Dp(3))
		pillMinH := gtx.Dp(unit.Dp(34))
		type botPill struct {
			w, h, innerH int
			call         op.CallOp
		}
		measurePill := func(slot SlotFunc, maxW int) (botPill, bool) {
			if slot == nil || maxW <= padX*2 {
				return botPill{}, false
			}
			m := op.Record(gtx.Ops)
			bgtx := gtx
			bgtx.Constraints = layout.Constraints{Min: image.Point{}, Max: image.Pt(max(0, maxW-padX*2), max(1, pillMinH-padY*2))}
			bd := slot(bgtx, th)
			call := m.Stop()
			if bd.Size.X <= 0 || bd.Size.Y <= 0 {
				return botPill{}, false
			}
			return botPill{
				w:      min(bd.Size.X+padX*2, maxW),
				h:      max(pillMinH, bd.Size.Y+padY*2),
				innerH: bd.Size.Y,
				call:   call,
			}, true
		}

		// Anchored bottom-left floating HUD pill (same 34dp height & bottomY as center/secondary pills).
		centerMinX := availLeftX
		if lp, ok := measurePill(frame.BottomLeftSlot, availCenterW); ok {
			pillY := max(margin, bottomClearY-lp.h)
			innerOffY := max(0, (lp.h-lp.innerH)/2)
			call := lp.call
			s.layoutFloatingPill(gtx, th, originY, image.Pt(availLeftX, pillY), image.Pt(lp.w, lp.h), lens, func(gtx layout.Context) layout.Dimensions {
				off := op.Offset(image.Pt(padX, innerOffY)).Push(gtx.Ops)
				call.Add(gtx.Ops)
				off.Pop()
				return layout.Dimensions{Size: image.Pt(lp.w, lp.h)}
			})
			centerMinX = availLeftX + lp.w + gap
		}

		var pills []botPill
		remCenterW := max(0, availRightX-centerMinX)
		for _, slot := range []SlotFunc{frame.BottomCenterSlot, frame.BottomSecondarySlot} {
			if p, ok := measurePill(slot, remCenterW); ok {
				pills = append(pills, p)
			}
		}
		if len(pills) > 0 && remCenterW > 0 {
			groupW := 0
			for i, p := range pills {
				if i > 0 {
					groupW += gap
				}
				groupW += p.w
			}
			curX := clampInt((totalW-groupW)/2, centerMinX, max(centerMinX, availRightX-groupW))
			for _, p := range pills {
				if curX >= availRightX {
					break
				}
				pw := min(p.w, availRightX-curX)
				pillY := max(margin, bottomClearY-p.h)
				call := p.call
				innerOffY := max(0, (p.h-p.innerH)/2)
				s.layoutFloatingPill(gtx, th, originY, image.Pt(curX, pillY), image.Pt(pw, p.h), lens, func(gtx layout.Context) layout.Dimensions {
					off := op.Offset(image.Pt(padX, innerOffY)).Push(gtx.Ops)
					call.Add(gtx.Ops)
					off.Pop()
					return layout.Dimensions{Size: image.Pt(pw, p.h)}
				})
				curX += pw + gap
			}
		}
	}

	return layout.Dimensions{Size: image.Pt(totalW, totalH)}
}

func (s *Shell) layoutFloatingTopBar(
	gtx layout.Context,
	th *theme.Theme,
	frame Frame,
	originY, totalW, availLeftX, availRightX, topY, gap int,
	lens floatingBackdrop,
	metrics *LayoutMetrics,
) {
	availW := max(0, availRightX-availLeftX)
	if availW <= 0 {
		return
	}
	pillH := gtx.Dp(unit.Dp(34))
	slotPadX := gtx.Dp(unit.Dp(3))
	slotPadY := gtx.Dp(unit.Dp(3))

	// Measure optional TopLeftSlot & TopRightSlot.
	var leftCall, rightCall op.CallOp
	leftW, leftH, leftInnerH := 0, 0, 0
	if frame.TopLeftSlot != nil {
		m := op.Record(gtx.Ops)
		lgtx := gtx
		lgtx.Constraints = layout.Constraints{Min: image.Point{}, Max: image.Pt(availW/2, max(1, pillH-slotPadY*2))}
		ld := frame.TopLeftSlot(lgtx, th)
		leftCall = m.Stop()
		if ld.Size.X > 0 && ld.Size.Y > 0 {
			leftW = ld.Size.X + slotPadX*2
			leftH = max(pillH, ld.Size.Y+slotPadY*2)
			leftInnerH = ld.Size.Y
		}
	}
	rightW, rightH, rightInnerH := 0, 0, 0
	if frame.TopRightSlot != nil {
		m := op.Record(gtx.Ops)
		rgtx := gtx
		rgtx.Constraints = layout.Constraints{Min: image.Point{}, Max: image.Pt(availW/2, max(1, pillH-slotPadY*2))}
		rd := frame.TopRightSlot(rgtx, th)
		rightCall = m.Stop()
		if rd.Size.X > 0 && rd.Size.Y > 0 {
			rightW = rd.Size.X + slotPadX*2
			rightH = max(pillH, rd.Size.Y+slotPadY*2)
			rightInnerH = rd.Size.Y
		}
	}

	// Measure workspace tabs for the centered 36dp Liquid Glass capsule.
	s.ensureTabState(len(frame.Tabs))
	windowWidthDp := pxToDp(gtx, totalW)
	narrow := windowWidthDp < StatusNarrowWidthDp
	tabPadX := gtx.Dp(unit.Dp(12))
	if cap(s.tabWidths) < len(frame.Tabs) {
		s.tabWidths = make([]int, len(frame.Tabs))
		s.tabLabels = make([]string, len(frame.Tabs))
	}
	tabWidths := s.tabWidths[:len(frame.Tabs)]
	tabLabels := s.tabLabels[:len(frame.Tabs)]
	tabsTotalW := 0
	for i, tab := range frame.Tabs {
		txt := tab.Label
		if narrow && tab.ShortLabel != "" {
			txt = tab.ShortLabel
		}
		tabLabels[i] = txt
		s.tabScratchOps.Reset()
		sgtx := gtx
		sgtx.Ops = &s.tabScratchOps
		sgtx.Constraints = layout.Constraints{Min: image.Point{}, Max: image.Pt(availW, pillH)}
		lbl := components.Label(th, txt)
		lbl.TextSize = unit.Sp(12)
		lbl.MaxLines = 1
		if i == frame.ActiveTab {
			lbl.Font.Weight = font.SemiBold
		}
		d := lbl.Layout(sgtx, th)
		tabWidths[i] = d.Size.X + tabPadX*2
		tabsTotalW += tabWidths[i]
	}

	capPadX := gtx.Dp(unit.Dp(3))
	wantTabsW := 0
	if len(frame.Tabs) > 0 {
		wantTabsW = tabsTotalW + capPadX*2
	}

	// Determine whether TopLeftSlot sits on the same row or drops cleanly below on narrow windows.
	stackLeftBelow := false
	minCenterForTabs := availW
	if rightW > 0 {
		minCenterForTabs -= rightW + gap
	}
	if leftW > 0 {
		if wantTabsW > 0 && leftW+gap+wantTabsW > minCenterForTabs {
			stackLeftBelow = true
		} else {
			minCenterForTabs -= leftW + gap
		}
	}

	// Render TopLeftSlot pill.
	if leftW > 0 {
		lx := availLeftX
		ly := topY
		if stackLeftBelow {
			ly = topY + pillH + gap
		}
		s.layoutFloatingPill(gtx, th, originY, image.Pt(lx, ly), image.Pt(min(leftW, availW), leftH), lens, func(gtx layout.Context) layout.Dimensions {
			off := op.Offset(image.Pt(slotPadX, max(0, (leftH-leftInnerH)/2))).Push(gtx.Ops)
			leftCall.Add(gtx.Ops)
			off.Pop()
			return layout.Dimensions{Size: image.Pt(min(leftW, availW), leftH)}
		})
	}

	// Render TopRightSlot pill.
	if rightW > 0 {
		rw := min(rightW, availW)
		rx := availRightX - rw
		s.layoutFloatingPill(gtx, th, originY, image.Pt(rx, topY), image.Pt(rw, rightH), lens, func(gtx layout.Context) layout.Dimensions {
			off := op.Offset(image.Pt(slotPadX, max(0, (rightH-rightInnerH)/2))).Push(gtx.Ops)
			rightCall.Add(gtx.Ops)
			off.Pop()
			return layout.Dimensions{Size: image.Pt(rw, rightH)}
		})
	}

	// Render centered 36dp Floating Workspace Pill.
	if len(frame.Tabs) == 0 {
		s.tabOverflowActive = false
		s.tabOverflowItems = nil
		s.tabOverflow.Close()
		return
	}

	tabsMinX := availLeftX
	if leftW > 0 && !stackLeftBelow {
		tabsMinX = availLeftX + leftW + gap
	}
	tabsMaxX := availRightX
	if rightW > 0 {
		tabsMaxX = availRightX - rightW - gap
	}
	tabsBudget := max(0, tabsMaxX-tabsMinX)
	if tabsBudget <= 0 {
		return
	}

	overflowBtnW := gtx.Dp(components.TabOverflowButtonWidthDp)
	hasOverflow := wantTabsW > tabsBudget && tabsBudget > overflowBtnW
	tabAreaW := tabsBudget
	if hasOverflow {
		tabAreaW = max(0, tabsBudget-overflowBtnW)
	}
	startIdx, endIdx := visibleTabWindow(tabWidths, frame.ActiveTab, max(0, tabAreaW-capPadX*2))
	hasOverflow = hasOverflow && (startIdx > 0 || endIdx < len(frame.Tabs))
	s.tabOverflowActive = hasOverflow
	s.tabOverflowItems = nil
	if !hasOverflow {
		s.tabOverflow.Close()
	}

	visW := 0
	for i := startIdx; i < endIdx; i++ {
		visW += tabWidths[i]
	}
	capW := min(visW+capPadX*2, tabAreaW)
	totalTabsPillW := capW
	if hasOverflow {
		totalTabsPillW += overflowBtnW
	}
	pillX := clampInt((totalW-totalTabsPillW)/2, tabsMinX, max(tabsMinX, tabsMaxX-totalTabsPillW))
	metrics.TabStrip = image.Rect(pillX, originY+topY, pillX+totalTabsPillW, originY+topY+pillH)

	s.layoutFloatingPill(gtx, th, originY, image.Pt(pillX, topY), image.Pt(capW, pillH), lens, func(gtx layout.Context) layout.Dimensions {
		innerW := max(0, capW-capPadX*2)
		innerPadY := gtx.Dp(unit.Dp(3))
		innerH := max(1, pillH-innerPadY*2)

		visCount := endIdx - startIdx
		if cap(s.tabVisOffsets) < visCount {
			s.tabVisOffsets = make([]int, visCount)
			s.tabVisWidths = make([]int, visCount)
		}
		visOffsets := s.tabVisOffsets[:visCount]
		visWidths := s.tabVisWidths[:visCount]
		usedX := 0
		activeVis := -1
		for j := 0; j < visCount; j++ {
			idx := startIdx + j
			tw := min(tabWidths[idx], max(0, innerW-usedX))
			visOffsets[j] = capPadX + usedX
			visWidths[j] = tw
			if idx == frame.ActiveTab {
				activeVis = j
			}
			usedX += tw
		}
		if activeVis >= 0 {
			ax, aw := s.updateTabAnim(gtx, frame.ActiveTab, startIdx, visOffsets, visWidths)
			if aw > 0 {
				aRect := image.Rect(ax, innerPadY, ax+aw, innerPadY+innerH)
				components.GlassActivePill(gtx.Ops, gtx, th, aRect, 0, false)
			}
		}

		for j := 0; j < visCount; j++ {
			i := startIdx + j
			tw := visWidths[j]
			if tw <= 0 {
				break
			}
			tab := frame.Tabs[i]
			clk := &s.tabClicks[i]
			if !tab.Disabled {
				for clk.Clicked(gtx) {
					if frame.OnSelectTab != nil {
						frame.OnSelectTab(i)
					}
				}
			}
			isActive := i == frame.ActiveTab
			off := op.Offset(image.Pt(visOffsets[j], 0)).Push(gtx.Ops)
			tgtx := gtx
			tgtx.Constraints = layout.Exact(image.Pt(tw, pillH))
			drawTab := func(gtx layout.Context) layout.Dimensions {
				hovered := false
				if !tab.Disabled {
					hovered = updateHover(gtx, clk, &s.tabHovered[i])
				}
				if !isActive && hovered {
					pillRect := image.Rect(0, innerPadY, tw, innerPadY+innerH)
					components.GlassHoverPill(gtx.Ops, th, pillRect, 0)
				}
				if !tab.Disabled {
					addPointerCursor(gtx, image.Rect(0, 0, tw, pillH))
				}
				igtx := gtx
				igtx.Constraints = layout.Constraints{Min: image.Point{}, Max: image.Pt(tw, pillH)}
				layout.Inset{Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(igtx, func(gtx layout.Context) layout.Dimensions {
					lbl := components.Label(th, tabLabels[i])
					lbl.TextSize = unit.Sp(12)
					lbl.MaxLines = 1
					switch {
					case tab.Disabled:
						lbl.Color = th.Pal.TextMuted
					case isActive:
						lbl.Font.Weight = font.SemiBold
						lbl.Color = th.Pal.TextPrimary
					case hovered:
						lbl.Color = th.Pal.TextPrimary
					default:
						lbl.Color = th.Pal.TextSecondary
					}
					return components.CenteredText(gtx, th, pillH, layout.Center, lbl)
				})
				return layout.Dimensions{Size: image.Pt(tw, pillH)}
			}
			if tab.Disabled {
				drawTab(tgtx)
			} else {
				clk.Layout(tgtx, drawTab)
			}
			off.Pop()
		}
		return layout.Dimensions{Size: image.Pt(capW, pillH)}
	})

	if hasOverflow {
		btnX := pillX + capW
		s.tabOverflowAnchor = btnX
		off := op.Offset(image.Pt(btnX, topY)).Push(gtx.Ops)
		bgtx := gtx
		bgtx.Constraints = layout.Exact(image.Pt(overflowBtnW, pillH))
		components.LayoutTabOverflowButton(bgtx, th, &s.tabOverflow, pillH)
		off.Pop()

		disabled := make([]bool, len(frame.Tabs))
		for i, tab := range frame.Tabs {
			disabled[i] = tab.Disabled
		}
		s.tabOverflowItems = components.BuildTabOverflowItems(
			&s.tabOverflow, tabLabels, frame.ActiveTab, startIdx, endIdx, disabled, frame.OnSelectTab,
		)
	}
}

type floatingBackdrop struct {
	op       paint.ImageOp
	sharp    *image.RGBA
	img      *image.RGBA
	external *paint.ExternalImageHandle
	version  uint64
	fullSize image.Point
}

func (s *Shell) layoutFloatingGlassSheet(
	gtx layout.Context,
	th *theme.Theme,
	originY int,
	pos, size image.Point,
	lens floatingBackdrop,
	slot SlotFunc,
) {
	if th == nil {
		return
	}
	if size.X <= 0 || size.Y <= 0 {
		return
	}
	sheetImg := lens.sharp
	if sheetImg == nil {
		sheetImg = lens.img
	}
	rad := unit.Dp(16)
	if th.RadiusCADPanel > 0 {
		rad = th.RadiusCADPanel
	}
	off := op.Offset(pos).Push(gtx.Ops)
	pgtx := gtx
	pgtx.Constraints = layout.Exact(size)
	components.CADSurface(pgtx, th, components.CADSurfaceOpts{
		Radius:           rad,
		UseStyle:         true,
		Style:            components.GlassStyleFrosted,
		NoBorder:         true,
		BackdropOp:       lens.op,
		SharpBackdropImg: lens.sharp,
		BackdropImg:      sheetImg,
		BackdropVersion:  lens.version,
		BackdropFullSize: lens.fullSize,
		BackdropOffset:   image.Pt(pos.X, originY+pos.Y),
	}, func(gtx layout.Context) layout.Dimensions {
		if slot != nil {
			sgtx := gtx
			sgtx.Constraints = layout.Exact(size)
			slot(sgtx, th)
		}
		return layout.Dimensions{Size: size}
	})
	off.Pop()
}

func (s *Shell) layoutFloatingPill(
	gtx layout.Context,
	th *theme.Theme,
	originY int,
	pos, size image.Point,
	lens floatingBackdrop,
	body layout.Widget,
) {
	if th == nil {
		return
	}
	rad := unit.Dp(999)
	if th.RadiusPill > 0 {
		rad = th.RadiusPill
	}
	s.layoutFloatingPillWithRadius(gtx, th, originY, pos, size, rad, lens, body)
}

func (s *Shell) layoutFloatingPillWithRadius(
	gtx layout.Context,
	th *theme.Theme,
	originY int,
	pos, size image.Point,
	radius unit.Dp,
	lens floatingBackdrop,
	body layout.Widget,
) {
	if size.X <= 0 || size.Y <= 0 {
		return
	}
	off := op.Offset(pos).Push(gtx.Ops)
	pgtx := gtx
	pgtx.Constraints = layout.Exact(size)
	components.CADSurface(pgtx, th, components.CADSurfaceOpts{
		Radius:           radius,
		Translucent:      true,
		UseStyle:         true,
		Style:            components.GlassStyleClear,
		NoBorder:         true,
		BackdropOp:       lens.op,
		SharpBackdropImg: lens.sharp,
		BackdropImg:      lens.img,
		BackdropVersion:  lens.version,
		BackdropFullSize: lens.fullSize,
		BackdropOffset:   image.Pt(pos.X, originY+pos.Y),
	}, body)
	off.Pop()
}
