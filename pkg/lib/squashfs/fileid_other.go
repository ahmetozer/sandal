//go:build !unix

package squashfs

import "io/fs"

type fileKey struct {
	dev uint64
	ino uint64
}

// hardlinkKey is unsupported on non-unix platforms; every file is treated
// as having a single link.
func hardlinkKey(info fs.FileInfo) (key fileKey, nlink uint64, ok bool) {
	return fileKey{}, 0, false
}
