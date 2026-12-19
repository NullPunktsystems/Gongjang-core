//go:build windows

package server

import (
	"errors"
	"fmt"
	"io"
	"os"
)

func readRegularFileNoFollow(path string, maxBytes int64) ([]byte, error) {
	li, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if li.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("signoff: symlink path is forbidden")
	}
	f, err := os.Open(path)
	if err != nil {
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
	if !os.SameFile(li, fi) {
		return nil, errors.New("signoff: file changed during open")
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
