//go:build unix

package squashfs

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// TestWriterHardlinksStoredOnce builds an image from a tree holding N
// hardlinks to one 1 MiB random (incompressible) file, spread over two
// directories, and checks the data is written once, the regular-file count
// still reports every path, and (when unsquashfs is installed) each link
// reads back correctly with nlink == N.
func TestWriterHardlinksStoredOnce(t *testing.T) {
	const n = 64
	const size = 1 << 20

	src := t.TempDir()
	payload := make([]byte, size)
	if _, err := rand.Read(payload); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"bin", "sbin"} {
		if err := os.MkdirAll(filepath.Join(src, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	orig := filepath.Join(src, "bin", "busybox")
	if err := os.WriteFile(orig, payload, 0o755); err != nil {
		t.Fatal(err)
	}
	rels := []string{"bin/busybox"}
	for i := 1; i < n; i++ {
		dir := "bin"
		if i%2 == 0 {
			dir = "sbin"
		}
		rel := dir + "/" + fmt.Sprintf("applet%03d", i)
		if err := os.Link(orig, filepath.Join(src, rel)); err != nil {
			t.Fatal(err)
		}
		rels = append(rels, rel)
	}
	// A plain file alongside the links must stay a basic single-link file.
	if err := os.WriteFile(filepath.Join(src, "bin", "plain"), []byte("plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	rels = append(rels, "bin/plain")

	for _, mode := range []string{"dir", "paths"} {
		t.Run(mode, func(t *testing.T) {
			img := filepath.Join(t.TempDir(), "hl.sqfs")
			out, err := os.Create(img)
			if err != nil {
				t.Fatal(err)
			}
			w, err := NewWriter(out)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "dir" {
				err = w.CreateFromDir(src)
			} else {
				err = w.CreateFromPaths(src, rels)
			}
			if err != nil {
				t.Fatal(err)
			}
			out.Close()

			fi, err := os.Stat(img)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%d hardlinks to a %d-byte file -> image %d bytes", n, size, fi.Size())
			if fi.Size() > size+size/4 {
				t.Fatalf("image is %d bytes, want ~%d (data duplicated per link?)", fi.Size(), size)
			}

			cnt, err := CountRegularFiles(img)
			if err != nil {
				t.Fatal(err)
			}
			if cnt != n+1 {
				t.Fatalf("CountRegularFiles = %d, want %d", cnt, n+1)
			}

			if _, err := exec.LookPath("unsquashfs"); err != nil {
				t.Skip("unsquashfs not installed; skipping read-back")
			}
			verifyHardlinksWithUnsquashfs(t, img, rels[:n], payload)
		})
	}
}

func verifyHardlinksWithUnsquashfs(t *testing.T, img string, links []string, payload []byte) {
	t.Helper()
	// unsquashfs listings carry no nlink column, so check the superblock
	// inode count instead: root, bin, sbin, the shared file inode and
	// bin/plain -> 5 inodes, not n+4.
	stat, err := exec.Command("unsquashfs", "-stat", img).CombinedOutput()
	if err != nil {
		t.Fatalf("unsquashfs -stat: %v\n%s", err, stat)
	}
	inodes := -1
	for _, line := range strings.Split(string(stat), "\n") {
		if rest, ok := strings.CutPrefix(line, "Number of inodes "); ok {
			inodes, _ = strconv.Atoi(strings.TrimSpace(rest))
		}
	}
	if inodes != 5 {
		t.Fatalf("unsquashfs reports %d inodes, want 5\n%s", inodes, stat)
	}

	listing, err := exec.Command("unsquashfs", "-lls", img).CombinedOutput()
	if err != nil {
		t.Fatalf("unsquashfs -lls: %v\n%s", err, listing)
	}
	for _, rel := range links {
		if !strings.Contains(string(listing), "squashfs-root/"+rel+"\n") {
			t.Fatalf("%s missing from unsquashfs -lls listing", rel)
		}
	}

	dest := filepath.Join(t.TempDir(), "x")
	if o, err := exec.Command("unsquashfs", "-no-xattrs", "-d", dest, img).CombinedOutput(); err != nil {
		t.Fatalf("unsquashfs extract: %v\n%s", err, o)
	}
	var firstIno uint64
	for i, rel := range links {
		p := filepath.Join(dest, rel)
		got, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("%s: content mismatch", rel)
		}
		var st syscall.Stat_t
		if err := syscall.Stat(p, &st); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			firstIno = uint64(st.Ino)
		} else if uint64(st.Ino) != firstIno {
			t.Fatalf("%s: extracted as separate inode, want hardlink", rel)
		}
	}
}
