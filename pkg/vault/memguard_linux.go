//go:build linux

package vault

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// HardeningStatus reports the outcome of OS-level process memory hardening.
type HardeningStatus struct {
	DumpableDisabled bool
	CoreDumpDisabled bool
	Err              error
}

// HardenProcessMemory disables core dumps and ptrace / /proc/<pid>/mem access
// by same-UID processes via prctl(PR_SET_DUMPABLE, 0) and RLIMIT_CORE=0.
func HardenProcessMemory() HardeningStatus {
	var st HardeningStatus
	var errs []error

	if err := unix.Prctl(unix.PR_SET_DUMPABLE, 0, 0, 0, 0); err != nil {
		errs = append(errs, fmt.Errorf("prctl(PR_SET_DUMPABLE, 0): %w", err))
	} else {
		st.DumpableDisabled = true
	}

	rlim := unix.Rlimit{Cur: 0, Max: 0}
	if err := unix.Setrlimit(unix.RLIMIT_CORE, &rlim); err != nil {
		errs = append(errs, fmt.Errorf("setrlimit(RLIMIT_CORE, 0): %w", err))
	} else {
		st.CoreDumpDisabled = true
	}

	st.Err = errors.Join(errs...)
	return st
}

// ProcessDumpable queries prctl(PR_GET_DUMPABLE) on Linux.
func ProcessDumpable() (int, error) {
	v, err := unix.PrctlRetInt(unix.PR_GET_DUMPABLE, 0, 0, 0, 0)
	if err != nil {
		return -1, err
	}
	return v, nil
}

// CoreDumpLimit returns the current (soft, hard) RLIMIT_CORE values.
func CoreDumpLimit() (uint64, uint64, error) {
	var rlim unix.Rlimit
	if err := unix.Getrlimit(unix.RLIMIT_CORE, &rlim); err != nil {
		return 0, 0, err
	}
	return rlim.Cur, rlim.Max, nil
}

// SecretBuf stores sensitive key/password bytes in an off-heap anonymous mmap
// region that the Go garbage collector never scans or relocates. At rest it is
// locked with PROT_NONE, marked MADV_DONTDUMP and MADV_WIPEONFORK, and pinned
// in RAM via mlock (best-effort).
type SecretBuf struct {
	mu        sync.Mutex
	mem       []byte
	dataLen   int
	mlocked   bool
	protNone  atomic.Bool
	destroyed atomic.Bool
}

// NewSecretBuf allocates an off-heap guarded page, copies data into it, applies
// mlock + MADV_DONTDUMP + MADV_WIPEONFORK, and locks the page to PROT_NONE.
func NewSecretBuf(data []byte) (*SecretBuf, error) {
	if len(data) == 0 {
		return nil, ErrEmptyPassword
	}
	return newSecretBufCopy(len(data), func(dst []byte) {
		copy(dst, data)
	})
}

// NewSecretBufFromString creates a guarded off-heap SecretBuf by copying s directly
// into the anonymous mmap page without allocating a temporary heap []byte.
func NewSecretBufFromString(s string) (*SecretBuf, error) {
	if len(s) == 0 {
		return nil, ErrEmptyPassword
	}
	return newSecretBufCopy(len(s), func(dst []byte) {
		copy(dst, s)
	})
}

func newSecretBufCopy(n int, copyFn func(dst []byte)) (*SecretBuf, error) {
	pageSize := os.Getpagesize()
	if pageSize <= 0 {
		pageSize = 4096
	}
	allocLen := ((n + pageSize - 1) / pageSize) * pageSize

	mem, err := unix.Mmap(
		-1,
		0,
		allocLen,
		unix.PROT_READ|unix.PROT_WRITE,
		unix.MAP_PRIVATE|unix.MAP_ANONYMOUS,
	)
	if err != nil {
		return nil, fmt.Errorf("storage: mmap secret buffer: %w", err)
	}

	copyFn(mem[:n])

	mlocked := false
	if err := unix.Mlock(mem); err == nil {
		mlocked = true
	}
	// Best-effort kernel hardening flags (supported on Linux 3.4+ / 4.14+).
	_ = unix.Madvise(mem, unix.MADV_DONTDUMP)
	_ = unix.Madvise(mem, unix.MADV_WIPEONFORK)

	if err := unix.Mprotect(mem, unix.PROT_NONE); err != nil {
		clear(mem)
		runtime.KeepAlive(mem)
		if mlocked {
			_ = unix.Munlock(mem)
		}
		_ = unix.Munmap(mem)
		return nil, fmt.Errorf("storage: mprotect PROT_NONE: %w", err)
	}

	sb := &SecretBuf{
		mem:     mem,
		dataLen: n,
		mlocked: mlocked,
	}
	sb.protNone.Store(true)
	return sb, nil
}

// Len returns the number of secret bytes stored.
func (s *SecretBuf) Len() int {
	if s == nil || s.destroyed.Load() {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.destroyed.Load() {
		return 0
	}
	return s.dataLen
}

// Mlocked reports whether the underlying page was successfully pinned in RAM via mlock.
func (s *SecretBuf) Mlocked() bool {
	if s == nil || s.destroyed.Load() {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mlocked && !s.destroyed.Load()
}

// IsLockedNoAccess reports whether the buffer is currently protected with PROT_NONE.
func (s *SecretBuf) IsLockedNoAccess() bool {
	if s == nil {
		return true
	}
	return s.destroyed.Load() || s.protNone.Load()
}

// Destroyed reports whether the secret buffer has been wiped and unmapped.
func (s *SecretBuf) Destroyed() bool {
	if s == nil {
		return true
	}
	return s.destroyed.Load()
}

// LockNoAccess transitions the guarded page to PROT_NONE.
func (s *SecretBuf) LockNoAccess() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.destroyed.Load() {
		return errors.New("storage: secret buffer destroyed")
	}
	if err := unix.Mprotect(s.mem, unix.PROT_NONE); err != nil {
		return fmt.Errorf("storage: mprotect PROT_NONE: %w", err)
	}
	s.protNone.Store(true)
	return nil
}

// UnlockRead transitions the guarded page to PROT_READ.
func (s *SecretBuf) UnlockRead() error {
	if s == nil {
		return errors.New("storage: nil secret buffer")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.destroyed.Load() {
		return errors.New("storage: secret buffer destroyed")
	}
	if err := unix.Mprotect(s.mem, unix.PROT_READ); err != nil {
		return fmt.Errorf("storage: mprotect PROT_READ: %w", err)
	}
	s.protNone.Store(false)
	return nil
}

// WithBytes temporarily unlocks the guarded page as PROT_READ, invokes fn with
// the secret slice, and unconditionally restores PROT_NONE before returning.
func (s *SecretBuf) WithBytes(fn func(secret []byte) error) error {
	if s == nil {
		return ErrEmptyPassword
	}
	if fn == nil {
		return errors.New("storage: nil callback")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.destroyed.Load() || len(s.mem) == 0 || s.dataLen == 0 {
		return ErrEmptyPassword
	}
	if err := unix.Mprotect(s.mem, unix.PROT_READ); err != nil {
		return fmt.Errorf("storage: mprotect PROT_READ: %w", err)
	}
	s.protNone.Store(false)
	defer func() {
		_ = unix.Mprotect(s.mem, unix.PROT_NONE)
		s.protNone.Store(true)
	}()

	err := fn(s.mem[:s.dataLen])
	runtime.KeepAlive(s.mem)
	return err
}

// Destroy overwrites the entire mmap page with zeros, unlocks mlock, and unmaps the region.
func (s *SecretBuf) Destroy() {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.destroyed.Load() {
		return
	}
	if len(s.mem) > 0 {
		_ = unix.Mprotect(s.mem, unix.PROT_READ|unix.PROT_WRITE)
		clear(s.mem)
		runtime.KeepAlive(s.mem)
		if s.mlocked {
			_ = unix.Munlock(s.mem)
		}
		_ = unix.Munmap(s.mem)
	}
	s.mem = nil
	s.dataLen = 0
	s.mlocked = false
	s.protNone.Store(true)
	s.destroyed.Store(true)
}
