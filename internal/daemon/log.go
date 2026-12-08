package daemon

import (
	"errors"
	"os"
	"sync"
)

type Log struct {
	Path     string
	MaxBytes int64
	mu       sync.Mutex
}

func (l *Log) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	total := 0
	for len(p) > 0 {
		size := int64(0)
		st, e := os.Stat(l.Path)
		if e == nil {
			size = st.Size()
		} else if !errors.Is(e, os.ErrNotExist) {
			return total, e
		}
		if size >= l.MaxBytes {
			if e = os.Rename(l.Path, l.Path+".1"); e != nil {
				return total, e
			}
			size = 0
		}
		f, e := os.OpenFile(l.Path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			return total, e
		}
		n, e := f.Write(p[:min(int64(len(p)), l.MaxBytes-size)])
		ce := f.Close()
		total += n
		if e != nil || ce != nil {
			return total, errors.Join(e, ce)
		}
		p = p[n:]
	}
	return total, nil
}

func (l *Log) SetLimit(n int64) { l.mu.Lock(); defer l.mu.Unlock(); l.MaxBytes = n }
