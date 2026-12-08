package android

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

var ErrAlreadyRunning = errors.New("daemon already running")

type FileLock struct{ f *os.File }

func AcquireLock(p string) (*FileLock, error) {
	f, e := os.OpenFile(p, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		if errors.Is(e, syscall.EWOULDBLOCK) {
			e = ErrAlreadyRunning
		}
		return nil, e
	}
	if e = f.Truncate(0); e == nil {
		_, e = fmt.Fprintln(f, os.Getpid())
	}
	if e != nil {
		f.Close()
		return nil, e
	}
	return &FileLock{f}, nil
}
func (l *FileLock) Release() error { return l.f.Close() }
func LockHeld(p string) (bool, error) {
	f, e := os.Open(p)
	if errors.Is(e, os.ErrNotExist) {
		return false, nil
	}
	if e != nil {
		return false, e
	}
	defer f.Close()
	e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(e, syscall.EWOULDBLOCK) {
		return true, nil
	}
	return false, e
}
