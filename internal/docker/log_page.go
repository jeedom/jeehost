package docker

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/logs"
)

type logCursor struct {
	Container string    `json:"id"`
	Until     time.Time `json:"until"`
	Skip      int       `json:"skip"`
}

// LogPage uses an inclusive time boundary and skips the entries already shown
// at that exact instant. Docker selects tail before applying until, so history
// reads use an explicit time range and a bounded stream.
func (c *Client) LogPage(ctx context.Context, id string, tty bool, before string) (logs.Snapshot, error) {
	cursor := logCursor{Container: id}
	if before != "" {
		raw, err := base64.RawURLEncoding.DecodeString(before)
		if err != nil || json.Unmarshal(raw, &cursor) != nil || cursor.Container != id ||
			cursor.Until.IsZero() || cursor.Skip < 1 || cursor.Skip > logs.ExportMaxBytes {
			return logs.Snapshot{}, logs.ErrInvalidCursor
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	query := url.Values{"stdout": {"true"}, "stderr": {"true"}, "timestamps": {"true"}}
	if before == "" {
		query.Set("tail", strconv.Itoa(logs.Lines+1))
	} else {
		query.Set("tail", "all")
		query.Set("until", cursor.Until.Format(time.RFC3339Nano))
	}
	raw, full, err := c.readLogPage(ctx, id, tty, query)
	if err != nil {
		return logs.Snapshot{}, err
	}
	if full && before != "" {
		// Avoid returning an arbitrary prefix of an oversized response. Search
		// a bounded interval immediately before the cursor instead.
		return c.windowedLogPage(ctx, id, tty, query, cursor)
	}
	if full {
		return logs.Snapshot{}, errors.New("extrait du journal Docker trop volumineux")
	}
	return dockerPage(cursor, raw, false)
}

// logPageWireLimit borne les octets lus par requête ; une réponse qui l'atteint
// est « pleine » et ne peut pas fournir la page la plus récente de l'intervalle.
var logPageWireLimit int64 = 4 * logs.ExportMaxBytes

// logHistoryWindows sont les intervalles essayés avant le curseur : une fenêtre
// pleine est réduite, une fenêtre vide est élargie, puis l'écart est divisé.
var logHistoryWindows = []time.Duration{time.Second, time.Minute, time.Hour, 24 * time.Hour,
	7 * 24 * time.Hour, 30 * 24 * time.Hour, 365 * 24 * time.Hour, 10 * 365 * 24 * time.Hour}

const logHistoryMaxReads = 16

var (
	errLogHistoryTooDense = errors.New("intervalle du journal Docker trop volumineux : plus de 20 Mo d'entrées en moins d'une seconde avant ce point")
	errLogHistoryNotFound = errors.New("entrées plus anciennes du journal Docker illisibles : aucune n'a été trouvée dans un intervalle consultable")
	errLogHistoryBudget   = errors.New("intervalle du journal Docker trop volumineux : aucune fenêtre lisible trouvée dans le délai")
)

// windowedLogPage is used only when the whole history before the cursor is
// larger than one bounded read. The inclusive until bound and the cursor skip
// are kept: entries already shown at the same instant are always in the window.
func (c *Client) windowedLogPage(ctx context.Context, id string, tty bool, query url.Values, cursor logCursor) (logs.Snapshot, error) {
	var empty, full time.Duration // plus grande fenêtre vide, plus petite pleine
	window := 24 * time.Hour
	for range logHistoryMaxReads {
		query.Set("since", cursor.Until.Add(-window).Format(time.RFC3339Nano))
		raw, isFull, err := c.readLogPage(ctx, id, tty, query)
		if err != nil {
			return logs.Snapshot{}, err
		}
		if isFull {
			full = window
		} else {
			page, err := dockerPage(cursor, raw, true)
			if err != nil || page.Logs != "" {
				return page, err
			}
			empty = window
		}
		next, ok := nextLogWindow(empty, full)
		if !ok {
			switch {
			case full == 0:
				return logs.Snapshot{}, errLogHistoryNotFound
			default:
				return logs.Snapshot{}, errLogHistoryTooDense
			}
		}
		window = next
	}
	return logs.Snapshot{}, errLogHistoryBudget
}

func nextLogWindow(empty, full time.Duration) (time.Duration, bool) {
	switch {
	case full == 0:
		for _, w := range logHistoryWindows {
			if w > empty {
				return w, true
			}
		}
	case empty == 0:
		for i := len(logHistoryWindows) - 1; i >= 0; i-- {
			if logHistoryWindows[i] < full {
				return logHistoryWindows[i], true
			}
		}
	case full-empty > time.Second:
		return empty + (full-empty)/2, true
	}
	return 0, false
}

func (c *Client) readLogPage(ctx context.Context, id string, tty bool, query url.Values) (logs.Snapshot, bool, error) {
	r, err := c.do(ctx, "GET", c.API+"/containers/"+url.PathEscape(id)+"/logs?"+query.Encode(), nil)
	if err != nil {
		return logs.Snapshot{}, false, err
	}
	defer r.Body.Close()
	buffer := logs.Buffer{ByteLimit: logs.ExportMaxBytes, LineLimit: -1}
	return decodeLogBuffer(r.Body, tty, &buffer, logPageWireLimit)
}

func dockerPage(cursor logCursor, raw logs.Snapshot, hasEarlier bool) (logs.Snapshot, error) {
	truncated := hasEarlier || raw.Truncated
	text := strings.TrimSuffix(logs.CompleteTail(raw).Logs, "\n")
	if text == "" {
		return logs.Snapshot{}, nil
	}
	entries := strings.Split(text, "\n")
	if cursor.Skip > 0 {
		if cursor.Skip > len(entries) || !dockerLogTime(entries[len(entries)-cursor.Skip]).Equal(cursor.Until) {
			return logs.Snapshot{}, logs.ErrInvalidCursor
		}
		entries = entries[:len(entries)-cursor.Skip]
	}
	start := logs.PageStart(entries)
	page := logs.Snapshot{Logs: logs.PageText(entries[start:]), Truncated: truncated || start > 0}
	if !page.Truncated || len(entries) == 0 {
		return page, nil
	}
	until := dockerLogTime(entries[start])
	if until.IsZero() {
		return page, nil
	}
	skip := 1
	if until.Equal(cursor.Until) {
		skip += cursor.Skip
	}
	for _, line := range entries[start+1:] {
		if !dockerLogTime(line).Equal(until) {
			break
		}
		skip++
	}
	token, err := json.Marshal(logCursor{Container: cursor.Container, Until: until, Skip: skip})
	if err != nil {
		return logs.Snapshot{}, err
	}
	page.PreviousCursor = base64.RawURLEncoding.EncodeToString(token)
	return page, nil
}

func dockerLogTime(entry string) time.Time {
	stamp, _, _ := strings.Cut(entry, " ")
	t, _ := time.Parse(time.RFC3339Nano, stamp)
	return t
}
