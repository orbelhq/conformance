package program

import (
	"bufio"
	"os/exec"
	"syscall"
	"testing"
)

func TestCountsTheMemoryOfWhatAProgramStarted(t *testing.T) {
	t.Parallel()

	const taken = 40_000_000

	child := `(text=$(head -c 40000000 /dev/zero | tr '\0' a); echo ready; sleep 60; echo end) & wait`
	command := exec.CommandContext(t.Context(), "bash", "-c", child)
	command.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	output, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}

	if err = command.Start(); err != nil {
		t.Fatal(err)
	}

	server := &Server{command: command}

	t.Cleanup(func() {
		if err = server.killGroup(); err != nil {
			t.Error(err)
		}

		if err = command.Wait(); err == nil {
			t.Error("the program ended well, expected a kill")
		}
	})

	if _, err = bufio.NewReader(output).ReadString('\n'); err != nil {
		t.Fatal(err)
	}

	memory, err := server.MemoryInUse()
	if err != nil || memory < taken || memory > 5*taken {
		t.Errorf("the program takes %d bytes, expected at least %d: %v", memory, taken, err)
	}
}
