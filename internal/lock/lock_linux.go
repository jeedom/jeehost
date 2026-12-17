// Package lock provides locks shared by every Jeehost process on the host.
package lock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

var ErrBusy = errors.New("une autre opération Jeehost est déjà en cours")

type Lock struct{ file *os.File }

func Acquire(path string) (*Lock, error) {
	return acquire(path, syscall.LOCK_EX)
}

// AcquireRead permits concurrent readers while excluding every Jeehost mutation.
func AcquireRead(path string) (*Lock, error) {
	return acquire(path, syscall.LOCK_SH)
}

func acquire(path string, mode int) (*Lock, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	fd, err := syscall.Open(path, syscall.O_CREAT|syscall.O_RDWR|syscall.O_CLOEXEC|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	if err = syscall.Flock(fd, mode|syscall.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, ErrBusy
		}
		return nil, fmt.Errorf("verrou : %w", err)
	}
	return &Lock{file: f}, nil
}

// Never unlink lock files: existing waiters must keep referring to one inode.
func (l *Lock) Close() error { return l.file.Close() }
