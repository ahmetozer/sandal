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

// nlinkOverride wraps a FileInfo and reports a different link count, to
// simulate a filesystem (e.g. overlayfs) that under-reports nlink.
type nlinkOverride struct {
	os.FileInfo
	st syscall.Stat_t
}

func (n nlinkOverride) Sys() any { return &n.st }

// writeLinkedTree writes body to rels[0] under root and hardlinks every
// other rel to it.
func writeLinkedTree(t *testing.T, root string, body []byte, rels ...string) {
	t.Helper()
	for i, rel := range rels {
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			if err := os.WriteFile(p, body, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.Link(filepath.Join(root, rels[0]), p); err != nil {
			t.Fatal(err)
		}
	}
}

func copyAll(t *testing.T, src, dst string, rels []string, links map[inodeKey]*linkEntry, wrap func(os.FileInfo) os.FileInfo) {
	t.Helper()
	for _, rel := range rels {
		sp := filepath.Join(src, rel)
		dp := filepath.Join(dst, rel)
		if err := os.MkdirAll(filepath.Dir(dp), 0o755); err != nil {
			t.Fatal(err)
		}
		info, err := os.Lstat(sp)
		if err != nil {
			t.Fatal(err)
		}
		if wrap != nil {
			info = wrap(info)
		}
		if err := copyOrLink(sp, dp, info, links); err != nil {
			t.Fatalf("copyOrLink %s: %v", rel, err)
		}
	}
}

// TestCopyOrLinkFreesEntryWhenAllLinksSeen: after every path of an inode
// is handled, its map entry is gone.
func TestCopyOrLinkFreesEntryWhenAllLinksSeen(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	rels := []string{"bin/busybox", "bin/sh", "sbin/init", "usr/bin/env"}
	writeLinkedTree(t, src, []byte("payload"), rels...)

	links := map[inodeKey]*linkEntry{}
	copyAll(t, src, dst, rels, links, nil)
	if len(links) != 0 {
		t.Fatalf("links map has %d entries after all links seen, want 0", len(links))
	}
	first, nl := inodeOf(t, filepath.Join(dst, rels[0]))
	if nl != uint64(len(rels)) {
		t.Fatalf("dst nlink = %d, want %d", nl, len(rels))
	}
	for _, rel := range rels[1:] {
		if ino, _ := inodeOf(t, filepath.Join(dst, rel)); ino != first {
			t.Fatalf("%s not hardlinked in dst", rel)
		}
	}
}

// TestCopyDirLinkOutsideTree: a link outside the walked tree keeps nlink
// above the number of paths seen; the in-tree paths are still linked and
// the entry is kept.
func TestCopyDirLinkOutsideTree(t *testing.T) {
	base := t.TempDir()
	src := filepath.Join(base, "tree")
	writeLinkedTree(t, base, []byte("outside"), "tree/bin/busybox", "tree/bin/sh", "elsewhere/busybox")

	rels := []string{"bin/busybox", "bin/sh"}
	links := map[inodeKey]*linkEntry{}
	copyAll(t, src, t.TempDir(), rels, links, nil)
	if len(links) != 1 {
		t.Fatalf("links map has %d entries, want 1 (one link still unseen)", len(links))
	}

	// Same through copyDir end to end.
	dst := filepath.Join(t.TempDir(), "out")
	if err := copyDir(src, dst); err != nil {
		t.Fatal(err)
	}
	a, nl := inodeOf(t, filepath.Join(dst, "bin", "busybox"))
	b, _ := inodeOf(t, filepath.Join(dst, "bin", "sh"))
	if a != b || nl != 2 {
		t.Fatalf("dst inodes %d/%d nlink %d, want one shared inode with nlink 2", a, b, nl)
	}
	for _, rel := range rels {
		got, err := os.ReadFile(filepath.Join(dst, rel))
		if err != nil || string(got) != "outside" {
			t.Fatalf("%s: %q %v", rel, got, err)
		}
	}
}

// TestCopyOrLinkUnderReportedNlink: nlink claims 2 but 4 paths share the
// inode. After the entry is freed the key reappears and is copied and
// registered again: content stays correct, at worst a duplicate copy.
func TestCopyOrLinkUnderReportedNlink(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	rels := []string{"a", "b", "c", "d"}
	writeLinkedTree(t, src, []byte("same-bytes"), rels...)

	links := map[inodeKey]*linkEntry{}
	copyAll(t, src, dst, rels, links, func(fi os.FileInfo) os.FileInfo {
		st := *fi.Sys().(*syscall.Stat_t)
		st.Nlink = 2
		return nlinkOverride{FileInfo: fi, st: st}
	})
	if len(links) != 0 {
		t.Fatalf("links map has %d entries, want 0", len(links))
	}
	for _, rel := range rels {
		got, err := os.ReadFile(filepath.Join(dst, rel))
		if err != nil || string(got) != "same-bytes" {
			t.Fatalf("%s: %q %v", rel, got, err)
		}
	}
	ia, _ := inodeOf(t, filepath.Join(dst, "a"))
	ib, _ := inodeOf(t, filepath.Join(dst, "b"))
	ic, _ := inodeOf(t, filepath.Join(dst, "c"))
	id, _ := inodeOf(t, filepath.Join(dst, "d"))
	if ia != ib || ic != id || ia == ic {
		t.Fatalf("inodes a=%d b=%d c=%d d=%d, want {a,b} and {c,d} as two separate link pairs", ia, ib, ic, id)
	}
}
