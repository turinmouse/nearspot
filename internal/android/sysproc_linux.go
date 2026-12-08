//go:build linux

package android

import (
	"os"
	"os/exec"
	"syscall"
)

func setUID(c *exec.Cmd, uid int) {
	if uid != os.Getuid() {
		c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(uid)}}
	}
}
