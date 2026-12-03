//go:build linux

package loopdev

import (
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/ahmetozer/sandal/pkg/env"
	"golang.org/x/sys/unix"
)

const (
	// https://github.com/util-linux/util-linux/blob/master/include/loopdev.h#L46
	LOOP_SET_FD        = 0x4C00
	LOOP_CLR_FD        = 0x4C01
	LOOP_SET_STATUS64  = 0x4C04
	LOOP_SET_DIRECT_IO = 0x4C08
	LOOP_CTL_ADD       = 0x4C80
	LOOP_CTL_REMOVE    = 0x4C81
	LOOP_CTL_GET_FREE  = 0x4C82
)

var (
	// LOOP_DEVICE_PREFIX is where loop device nodes live (loopN appended).
	// Android puts them under /dev/block/loop.
	LOOP_DEVICE_PREFIX = env.Get("LOOP_DEVICE_PREFIX", "/dev/loop")
	// LOOP_CONTROL_PATH is the loop-control node. It stays /dev/loop-control
	// even where the device nodes do not (Android), so it is independent of
	// LOOP_DEVICE_PREFIX.
	LOOP_CONTROL_PATH = env.Get("LOOP_CONTROL_PATH", "/dev/loop-control")
)

// find free loop device
func FindFreeLoopDevice() (Config, error) {

	c := Config{}
	loopControl, err := os.OpenFile(LOOP_CONTROL_PATH, os.O_RDWR, 0)
	if err != nil {
		return c, fmt.Errorf("could not open loop control device: %v", err)
	}
	defer loopControl.Close()
	dev, _, errno := unix.Syscall(unix.SYS_IOCTL, loopControl.Fd(), LOOP_CTL_GET_FREE, 0)
	if errno != 0 {
		return c, fmt.Errorf("could not get free loop device: %v", os.NewSyscallError("ioctl", errno))
	}

	c.No = int(dev)
	c.Path = LOOP_DEVICE_PREFIX + strconv.Itoa(c.No)

	// Create the loop device node if it doesn't exist (e.g. inside containers
	// where devtmpfs doesn't auto-populate, or on Android before ueventd has
	// caught up with a freshly allocated loop device).
	if _, err := os.Stat(c.Path); os.IsNotExist(err) {
		if err := mknodLoop(c.Path, c.No); err != nil {
			return c, err
		}
	}

	return c, nil
}

// mknodLoop creates the block device node for loop number no at path. The
// device number comes from /sys/block/loopN/dev: minor is not always N (with
// loop.max_part > 0, as on Android, it is N << part_shift), so 7:N would point
// at a different or missing device and later fail with ENXIO.
func mknodLoop(path string, no int) error {
	major, minor, err := sysfsDevNumber(no)
	if err != nil {
		// sysfs unreadable: fall back to the classic numbering.
		major, minor = 7, uint32(no)
	}
	err = unix.Mknod(path, unix.S_IFBLK|0660, int(unix.Mkdev(major, minor)))
	if err != nil && err != unix.EEXIST { // EEXIST: ueventd won the race
		return fmt.Errorf("could not create loop device node %s: %v", path, err)
	}
	return nil
}

// sysfsDevNumber reads "major:minor" for loop number no from sysfs.
func sysfsDevNumber(no int) (uint32, uint32, error) {
	data, err := os.ReadFile("/sys/block/loop" + strconv.Itoa(no) + "/dev")
	if err != nil {
		return 0, 0, err
	}
	return parseDevNumber(string(data))
}

// parseDevNumber parses a sysfs "major:minor" device number.
func parseDevNumber(s string) (uint32, uint32, error) {
	maj, min, ok := strings.Cut(strings.TrimSpace(s), ":")
	if !ok {
		return 0, 0, fmt.Errorf("malformed device number %q", s)
	}
	major, err := strconv.ParseUint(maj, 10, 32)
	if err != nil {
		return 0, 0, fmt.Errorf("malformed device number %q: %v", s, err)
	}
	minor, err := strconv.ParseUint(min, 10, 32)
	if err != nil {
		return 0, 0, fmt.Errorf("malformed device number %q: %v", s, err)
	}
	return uint32(major), uint32(minor), nil
}
