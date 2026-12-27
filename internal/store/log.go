package store

import (
	"os"
	"sync"
)

// Log is a file that keeps earlier runs. When it grows beyond max bytes it
// becomes old.<name>, replacing the previous one.
type Log struct {
	dir  Dir
	name string
	max  int64

	mu   sync.Mutex
	f    *os.File
	size int64
}

func OpenLog(dir Dir, name string, max int64) (*Log, error) {
	l := &Log{dir: dir, name: name, max: max}
	return l, l.open()
}

func (l *Log) open() error {
	f, err := os.OpenFile(l.dir.Path(l.name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	l.f = f
	if i, err := f.Stat(); err == nil {
		l.size = i.Size()
	}
	return nil
}

func (l *Log) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.size+int64(len(b)) > l.max && l.size > 0 {
		_ = l.f.Close()
		_ = os.Rename(l.dir.Path(l.name), l.dir.Path("old."+l.name))
		if err := l.open(); err != nil {
			return 0, err
		}
	}
	n, err := l.f.Write(b)
	l.size += int64(n)
	return n, err
}
