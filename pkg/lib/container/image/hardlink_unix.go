//go:build unix

package squash

import (
	"os"
	"syscall"
)

// inodeKey identifies a file on disk by (device, inode).
type inodeKey struct {
	dev uint64
	ino uint64
}

// hardlinkKey returns the (dev, ino) identity of info and its link count.
// ok is false when the platform stat data is unavailable.
func hardlinkKey(info os.FileInfo) (key inodeKey, nlink uint64, ok bool) {
	st, isStat := info.Sys().(*syscall.Stat_t)
	if !isStat || st == nil {
		return inodeKey{}, 0, false
	}
	return inodeKey{dev: uint64(st.Dev), ino: uint64(st.Ino)}, uint64(st.Nlink), true
}
