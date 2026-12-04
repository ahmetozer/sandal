//go:build !unix

package squash

import "os"

type inodeKey struct {
	dev uint64
	ino uint64
}

// hardlinkKey is unsupported on non-unix platforms; every file is treated
// as having a single link.
func hardlinkKey(info os.FileInfo) (key inodeKey, nlink uint64, ok bool) {
	return inodeKey{}, 0, false
}
