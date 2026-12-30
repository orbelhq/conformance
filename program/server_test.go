package program

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSaysHowAServerStoppedAtTheStart(t *testing.T) {
	t.Parallel()

	for directory, says := range map[string]string{
		"exits":     "exit status 3: ",
		"is-killed": "signal: killed: ",
	} {
		t.Run(directory, func(t *testing.T) {
			t.Parallel()

			witness, err := New("testdata/"+directory, "")
			if err != nil {
				t.Fatal(err)
			}

			_, err = witness.ServeWithoutMigrating(t.Context(), Settings{})
			if err == nil || !strings.Contains(err.Error(), says) {
				t.Errorf("the error is %v, expected %q in it", err, says)
			}
		})
	}
}

func TestEndsWhatAProgramLeavesBehindIt(t *testing.T) {
	t.Parallel()

	witness, err := New("testdata/leaves-a-child", "")
	if err != nil {
		t.Fatal(err)
	}

	childFile := filepath.Join(t.TempDir(), "written")
	if _, err = witness.ServeWithoutMigrating(t.Context(), Settings{"CHILD_FILE": childFile}); err == nil {
		t.Fatal("the program answers, expected a stop")
	}

	// The child writes its file after one second.
	time.Sleep(2 * time.Second)

	if _, err = os.Stat(childFile); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the child of a program that ended still ran: %v", err)
	}
}
