package atomicfile

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestReadersNeverSeePartialFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state.json")
	a := bytes.Repeat([]byte("a"), 8192)
	b := bytes.Repeat([]byte("b"), 8192)
	if err := Write(p, a, 0600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 100 {
			data, err := os.ReadFile(p)
			if err != nil || (!bytes.Equal(data, a) && !bytes.Equal(data, b)) {
				t.Errorf("partial read: length=%d err=%v", len(data), err)
				return
			}
		}
	}()
	for range 20 {
		if err := Write(p, b, 0600); err != nil {
			t.Fatal(err)
		}
		if err := Write(p, a, 0600); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
	info, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0600 {
		t.Fatal("unsafe permissions")
	}
}
