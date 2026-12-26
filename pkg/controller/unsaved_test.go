//go:build linux

package controller

import (
	"os"
	"testing"

	"github.com/ahmetozer/sandal/pkg/container/config"
	"github.com/ahmetozer/sandal/pkg/env"
)

// Sets and deletes also touch the run dir: not the host's.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "sandal-run")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	env.RunDir = dir
	m.Run()
}

func writeRecord(t *testing.T, path string, c config.Config) {
	t.Helper()
	if err := writeContainerFile(path, c.Json()); err != nil {
		t.Fatal(err)
	}
}

func useUnsavedDirs(t *testing.T) {
	t.Helper()
	useStateDir(t)
	prev := env.RunDir
	env.RunDir = t.TempDir()
	t.Cleanup(func() { env.RunDir = prev })
}

// The newer generation wins, and a record in only one of the dirs is kept.
func TestContainersFromDirMergesUnsaved(t *testing.T) {
	useUnsavedDirs(t)
	writeRecord(t, config.ConfigFileLoc("stale"), config.Config{Name: "stale", ContPid: 1, Generation: 5})
	writeRecord(t, config.UnsavedFileLoc("stale"), config.Config{Name: "stale", ContPid: 2, Generation: 9})
	writeRecord(t, config.ConfigFileLoc("newer"), config.Config{Name: "newer", ContPid: 2, Generation: 10})
	writeRecord(t, config.UnsavedFileLoc("newer"), config.Config{Name: "newer", ContPid: 1, Generation: 9})
	writeRecord(t, config.ConfigFileLoc("disk"), config.Config{Name: "disk", ContPid: 2})
	writeRecord(t, config.UnsavedFileLoc("ram"), config.Config{Name: "ram", ContPid: 2})
	confs, err := containersFromDir()
	if err != nil || len(confs) != 4 {
		t.Fatalf("%d records, %v", len(confs), err)
	}
	for _, c := range confs {
		if c.ContPid != 2 {
			t.Errorf("%s: the older record was used", c.Name)
		}
	}
}

// A run without a daemon starts at generation 1 again, below the copy's.
func TestSetContainerByDiskDropsUnsaved(t *testing.T) {
	useUnsavedDirs(t)
	writeRecord(t, config.UnsavedFileLoc("web"), config.Config{Name: "web", ContPid: 1, Generation: 9})
	if err := setContainerByDisk(&config.Config{Name: "web", ContPid: 2}); err != nil {
		t.Fatal(err)
	}
	confs, _ := containersFromDir()
	if len(confs) != 1 || confs[0].ContPid != 2 {
		t.Fatalf("%+v", confs)
	}
}

// The copy goes with the state file, not before it.
func TestDeleteContainerUnsaved(t *testing.T) {
	useUnsavedDirs(t)
	writeRecord(t, config.ConfigFileLoc("web"), config.Config{Name: "web"})
	writeRecord(t, config.UnsavedFileLoc("web"), config.Config{Name: "web"})
	DeleteContainer("web")
	if _, err := os.Stat(config.UnsavedFileLoc("web")); err != nil {
		t.Errorf("copy deleted while the state file is there: %v", err)
	}
	os.Remove(config.ConfigFileLoc("web"))
	DeleteContainer("web")
	if _, err := os.Stat(config.UnsavedFileLoc("web")); !os.IsNotExist(err) {
		t.Errorf("copy left without a state file: %v", err)
	}
}
