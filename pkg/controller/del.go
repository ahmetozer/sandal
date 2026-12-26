package controller

import (
	"fmt"
	"os"

	"github.com/ahmetozer/sandal/pkg/container/config"
)

func DeleteContainer(Name string) error {
	containerListMu.Lock()
	defer containerListMu.Unlock()
	// While the state file is still there (read-only disk) the copy stays
	// too, or the next daemon would go back to the older record.
	if _, err := os.Stat(config.ConfigFileLoc(Name)); os.IsNotExist(err) {
		os.Remove(config.UnsavedFileLoc(Name))
	}
	for i := range containerList {
		if containerList[i].Name == Name {
			containerList[i] = containerList[len(containerList)-1]
			containerList = containerList[:len(containerList)-1]
			return nil
		}
	}
	return fmt.Errorf("container not found")
}
