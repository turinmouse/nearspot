//go:build !linux

package android

import "os/exec"

func setUID(c *exec.Cmd, uid int) {}
