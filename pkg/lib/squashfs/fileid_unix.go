//go:build unix

package squashfs

import (
	"io/fs"
	"syscall"
)

// fileKey identifies a file on disk by (device, inode) so hardlinks can be
// detected while walking a tree.
type fileKey struct {
	dev uint64
	ino uint64
}

// hardlinkKey returns the (dev, ino) identity of info and its link count.
// ok is false when the platform stat data is unavailable.
func hardlinkKey(info fs.FileInfo) (key fileKey, nlink uint64, ok bool) {
	st, isStat := info.Sys().(*syscall.Stat_t)
	if !isStat || st == nil {
		return fileKey{}, 0, false
	}
	return fileKey{dev: uint64(st.Dev), ino: uint64(st.Ino)}, uint64(st.Nlink), true
}
