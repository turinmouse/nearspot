//go:build !linux

package android

import "syscall"

func SignalDaemon(string, string, syscall.Signal) bool { return false }
