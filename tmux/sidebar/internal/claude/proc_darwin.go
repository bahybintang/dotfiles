package claude

import (
	"os/exec"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// Ppid returns the parent of pid, or 0.
func Ppid(pid int) int {
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return 0
	}
	return int(kp.Eproc.Ppid)
}

// exePath returns the path of the executable pid is running. macOS keeps
// no /proc, and exec_path in kern.procargs2 is the unresolved PATH hit, so
// this asks lsof (as claude-stale.sh does). Callers cache it per pid.
func exePath(pid int) string {
	out, err := exec.Command("lsof", "-a", "-p", strconv.Itoa(pid), "-d", "txt", "-Fn").Output()
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(l, "n") {
			return l[1:]
		}
	}
	return ""
}
