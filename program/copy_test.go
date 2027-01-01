package program

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCopiesAProjectWithoutTheOnesInItsFolder(t *testing.T) {
	t.Parallel()

	original := t.TempDir()
	kept := []string{"program", "src/Users/user.txt", "faults/shared.txt"}
	left := []string{"mfa/program", "mfa/src/user.txt", "faults/double/program"}

	for _, name := range append(kept, left...) {
		file := filepath.Join(original, name)
		if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o700), os.WriteFile(file, []byte(name), 0o600)); err != nil {
			t.Fatal(err)
		}
	}

	if err := os.Symlink("program", filepath.Join(original, "link")); err != nil {
		t.Fatal(err)
	}

	copied, err := Program{Directory: original}.Copy(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	for _, name := range append(kept, "link") {
		if _, err := os.Lstat(filepath.Join(copied.Directory, name)); err != nil {
			t.Errorf("the copy lacks %s: %v", name, err)
		}
	}

	for _, name := range left {
		if _, err := os.Lstat(filepath.Join(copied.Directory, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the copy holds %s, of another project", name)
		}
	}
}

func TestCopiesTheDatesOfTheFiles(t *testing.T) {
	t.Parallel()

	original := t.TempDir()
	lastYear := time.Now().AddDate(-1, 0, 0).Truncate(time.Second)
	file := filepath.Join(original, "user.txt")

	if err := errors.Join(os.WriteFile(file, nil, 0o600), os.Chtimes(file, lastYear, lastYear)); err != nil {
		t.Fatal(err)
	}

	copied, err := Program{Directory: original}.Copy(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	found, err := os.Stat(filepath.Join(copied.Directory, "user.txt"))
	if err != nil {
		t.Fatal(err)
	}

	if !found.ModTime().Equal(lastYear) {
		t.Errorf("the copy is from %s, and the file from %s", found.ModTime(), lastYear)
	}
}
