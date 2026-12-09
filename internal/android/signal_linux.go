//go:build linux

package android

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
)

func SignalDaemon(lockPath, binaryPath string, sig syscall.Signal) bool {
	if binaryPath == "" {
		return false
	}
	data, err := os.ReadFile(lockPath)
	if err != nil {
		return false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		return false
	}
	exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
	if err != nil || (exe != binaryPath && exe != binaryPath+" (deleted)") {
		return false
	}
	return syscall.Kill(pid, sig) == nil
}
