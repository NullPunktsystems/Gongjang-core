//go:build !linux

package vault

import (
	"errors"
	"runtime"
	"sync"
)

// HardeningStatus reports the outcome of OS-level process memory hardening.
type HardeningStatus struct {
	DumpableDisabled bool
	CoreDumpDisabled bool
	Err              error
}

// HardenProcessMemory is a no-op stub on non-Linux platforms.
func HardenProcessMemory() HardeningStatus {
	return HardeningStatus{}
}

// ProcessDumpable returns -1 on non-Linux platforms.
func ProcessDumpable() (int, error) {
	return -1, errors.New("storage: PR_GET_DUMPABLE unsupported on this OS")
}

// CoreDumpLimit is unsupported on non-Linux platforms.
func CoreDumpLimit() (uint64, uint64, error) {
	return 0, 0, errors.New("storage: RLIMIT_CORE unsupported on this OS")
}

// SecretBuf provides a zeroizable secret buffer fallback on non-Linux platforms.
type SecretBuf struct {
	mu        sync.Mutex
	mem       []byte
	protNone  bool
	destroyed bool
}

// NewSecretBuf copies data into a wipeable buffer.
func NewSecretBuf(data []byte) (*SecretBuf, error) {
	if len(data) == 0 {
		return nil, ErrEmptyPassword
	}
	buf := make([]byte, len(data))
	copy(buf, data)
	return &SecretBuf{mem: buf, protNone: true}, nil
}

// NewSecretBufFromString creates a SecretBuf by copying s directly into the target slice.
func NewSecretBufFromString(s string) (*SecretBuf, error) {
	if len(s) == 0 {
		return nil, ErrEmptyPassword
	}
	buf := make([]byte, len(s))
	copy(buf, s)
	return &SecretBuf{mem: buf, protNone: true}, nil
}

func (s *SecretBuf) Len() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.destroyed {
		return 0
	}
	return len(s.mem)
}

func (s *SecretBuf) Mlocked() bool { return false }

func (s *SecretBuf) IsLockedNoAccess() bool {
	if s == nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.destroyed || s.protNone
}

func (s *SecretBuf) Destroyed() bool {
	if s == nil {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.destroyed
}

func (s *SecretBuf) LockNoAccess() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.destroyed {
		return errors.New("storage: secret buffer destroyed")
	}
	s.protNone = true
	return nil
}

func (s *SecretBuf) UnlockRead() error {
	if s == nil {
		return errors.New("storage: nil secret buffer")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.destroyed {
		return errors.New("storage: secret buffer destroyed")
	}
	s.protNone = false
	return nil
}

func (s *SecretBuf) WithBytes(fn func(secret []byte) error) error {
	if s == nil {
		return ErrEmptyPassword
	}
	if fn == nil {
		return errors.New("storage: nil callback")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.destroyed || len(s.mem) == 0 {
		return ErrEmptyPassword
	}
	s.protNone = false
	defer func() { s.protNone = true }()
	err := fn(s.mem)
	runtime.KeepAlive(s.mem)
	return err
}

func (s *SecretBuf) Destroy() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.destroyed {
		return
	}
	clear(s.mem)
	runtime.KeepAlive(s.mem)
	s.mem = nil
	s.protNone = true
	s.destroyed = true
}
