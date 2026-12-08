package android

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestLock(t *testing.T) {
	p := filepath.Join(t.TempDir(), "lock")
	l, e := AcquireLock(p)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = AcquireLock(p); !errors.Is(e, ErrAlreadyRunning) {
		t.Fatal(e)
	}
	l.Release()
	l, e = AcquireLock(p)
	if e != nil {
		t.Fatal(e)
	}
	l.Release()
}
