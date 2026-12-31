package program

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
)

// Copy gives the same witness in a new folder, that a check can change. The folder of a witness can hold other
// projects, each with its own `program`: they stay where they are.
func (p Program) Copy(folder string) (Program, error) {
	files, canReadLinks := os.DirFS(p.Directory).(fs.ReadLinkFS)
	if !canReadLinks {
		return Program{}, errors.New("this system cannot copy the links of a witness")
	}

	copied := p
	copied.Directory = filepath.Join(folder, "witness")

	return copied, os.CopyFS(copied.Directory, oneProject{files})
}

// oneProject shows the files of a project without the other projects in its folder.
type oneProject struct {
	fs.ReadLinkFS
}

// ReadDir lists a folder, as fs.ReadDirFS asks.
func (p oneProject) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(p.ReadLinkFS, name)

	return slices.DeleteFunc(entries, func(entry fs.DirEntry) bool {
		return entry.IsDir() && p.isProject(path.Join(name, entry.Name()))
	}), err
}

func (p oneProject) isProject(folder string) bool {
	found, err := fs.Stat(p.ReadLinkFS, path.Join(folder, "program"))

	return err == nil && found.Mode().IsRegular()
}
