package logs

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestBufferKeepsBoundedTailAcrossWrites(t *testing.T) {
	var b Buffer
	chunk := bytes.Repeat([]byte("x"), 32000)
	for i := 0; i < 1000; i++ {
		b.Write(chunk)
		if len(b.data) > MaxBytes {
			t.Fatal("unbounded buffer")
		}
	}
	b.Write([]byte("LATEST"))
	s := b.Snapshot()
	if len(s.Logs) > MaxBytes || !s.Truncated || !strings.HasSuffix(s.Logs, "LATEST") {
		t.Fatal("lost bounded tail")
	}
	b.Write(bytes.Repeat([]byte("y"), MaxBytes*4))
	if s = b.Snapshot(); len(s.Logs) != MaxBytes || s.Logs[0] != 'y' {
		t.Fatal("oversized write not bounded")
	}
}

func TestBufferLimitsMultilineEntriesAndSanitizesUTF8(t *testing.T) {
	var b Buffer
	for i := 0; i < 1000; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	s := b.Snapshot()
	if !s.Truncated || strings.Count(s.Logs, "\n") != Lines || !strings.HasPrefix(s.Logs, "line 700\n") {
		t.Fatal(s)
	}
	b = Buffer{}
	b.Write(bytes.Repeat([]byte{0xff, 'a'}, MaxBytes))
	s = b.Snapshot()
	if !utf8.ValidString(s.Logs) || len(s.Logs) > MaxBytes || !s.Truncated {
		t.Fatal("invalid or unbounded UTF-8")
	}
	b = Buffer{}
	b.Write([]byte("first\nsecond\n"))
	if s = b.Snapshot(); s.Truncated || s.Logs != "first\nsecond\n" {
		t.Fatal(s)
	}
}

func TestBufferPreservesTailAcrossArbitraryChunkSizes(t *testing.T) {
	var source strings.Builder
	b := Buffer{ByteLimit: 31, LineLimit: -1}
	for i := 0; i < 300; i++ {
		chunk := strings.Repeat(fmt.Sprintf("%03d", i), i%19)
		source.WriteString(chunk)
		b.Write([]byte(chunk))
		want := source.String()
		want = want[max(0, len(want)-31):]
		if got := b.Snapshot().Logs; got != want {
			t.Fatalf("write %d: got %q, want %q", i, got, want)
		}
	}
}
