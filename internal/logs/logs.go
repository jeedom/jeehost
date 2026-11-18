// Package logs defines the bounded excerpts shared by host and Docker readers.
package logs

import (
	"strings"
	"unicode/utf8"
)

const Lines = 300
const MaxBytes = 256 << 10

type Snapshot struct {
	Logs           string `json:"logs"`
	Truncated      bool   `json:"truncated"`
	PreviousCursor string `json:"previous_cursor,omitempty"`
}

// PageStart selects the newest complete entries that fit in one response.
// A single oversized entry can still be represented by a placeholder.
func PageStart(entries []string) int {
	start, bytes := len(entries), 0
	for start > 0 && len(entries)-start < Lines {
		size := len(entries[start-1]) + 1
		if size > MaxBytes {
			size = len(oversizedEntry) + 1
		}
		if bytes+size > MaxBytes {
			break
		}
		start--
		bytes += size
	}
	return start
}

const oversizedEntry = "[Entrée trop longue omise]"

func PageText(entries []string) string {
	var text strings.Builder
	for i, entry := range entries {
		if i != 0 {
			text.WriteByte('\n')
		}
		if len(entry)+1 > MaxBytes {
			entry = oversizedEntry
		}
		text.WriteString(entry)
	}
	return text.String()
}

// Buffer keeps a fixed-size tail, even for a single enormous line. It is used
// directly as a command's stdout/stderr writer, never after CombinedOutput.
type Buffer struct {
	// Zero preserves the small live-view defaults; negative LineLimit disables
	// the line cap for the separately bounded support export.
	ByteLimit int
	LineLimit int
	data      []byte
	start     int
	truncated bool
}

func (b *Buffer) Write(p []byte) (int, error) {
	n := len(p)
	limit := b.ByteLimit
	if limit <= 0 {
		limit = MaxBytes
	}
	b.truncated = b.truncated || len(b.data)+n > limit
	if n >= limit {
		b.data = append(b.data[:0], p[n-limit:]...)
		b.start = 0
		return n, nil
	}
	if len(b.data) < limit {
		grow := min(len(p), limit-len(b.data))
		b.data = append(b.data, p[:grow]...)
		p = p[grow:]
	}
	// A ring avoids moving five megabytes for every 32 KiB input block when
	// exporting a large gzip or Docker stream. Only Snapshot linearizes it.
	if len(p) > 0 {
		first := min(len(p), limit-b.start)
		copy(b.data[b.start:], p[:first])
		copy(b.data, p[first:])
		b.start = (b.start + len(p)) % limit
	}
	return n, nil
}

func (b *Buffer) Snapshot() Snapshot {
	data := b.data
	if b.start > 0 {
		data = make([]byte, len(b.data))
		copy(data, b.data[b.start:])
		copy(data[len(b.data)-b.start:], b.data[:b.start])
	}
	// Count display lines as well as journal entries (which can be multiline).
	end := len(data)
	if end > 0 && data[end-1] == '\n' {
		end--
	}
	count := 0
	lines := b.LineLimit
	if lines == 0 {
		lines = Lines
	}
	for i := end - 1; i >= 0; i-- {
		if data[i] == '\n' {
			count++
			if count == lines {
				data = data[i+1:]
				break
			}
		}
	}
	text := strings.ToValidUTF8(string(data), "�")
	truncated := b.truncated || len(data) != len(b.data)
	limit := b.ByteLimit
	if limit <= 0 {
		limit = MaxBytes
	}
	if len(text) > limit {
		text = text[len(text)-limit:]
		for len(text) > 0 && !utf8.RuneStart(text[0]) {
			text = text[1:]
		}
		truncated = true
	}
	return Snapshot{Logs: text, Truncated: truncated}
}
