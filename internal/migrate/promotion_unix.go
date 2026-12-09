//go:build !windows

package migrate

import "os"

func promoteMigration(stage, dest string) error {
	// Renaming a directory cannot replace a nonempty directory or a file.
	return os.Rename(stage, dest)
}
