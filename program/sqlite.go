package program

import (
	"os"
	"path/filepath"
)

// EmptySQLite creates an empty database, as `orbel start` does: no command of the program creates one. It gives its
// address.
func EmptySQLite(folder, name string) (string, error) {
	path := filepath.Join(folder, name)

	return "sqlite:" + path, os.WriteFile(path, nil, 0o600)
}
