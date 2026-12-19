//go:build !windows

package server

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

func readRegularFileNoFollow(path string, maxBytes int64) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, errors.New("signoff: symlink path is forbidden")
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()

	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, errors.New("signoff: path must be a regular file")
	}
	if fi.Size() > maxBytes {
		return nil, fmt.Errorf("signoff: file exceeds size limit (%d bytes)", maxBytes)
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("signoff: file exceeds size limit (%d bytes)", maxBytes)
	}
	return raw, nil
}
