package startscreen

import (
	"unicode/utf8"
)

func (h *Hub) notifyInvalidate() {
	if h.cfg.OnInvalidate != nil {
		h.cfg.OnInvalidate()
	}
}

// IsBusy reports whether an asynchronous project/vault operation is in flight.
func (h *Hub) IsBusy() bool {
	return h.busy.Load()
}

// validateLockPassphrase returns a live validation warning for the Vault Lock
// modal while the user is typing, or nil when no warning should be shown yet.
func validateLockPassphrase(pass, confirm string) error {
	if pass != "" && utf8.RuneCountInString(pass) < MinPasswordLen {
		return ErrPasswordShort
	}
	if confirm != "" && pass != confirm {
		return ErrPasswordMismatch
	}
	return nil
}

func (h *Hub) startAsyncCreate(req CreateRequest) {
	if h.cfg.OnCreateProject == nil {
		return
	}
	if !h.busy.CompareAndSwap(false, true) {
		return
	}
	status := "Creating project..."
	if req.Encrypt {
		status = "Deriving vault key & sealing..."
	}
	h.mu.Lock()
	h.createErr = ""
	h.statusMsg = status
	h.mu.Unlock()
	h.notifyInvalidate()

	go func() {
		err := h.cfg.OnCreateProject(req)
		h.mu.Lock()
		h.statusMsg = ""
		if err != nil {
			h.createErr = err.Error()
		} else {
			h.createErr = ""
		}
		h.mu.Unlock()
		h.busy.Store(false)
		h.notifyInvalidate()
	}()
}

func (h *Hub) startAsyncOpenLocal(entry ProjectEntry) {
	if h.cfg.OnOpenLocal == nil {
		return
	}
	if !h.busy.CompareAndSwap(false, true) {
		return
	}
	h.mu.Lock()
	h.actionErr = ""
	h.mu.Unlock()
	h.notifyInvalidate()

	go func() {
		err := h.cfg.OnOpenLocal(entry)
		h.mu.Lock()
		if err != nil {
			h.actionErr = err.Error()
		} else {
			h.unlockTarget = nil
			h.unlockErr = ""
			h.unlockStatus = ""
			h.unlockNeedFocus = false
			h.pendingClearUnlock = true
		}
		h.mu.Unlock()
		h.busy.Store(false)
		h.notifyInvalidate()
	}()
}

func (h *Hub) startAsyncUnlock(target ProjectEntry, pw string) {
	if h.cfg.OnUnlock == nil {
		return
	}
	if !h.busy.CompareAndSwap(false, true) {
		return
	}
	h.mu.Lock()
	h.unlockErr = ""
	h.unlockStatus = "Deriving key & unlocking vault..."
	h.mu.Unlock()
	h.notifyInvalidate()

	go func() {
		err := h.cfg.OnUnlock(target, pw)
		h.mu.Lock()
		h.unlockStatus = ""
		if err != nil {
			h.unlockErr = err.Error()
			h.unlockNeedFocus = true
		} else {
			h.unlockTarget = nil
			h.unlockErr = ""
			h.unlockNeedFocus = false
		}
		h.mu.Unlock()
		h.busy.Store(false)
		h.notifyInvalidate()
	}()
}

func (h *Hub) startAsyncLock(target ProjectEntry, pw string) {
	if h.cfg.OnLock == nil {
		h.CloseLockModal()
		return
	}
	if !h.busy.CompareAndSwap(false, true) {
		return
	}
	h.mu.Lock()
	h.modalErr = ""
	h.mu.Unlock()
	h.notifyInvalidate()

	go func() {
		err := h.cfg.OnLock(target, pw)
		h.mu.Lock()
		if err != nil {
			h.modalErr = err.Error()
			h.lockNeedFocus = true
		} else {
			h.lockModalOpen = false
			h.modalErr = ""
			h.lockNeedFocus = false
		}
		h.mu.Unlock()
		h.busy.Store(false)
		h.notifyInvalidate()
	}()
}
