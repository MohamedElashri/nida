package migrate

import (
	"os"
	"syscall"
)

func promoteMigration(stage, dest string) error {
	// Windows cannot rename over an existing directory. Rmdir only
	// removes directories while they are empty.
	if err := syscall.Rmdir(dest); err != nil && !os.IsNotExist(err) {
		return err
	}
	return os.Rename(stage, dest)
}
