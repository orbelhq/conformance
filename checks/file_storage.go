package checks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"time"
)

// storageLimit is far above what it takes to store or erase a file: the rules say "at once".
const storageLimit = 5 * time.Second

// fileStorage is where the core keeps the files that it receives.
type fileStorage struct {
	name string
	// pathsWith gives the files that hold this text.
	pathsWith func(ctx context.Context, text string) ([]string, error)
}

func diskStorage(folder string) fileStorage {
	return fileStorage{"disk", func(_ context.Context, text string) ([]string, error) {
		return filesWith(os.DirFS(folder), text)
	}}
}

// filesWith gives the paths of the files of a folder that hold this text. The core makes its folder with the first
// file.
func filesWith(folder fs.FS, text string) ([]string, error) {
	var found []string

	err := fs.WalkDir(folder, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.Type().IsRegular() {
			return ignoreMissing(err)
		}

		content, err := fs.ReadFile(folder, path)
		if strings.Contains(string(content), text) {
			found = append(found, path)
		}

		return ignoreMissing(err)
	})

	return found, err
}

// ignoreMissing accepts a file that is erased while the folder is read.
func ignoreMissing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}

	return err
}

func (s fileStorage) stores(ctx context.Context, file sentFile) error {
	found, err := s.pathsWith(ctx, file.content)
	if err == nil && len(found) != 1 {
		err = fmt.Errorf("the %s holds %d files with the content of the file %q, expected 1", s.name, len(found), file.name)
	}

	return err
}

// erases waits a few seconds until nothing of this file is left.
func (s fileStorage) erases(ctx context.Context, file sentFile) error {
	return askWithin(ctx, storageLimit, func() error { return s.holdsNothingOf(ctx, file) })
}

func (s fileStorage) holdsNothingOf(ctx context.Context, file sentFile) error {
	found, err := s.pathsWith(ctx, file.mark)
	if err == nil && len(found) > 0 {
		err = fmt.Errorf("the %s still holds a file that nobody keeps: %q", s.name, found)
	}

	return err
}

// erasesAtNextCleaning waits longer than a minute: the core cleans every minute, and then needs a moment.
func (s fileStorage) erasesAtNextCleaning(ctx context.Context, file sentFile) error {
	return askWithin(ctx, time.Minute+20*time.Second, func() error { return s.holdsNothingOf(ctx, file) })
}

func (p documentProject) workerErases(ctx context.Context, file sentFile) error {
	return p.whileWorkerRuns(ctx, func() error { return p.erasesAtNextCleaning(ctx, file) })
}
