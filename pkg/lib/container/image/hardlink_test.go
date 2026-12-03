//go:build unix

package squash

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func inodeOf(t *testing.T, p string) (uint64, uint64) {
	t.Helper()
	var st syscall.Stat_t
	if err := syscall.Lstat(p, &st); err != nil {
		t.Fatal(err)
	}
	return uint64(st.Ino), uint64(st.Nlink)
}

// TestCopyDirPreservesHardlinks checks that copyDir recreates hardlinks
// (busybox-style applet links) instead of copying the data per path, and
// that dirSize counts a hardlinked file once.
func TestCopyDirPreservesHardlinks(t *testing.T) {
	src := t.TempDir()
	dst := filepath.Join(t.TempDir(), "out")

	const size = 64 << 10
	body := make([]byte, size)
	for i := range body {
		body[i] = byte(i)
	}
	for _, d := range []string{"bin", "sbin"} {
		if err := os.MkdirAll(filepath.Join(src, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	orig := filepath.Join(src, "bin", "busybox")
	if err := os.WriteFile(orig, body, 0o755); err != nil {
		t.Fatal(err)
	}
	links := []string{"bin/sh", "bin/ls", "sbin/init"}
	for _, l := range links {
		if err := os.Link(orig, filepath.Join(src, l)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(src, "bin", "plain"), []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}

	srcSize, err := dirSize(src)
	if err != nil {
		t.Fatal(err)
	}
	if srcSize != size+3 {
		t.Fatalf("dirSize(src) = %d, want %d (hardlinks counted once)", srcSize, size+3)
	}

	if err := copyDir(src, dst); err != nil {
		t.Fatalf("copyDir: %v", err)
	}

	firstIno, nlink := inodeOf(t, filepath.Join(dst, "bin", "busybox"))
	if nlink != uint64(len(links)+1) {
		t.Fatalf("dst busybox nlink = %d, want %d", nlink, len(links)+1)
	}
	for _, l := range links {
		p := filepath.Join(dst, l)
		ino, _ := inodeOf(t, p)
		if ino != firstIno {
			t.Fatalf("%s: inode %d, want %d (hardlink lost)", l, ino, firstIno)
		}
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != size {
			t.Fatalf("%s: size %d, want %d", l, len(got), size)
		}
	}
	if _, nl := inodeOf(t, filepath.Join(dst, "bin", "plain")); nl != 1 {
		t.Fatalf("plain file nlink = %d, want 1", nl)
	}

	dstSize, err := dirSize(dst)
	if err != nil {
		t.Fatal(err)
	}
	if dstSize != srcSize {
		t.Fatalf("dirSize(dst) = %d, want %d", dstSize, srcSize)
	}
	n, err := countRegularFiles(dst)
	if err != nil {
		t.Fatal(err)
	}
	if n != len(links)+2 {
		t.Fatalf("countRegularFiles(dst) = %d, want %d (every path counted)", n, len(links)+2)
	}
}
