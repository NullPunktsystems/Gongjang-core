package appkit

import (
	"slices"
	"sync"

	"github.com/NullPunktsystems/Gongjang-core/pkg/math3d"
)

// MultiSelection maintains a concurrency-safe selection state across integer
// component IDs (e.g. primary CAD entities) and string item IDs (e.g. catalog
// or hardware items), with deterministic primary selection and sorted snapshots.
type MultiSelection struct {
	mu          sync.RWMutex
	primaryComp uint32
	primaryItem string
	comps       map[uint32]bool
	items       map[string]bool
}

// NewMultiSelection creates an empty MultiSelection.
func NewMultiSelection() *MultiSelection {
	return &MultiSelection{
		comps: make(map[uint32]bool),
		items: make(map[string]bool),
	}
}

func (s *MultiSelection) ensureMapsLocked() {
	if s.comps == nil {
		s.comps = make(map[uint32]bool)
	}
	if s.items == nil {
		s.items = make(map[string]bool)
	}
}

func (s *MultiSelection) pickPrimaryLocked() {
	if len(s.comps) > 0 {
		var best uint32
		for cid, on := range s.comps {
			if on && cid > 0 && (best == 0 || cid < best) {
				best = cid
			}
		}
		if best > 0 {
			s.primaryComp = best
			s.primaryItem = ""
			return
		}
	}
	if len(s.items) > 0 {
		var best string
		for id, on := range s.items {
			if on && id != "" && (best == "" || id < best) {
				best = id
			}
		}
		if best != "" {
			s.primaryComp = 0
			s.primaryItem = best
			return
		}
	}
	s.primaryComp = 0
	s.primaryItem = ""
}

// Clear empties the selection.
func (s *MultiSelection) Clear() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.primaryComp = 0
	s.primaryItem = ""
	s.comps = nil
	s.items = nil
	s.mu.Unlock()
}

// SetSingle replaces the selection with a single component or item ID.
func (s *MultiSelection) SetSingle(compID uint32, itemID string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.primaryComp = compID
	s.primaryItem = itemID
	s.comps = nil
	s.items = nil
	if compID > 0 {
		s.comps = map[uint32]bool{compID: true}
	}
	if itemID != "" {
		s.items = map[string]bool{itemID: true}
	}
	s.mu.Unlock()
}

// Toggle adds or removes compID / itemID in the selection set (Shift+Click).
func (s *MultiSelection) Toggle(compID uint32, itemID string) {
	if s == nil || (compID == 0 && itemID == "") {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ensureMapsLocked()
	if itemID != "" {
		if s.items[itemID] {
			delete(s.items, itemID)
			if s.primaryItem == itemID {
				s.pickPrimaryLocked()
			}
		} else {
			s.items[itemID] = true
			s.primaryItem = itemID
			s.primaryComp = 0
		}
		return
	}
	if s.comps[compID] {
		delete(s.comps, compID)
		if s.primaryComp == compID {
			s.pickPrimaryLocked()
		}
	} else {
		s.comps[compID] = true
		s.primaryComp = compID
		s.primaryItem = ""
	}
}

// SetMulti replaces or extends (when additive is true) the selection set
// (Shift+Drag marquee behavior).
func (s *MultiSelection) SetMulti(compIDs []uint32, itemIDs []string, additive bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !additive {
		s.primaryComp = 0
		s.primaryItem = ""
		s.comps = make(map[uint32]bool, len(compIDs))
		s.items = make(map[string]bool, len(itemIDs))
	} else {
		s.ensureMapsLocked()
	}

	var firstComp uint32
	for _, cid := range compIDs {
		if cid == 0 {
			continue
		}
		s.comps[cid] = true
		if firstComp == 0 {
			firstComp = cid
		}
	}
	var firstItem string
	for _, id := range itemIDs {
		if id == "" {
			continue
		}
		s.items[id] = true
		if firstItem == "" {
			firstItem = id
		}
	}

	switch {
	case firstComp > 0:
		s.primaryComp = firstComp
		s.primaryItem = ""
	case firstItem != "":
		s.primaryComp = 0
		s.primaryItem = firstItem
	case s.primaryComp == 0 && s.primaryItem == "":
		s.pickPrimaryLocked()
	}
}

// Primary returns the active primary (compID, itemID) pair.
func (s *MultiSelection) Primary() (uint32, string) {
	if s == nil {
		return 0, ""
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.primaryComp, s.primaryItem
}

// Snapshots returns deterministic sorted slices of all selected component and item IDs.
func (s *MultiSelection) Snapshots() ([]uint32, []string) {
	if s == nil {
		return nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	comps := make([]uint32, 0, len(s.comps))
	for cid, on := range s.comps {
		if on && cid > 0 {
			comps = append(comps, cid)
		}
	}
	if len(comps) == 0 && len(s.items) == 0 && s.primaryComp > 0 {
		comps = append(comps, s.primaryComp)
	}
	slices.Sort(comps)

	items := make([]string, 0, len(s.items))
	for id, on := range s.items {
		if on && id != "" {
			items = append(items, id)
		}
	}
	if len(comps) == 0 && len(items) == 0 && s.primaryItem != "" {
		items = append(items, s.primaryItem)
	}
	slices.Sort(items)
	return comps, items
}

// Count returns the total number of distinct selected components and items.
func (s *MultiSelection) Count() int {
	comps, items := s.Snapshots()
	return len(comps) + len(items)
}

// HasMulti reports whether 2 or more entities are currently selected.
func (s *MultiSelection) HasMulti() bool {
	return s.Count() > 1
}

// IsCompSelected reports whether compID is currently selected.
func (s *MultiSelection) IsCompSelected(compID uint32) bool {
	if s == nil || compID == 0 {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.comps) > 0 || len(s.items) > 0 {
		return s.comps[compID]
	}
	return s.primaryComp == compID
}

// IsItemSelected reports whether itemID is currently selected.
func (s *MultiSelection) IsItemSelected(itemID string) bool {
	if s == nil || itemID == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.comps) > 0 || len(s.items) > 0 {
		return s.items[itemID]
	}
	return s.primaryItem == itemID
}

// ComputeCentroid averages the 3D positions of all selected entities resolved
// via compPos and itemPos callbacks.
func (s *MultiSelection) ComputeCentroid(
	compPos func(uint32) (math3d.Vec3, bool),
	itemPos func(string) (math3d.Vec3, bool),
) (math3d.Vec3, bool) {
	comps, items := s.Snapshots()
	if len(comps) == 0 && len(items) == 0 {
		return math3d.Vec3{}, false
	}
	var sum math3d.Vec3
	count := 0
	if compPos != nil {
		for _, cid := range comps {
			if pt, ok := compPos(cid); ok {
				sum = sum.Add(pt)
				count++
			}
		}
	}
	if itemPos != nil {
		for _, id := range items {
			if pt, ok := itemPos(id); ok {
				sum = sum.Add(pt)
				count++
			}
		}
	}
	if count == 0 {
		return math3d.Vec3{}, false
	}
	return sum.Scale(1.0 / float64(count)), true
}
