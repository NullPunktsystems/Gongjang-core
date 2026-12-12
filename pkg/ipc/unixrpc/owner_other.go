//go:build !unix

package unixrpc

import "os"

func ownerUID(os.FileInfo) (int, bool) { return 0, false }
