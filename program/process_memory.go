package program

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
	"syscall"
)

// MemoryInUse is how many bytes the program and the processes of its group hold, without those that the system can take
// back. A container kills the program once they go over its limit.
func (s *Server) MemoryInUse() (int64, error) {
	processes := os.DirFS("/proc")

	files, err := fs.Glob(processes, "[0-9]*/smaps_rollup")
	if err == nil && len(files) == 0 {
		err = errors.New("the memory of a program is in /proc/<pid>/smaps_rollup, which only Linux has")
	}

	if err != nil {
		return 0, err
	}

	var sum int64

	for _, file := range files {
		process, err := strconv.Atoi(path.Dir(file))
		if err != nil {
			return 0, err
		}

		if !s.isInGroup(process) {
			continue
		}

		memory, err := memoryIn(processes, file)
		if err != nil {
			return 0, err
		}

		sum += memory
	}

	return sum, nil
}

func (s *Server) isInGroup(process int) bool {
	group, err := syscall.Getpgid(process)

	return err == nil && group == s.command.Process.Pid
}

// memoryIn gives 0 for a process that has just ended. It leaves out LazyFree, which the program gave back already.
func memoryIn(processes fs.FS, file string) (int64, error) {
	content, err := fs.ReadFile(processes, file)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
		return 0, nil
	}

	if err != nil {
		return 0, err
	}

	var sum int64

	for name, sign := range map[string]int64{"Pss_Anon": 1, "Pss_Shmem": 1, "SwapPss": 1, "LazyFree": -1} {
		var kilobytes int64

		_, line, _ := strings.Cut(string(content), "\n"+name+":")
		if _, err = fmt.Sscanf(line, "%d kB", &kilobytes); err != nil {
			return 0, fmt.Errorf("/proc/%s has no %s: %w", file, name, err)
		}

		sum += sign * kilobytes << 10
	}

	return sum, nil
}
