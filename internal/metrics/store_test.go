package metrics

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func fixtureStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	now := time.Date(2026, 10, 24, 12, 0, 0, 0, time.UTC)
	s := New(t.TempDir())
	s.now = func() time.Time { return now }
	return s, &now
}
func fixtureFrame(at time.Time) Frame {
	cpu, memory, disk := 12.5, uint64(42), uint64(99)
	return Frame{At: at, Measurements: []Measurement{{Entity: Entity{ID: "host", Name: "Hôte", Kind: "host"}, Values: Values{CPU: &cpu, Memory: &memory, Disk: &disk}}}}
}
func TestRetentionReopenAndMissingSamples(t *testing.T) {
	s, now := fixtureStore(t)
	if err := s.Append(fixtureFrame(*now)); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(Interval)
	if err := s.Append(Frame{At: *now}); err != nil {
		t.Fatal(err)
	}
	reopened := New(filepath.Dir(s.dir))
	reopened.now = s.now
	h, err := reopened.Read("host")
	if err != nil || len(h.Points) != 2 || h.Points[0].CPU == nil || h.Points[1].CPU != nil {
		t.Fatalf("%+v %v", h, err)
	}
	*now = now.Add(Retention - Interval)
	if err := reopened.Prune(); err != nil {
		t.Fatal(err)
	}
	files, _ := os.ReadDir(s.dir)
	if len(files) != 1 {
		t.Fatalf("expired sample still on disk: %d", len(files))
	}
	*now = now.Add(Interval)
	h, err = reopened.Read("host")
	if err != nil || len(h.Points) != 0 {
		t.Fatalf("expired window: %+v %v", h, err)
	}
	files, _ = os.ReadDir(s.dir)
	if len(files) != 0 {
		t.Fatal("read must also purge disk")
	}
}
func TestDuplicateBucketClockRollbackAndCorruption(t *testing.T) {
	s, now := fixtureStore(t)
	if err := s.Append(fixtureFrame(*now)); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Second)
	if err := s.Append(fixtureFrame(*now)); err != nil {
		t.Fatal(err)
	}
	files, _ := os.ReadDir(s.dir)
	if len(files) != 1 {
		t.Fatal("more than one sample per bucket")
	}
	if err := os.WriteFile(filepath.Join(s.dir, files[0].Name()), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, ".jeego-crash"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := s.Read("host")
	if err != nil || len(h.Points) != 0 {
		t.Fatal(h, err)
	}
	*now = now.Add(Interval)
	if err := s.Append(fixtureFrame(*now)); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(-time.Hour)
	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	files, _ = os.ReadDir(s.dir)
	if len(files) != 0 {
		t.Fatal("clock rollback must not retain future records")
	}
}
func TestHardStorageBoundAndOversize(t *testing.T) {
	s, now := fixtureStore(t)
	start := *now
	frame := fixtureFrame(*now)
	frame.Measurements[0].Name = strings.Repeat("x", MaxFrameBytes-600)
	for n := 0; n < MaxSamples+4; n++ {
		*now = start.Add(time.Duration(n) * Interval)
		frame.At = *now
		if err := s.Append(frame); err != nil {
			t.Fatal(err)
		}
	}
	files, _ := os.ReadDir(s.dir)
	if len(files) != MaxSamples {
		t.Fatalf("%d samples", len(files))
	}
	var size int64
	for _, f := range files {
		info, _ := f.Info()
		size += info.Size()
		if info.Mode().Perm() != 0600 {
			t.Fatal("private metrics required")
		}
	}
	if size+MaxFrameBytes >= MaxStorageBytes {
		t.Fatalf("atomic peak can exceed cap: %d", size)
	}
	frame.At = now.Add(Interval)
	*now = frame.At
	frame.Measurements[0].Name = strings.Repeat("x", MaxFrameBytes)
	if s.Append(frame) == nil {
		t.Fatal("oversized record accepted")
	}
	files, _ = os.ReadDir(s.dir)
	for _, f := range files {
		if strings.HasPrefix(f.Name(), ".jeego-") {
			t.Fatal("oversize must not leave temporary data")
		}
	}
}
func TestConcurrentReadAndAppend(t *testing.T) {
	s, now := fixtureStore(t)
	var wg sync.WaitGroup
	for n := 0; n < 6; n++ {
		wg.Go(func() {
			for i := 0; i < 10; i++ {
				if err := s.Append(fixtureFrame(*now)); err != nil {
					t.Error(err)
				}
				if _, err := s.Read("host"); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	h, err := s.Read("host")
	if err != nil || len(h.Points) != 1 {
		t.Fatal(h, err)
	}
}
