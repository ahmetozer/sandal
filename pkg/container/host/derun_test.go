//go:build linux

package host

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ahmetozer/sandal/pkg/container/config"
	"github.com/ahmetozer/sandal/pkg/env"
)

// Removing a container also removes the daemon's copy of a record it could
// not write, also when there never was a state file.
func TestDeRunContainerDropsUnsavedCopy(t *testing.T) {
	for _, hasFile := range []bool{true, false} {
		dir := t.TempDir()
		prevLib, prevRun, prevState := env.LibDir, env.RunDir, env.BaseStateDir
		env.LibDir = filepath.Join(dir, "lib")
		env.RunDir = filepath.Join(dir, "run")
		env.BaseStateDir = filepath.Join(dir, "lib", "state")
		t.Cleanup(func() { env.LibDir, env.RunDir, env.BaseStateDir = prevLib, prevRun, prevState })

		c := &config.Config{Name: "gone", Remove: true, Status: "killed", RootfsDir: filepath.Join(env.RunDir, "rootfs", "gone")}
		withRecord(t, c)
		files := []string{config.UnsavedFileLoc(c.Name)}
		if hasFile {
			files = append(files, c.ConfigFileLoc())
		}
		for _, d := range []string{config.UnsavedDir(), env.BaseStateDir} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		for _, f := range files {
			if err := os.WriteFile(f, c.Json(), 0o644); err != nil {
				t.Fatal(err)
			}
		}

		DeRunContainer(c)
		for _, f := range files {
			if _, err := os.Stat(f); !os.IsNotExist(err) {
				t.Errorf("state file %v: %s still exists (%v)", hasFile, f, err)
			}
		}
	}
}
