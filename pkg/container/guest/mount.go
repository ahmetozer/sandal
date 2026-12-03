//go:build linux

package guest

import (
	"fmt"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/ahmetozer/sandal/pkg/container/config"
	cmount "github.com/ahmetozer/sandal/pkg/container/mount"
	"github.com/ahmetozer/sandal/pkg/lib/dnsfallback"
	"golang.org/x/sys/unix"
)

const (
	sandalChildWorkdir = "/.sandal"
)

func childSysMounts(c *config.Config) error {

	err := cmount.Mount("", "/", "", unix.MS_PRIVATE|unix.MS_REC, "")
	if err != nil {
		slog.Error("base private mount failed")
		return err
	}
	err = cmount.Mount(path.Join(c.RootfsDir), path.Join(c.RootfsDir), "", unix.MS_BIND|unix.MS_REC, "")
	if err != nil {
		slog.Error("base private mount failed")
		return err
	}

	err = mountVolumes(c)
	if err != nil {
		slog.Error("mounting volumes failed")
		return err
	}

	resolvFile := read("/etc/resolv.conf")
	if (c.Resolv == "cp" || c.Resolv == "cp-n") && !dnsfallback.HasNameserver(*resolvFile) {
		// Host has no usable resolv.conf (Android): use Android's net.dnsN
		// servers instead of an empty file. Read before pivot_root, while the
		// host's getprop is still reachable.
		if servers := dnsfallback.Servers(); len(servers) > 0 {
			fallback := dnsfallback.ResolvConf(servers)
			resolvFile = &fallback
		}
	}
	hostsFile := read("/etc/hosts")

	oldroot := path.Join(c.RootfsDir, ".old_root")
	newroot := path.Join(c.RootfsDir)
	os.Mkdir(oldroot, 0700)
	if err := unix.PivotRoot(newroot, oldroot); err != nil {
		slog.Error("pivoting root failed", "newroot", newroot, "oldroot", oldroot)
		return err
	}

	err = cmount.Mount("tmpfs", sandalChildWorkdir, "tmpfs", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC, "size=65536k,mode=755")
	if err != nil {
		slog.Error("mounting tmpfs failed")
		return err
	}

	err = cmount.Mount("", sandalChildWorkdir, "", unix.MS_PRIVATE|unix.MS_REC, "")
	if err != nil {
		slog.Error("privating filesystem failed")
		return err
	}

	err = createResolv(c, resolvFile)
	if err != nil {
		slog.Debug(string(*resolvFile))
		return err
	}
	err = createHosts(c, hostsFile)
	if err != nil {
		slog.Debug(string(*hostsFile))
		return err
	}

	if err := os.Chdir("/"); err != nil {
		return err
	}

	err = cmount.Mount("proc", "/proc", "proc", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC|unix.MS_RELATIME, "")
	if err != nil {
		return err
	}

	// Bind mount custom proc files if resource limits are set
	if c.MemoryLimit != "" {
		meminfoPath := "/.sandal-proc/meminfo"
		if _, err := os.Stat(meminfoPath); err == nil {
			err = cmount.Mount(meminfoPath, "/proc/meminfo", "", unix.MS_BIND, "")
			if err != nil {
				slog.Warn("failed to mount custom meminfo", "error", err)
			} else {
				slog.Debug("mounted custom meminfo")
			}
		}
	}

	if c.CPULimit != "" {
		cpuinfoPath := "/.sandal-proc/cpuinfo"
		if _, err := os.Stat(cpuinfoPath); err == nil {
			err = cmount.Mount(cpuinfoPath, "/proc/cpuinfo", "", unix.MS_BIND, "")
			if err != nil {
				slog.Warn("failed to mount custom cpuinfo", "error", err)
			} else {
				slog.Debug("mounted custom cpuinfo")
			}
		}
	}

	if c.Devtmpfs != "/dev" {
		err = cmount.Mount("tmpfs", "/dev", "tmpfs", unix.MS_RELATIME, "size=65536k,mode=755")
		if err != nil {
			return err
		}

	}
	if c.Devtmpfs != "" {
		err = cmount.Mount("tmpfs", c.Devtmpfs, "devtmpfs", unix.MS_NOSUID, "size=65536k,mode=755")
		if err != nil {
			return err
		}
	}

	_, err = os.Stat("/tmp")
	if err != nil {
		if os.IsNotExist(err) {
			err = cmount.Mount("tmpfs", "/tmp", "tmpfs", unix.MS_NOSUID, "size=65536k,mode=1777")
			if err != nil {
				return err
			}
		}
	}
	err = os.Chmod("/tmp", 0o1777)
	if err != nil {
		return err
	}

	err = mountSysfs(c)
	if err != nil {
		return err
	}

	if !c.NS.Get("cgroup").IsHost {
		err = cmount.Mount("cgroup2", "/sys/fs/cgroup", "cgroup2", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC|unix.MS_RELATIME, "nsdelegate,memory_recursiveprot")
		if err != nil {
			return err
		}

	}

	err = cmount.Mount("devpts", "/dev/pts", "devpts", unix.MS_NOSUID|unix.MS_NOEXEC|unix.MS_RELATIME, "gid=5,mode=620,ptmxmode=666")
	if err != nil {
		return err
	}

	err = cmount.Mount("shm", "/dev/shm", "tmpfs", unix.MS_NOSUID|unix.MS_NODEV|unix.MS_NOEXEC|unix.MS_RELATIME, "size=64000k")
	if err != nil {
		return err
	}

	// mount as private then unmount to remove access to old root

	err = cmount.Mount("", sandalChildWorkdir, "", unix.MS_PRIVATE|unix.MS_REC, "")
	if err != nil {
		return err
	}

	if err := unix.Unmount(sandalChildWorkdir, unix.MNT_DETACH); err != nil {
		slog.Error("childSysMounts", slog.String("action", "unmount"), slog.String("path", sandalChildWorkdir), slog.Any("error", err))
		return err
	}
	os.Remove(sandalChildWorkdir)
	return nil

}

// mountSysfs mounts the container's read-only /sys. From a user namespace
// the kernel only mounts a sysfs that is no more writable than one already
// visible (mount_too_revealing), so where the host's /sys is read-only the
// new mount has to be read-only itself: "ro" only sets the superblock flag.
func mountSysfs(c *config.Config) error {
	flags := uintptr(unix.MS_NODEV | unix.MS_NOEXEC | unix.MS_NOSUID | unix.MS_RELATIME)
	if !c.NS.Get("user").IsHost {
		flags |= unix.MS_RDONLY
	}
	return cmount.Mount("sysfs", "/sys", "sysfs", flags, "ro")
}

func purgeOldRoot(c *config.Config) error {
	cmount.Mount("", "/.old_root", "", unix.MS_PRIVATE|unix.MS_REC, "")
	if err := unix.Unmount("/.old_root", unix.MNT_DETACH); err != nil {
		return fmt.Errorf("unable to unmount /.old_root: %w", err)
	}
	os.Remove("/.old_root")

	if c.ReadOnly {
		if c.NS.Get("user").IsHost {
			cmount.Mount("/", "/", "", unix.MS_REMOUNT|unix.MS_RDONLY, "")
		} else if err := cmount.Mount("/", "/", "", unix.MS_REMOUNT|unix.MS_BIND|unix.MS_RDONLY, ""); err != nil {
			// The overlay's superblock belongs to the host's user namespace
			// and cannot be remounted from the container's, but the
			// container's own mount of it can be made read-only.
			return fmt.Errorf("unable to make / read-only: %w", err)
		}
	}
	return nil
}


func mountVolumes(c *config.Config) error {
	for _, v := range c.Volumes {

		m := strings.Split(v, ":")
		switch len(m) {
		//only path forwarded, destination and mount options will be generated
		case 1:
			m = append(m, m[0], "")
		// destination path is provided but options are not provided
		case 2:
			m = append(m, "")
		case 3:
		default: // Including length zero 0
			return fmt.Errorf("unexpected mount configuration '%s'", v)
		}

		src := cmount.ResolvePath(m[0])

		// Validate source is an absolute path
		if !filepath.IsAbs(src) {
			return fmt.Errorf("volume source must be an absolute path, got %q", src)
		}

		// Validate destination doesn't escape rootfs via ".." components
		dest := m[1]
		cleanDest := filepath.Clean(dest)
		if strings.HasPrefix(cleanDest, "..") || strings.Contains(cleanDest, "/../") {
			return fmt.Errorf("volume destination %q escapes container rootfs", dest)
		}

		target := filepath.Join(c.RootfsDir, cleanDest)

		// Ensure the resolved target is strictly within the rootfs directory
		absRootfs, err := filepath.Abs(c.RootfsDir)
		if err != nil {
			return fmt.Errorf("unable to resolve rootfs path: %w", err)
		}
		absTarget, err := filepath.Abs(target)
		if err != nil {
			return fmt.Errorf("unable to resolve volume target path: %w", err)
		}
		if absTarget != absRootfs && !strings.HasPrefix(absTarget, absRootfs+"/") {
			return fmt.Errorf("volume destination %q resolves outside container rootfs", dest)
		}

		err = cmount.Mount(src, target, "", unix.MS_BIND, m[2])
		if err != nil {
			return err
		}
	}
	return nil
}

