//go:build unix

package modules

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestDiscoverDoesNotBlockOnGoModFIFO(t *testing.T) {
	root := t.TempDir()
	fifo := filepath.Join(root, "go.mod")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := Discover(root); done <- err }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("FIFO accepted as a module file")
		}
	case <-time.After(2 * time.Second):
		// Release a blocked reader before reporting the failure.
		if f, err := os.OpenFile(fifo, os.O_RDWR|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
		t.Fatal("module discovery blocked reading a non-regular go.mod")
	}
}
