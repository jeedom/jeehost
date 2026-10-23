// Package logs defines the bounded excerpts shared by host and Docker readers.
package logs

import (
	"strings"
	"unicode/utf8"
)

const Lines = 300
const MaxBytes = 256 << 10

type Snapshot struct {
	Logs      string `json:"logs"`
	Truncated bool   `json:"truncated"`
}

// Buffer keeps a fixed-size tail, even for a single enormous line. It is used
// directly as a command's stdout/stderr writer, never after CombinedOutput.
type Buffer struct {
	data      []byte
	truncated bool
}

func (b *Buffer) Write(p []byte) (int, error) {
	n := len(p)
	if len(b.data)+n > MaxBytes {
		b.truncated = true
		if n >= MaxBytes {
			b.data = append(b.data[:0], p[n-MaxBytes:]...)
			return n, nil
		}
		remove := len(b.data) + n - MaxBytes
		copy(b.data, b.data[remove:])
		b.data = b.data[:len(b.data)-remove]
	}
	b.data = append(b.data, p...)
	return n, nil
}

func (b *Buffer) Snapshot() Snapshot {
	data := b.data
	// Count display lines as well as journal entries (which can be multiline).
	end := len(data)
	if end > 0 && data[end-1] == '\n' {
		end--
	}
	count := 0
	for i := end - 1; i >= 0; i-- {
		if data[i] == '\n' {
			count++
			if count == Lines {
				data = data[i+1:]
				break
			}
		}
	}
	text := strings.ToValidUTF8(string(data), "�")
	truncated := b.truncated || len(data) != len(b.data)
	if len(text) > MaxBytes {
		text = text[len(text)-MaxBytes:]
		for len(text) > 0 && !utf8.RuneStart(text[0]) {
			text = text[1:]
		}
		truncated = true
	}
	return Snapshot{Logs: text, Truncated: truncated}
}
