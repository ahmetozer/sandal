package controller

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path"
	"slices"
	"sync"

	"github.com/ahmetozer/sandal/pkg/container/config"
	"github.com/ahmetozer/sandal/pkg/env"
)

var (
	Containers      func() ([]*config.Config, error)
	containerList   []*config.Config
	containerListMu sync.RWMutex
)

func init() {
	Containers = containersInit
}

// Run at first call and attach selected method as primary method
func containersInit() ([]*config.Config, error) {
	if len(os.Args) > 1 && os.Args[1] == "daemon" {
		Containers = containersFromMemory
		currentConrollerType = ControllerTypeMemory
		// firstly load by disk
		initial, _ := containersFromDir()
		containerListMu.Lock()
		containerList = initial
		containerListMu.Unlock()
		return Containers()
	}

	if err := pingServerSocket(); err == nil {
		Containers = containersFromServer
		currentConrollerType = ControllerTypeServer
		return Containers()
	} else {
		slog.Debug("containersInit", slog.String("action", "pingServerSocket"), slog.Any("err", err))
	}

	Containers = containersFromDir
	currentConrollerType = ControllerTypeDisk
	return Containers()

}

// containersFromMemory returns a snapshot of the in-memory container list.
// Each returned Config is a deep clone of the live entry — the controller
// retains sole ownership of the pointers it stores in containerList, so
// callers can read or mutate the returned Configs freely without racing
// concurrent daemon goroutines that hold or update other clones. Mutations
// must be persisted via SetContainer to become visible to other readers.
func containersFromMemory() ([]*config.Config, error) {
	containerListMu.RLock()
	defer containerListMu.RUnlock()
	out := make([]*config.Config, len(containerList))
	for i, c := range containerList {
		out[i] = c.Clone()
	}
	return out, nil
}

func containersFromServer() ([]*config.Config, error) {
	var confs []*config.Config

	response, err := httpc.Get("http://unix/containers")
	if err != nil {
		slog.Warn("fromServer", slog.Any("err", err), slog.Any("next", "retrying from files"))
		return containersFromDir()
	}
	defer response.Body.Close()

	json.NewDecoder(response.Body).Decode(&confs)
	slog.Debug("containersFromServer")
	return confs, nil
}

// containersFromDir reads the state files, and in place of an older one the
// copy the daemon kept because it could not write the file.
func containersFromDir() ([]*config.Config, error) {
	confs, err := readStateDir(env.BaseStateDir)
	if _, serr := os.Stat(config.UnsavedDir()); serr != nil {
		return confs, err // usual case; do not create the dir by reading it
	}
	unsaved, _ := readStateDir(config.UnsavedDir())
	for _, u := range unsaved {
		i := slices.IndexFunc(confs, func(c *config.Config) bool { return c.Name == u.Name })
		if i < 0 {
			confs = append(confs, u)
		} else if u.Generation > confs[i].Generation {
			confs[i] = u
		}
	}
	return confs, err
}

func readStateDir(dir string) ([]*config.Config, error) {
	var confs []*config.Config
	StateDirCreate := false
	// Create statedir for ready to allocation and query
CreateStateDir:
	entries, err := os.ReadDir(dir)
	slog.Debug("containersFromDir", slog.Any("entries", entries), slog.Any("err", err))
	if err != nil {
		if os.IsNotExist(err) {
			if StateDirCreate {
				return nil, fmt.Errorf("there is no config exist")
			} else {
				os.MkdirAll(dir, 0o0755)
				StateDirCreate = true
				goto CreateStateDir
			}

		}
		return nil, err
	}
	for _, e := range entries {
		// Only <name>.json is a state file; skip temp files from an
		// in-flight or killed atomic write and anything else in the dir.
		if _, ok := config.NameFromConfigFile(e.Name()); !ok {
			continue
		}
		if !e.IsDir() {
			filepath := path.Join(dir, e.Name())
			c, err := LoadFile(filepath)
			if err == nil {
				confs = append(confs, c)
			} else {
				slog.Warn("containersFromDir", slog.Any("action", "LoadConfig"), slog.Any("filepath", filepath), slog.Any("err", err))
			}
		}
	}
	return confs, nil
}
