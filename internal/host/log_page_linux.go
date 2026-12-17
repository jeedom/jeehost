package host

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jeedom/jeehost/internal/logs"
)

// LogPage uses journald's entry cursor, including for simultaneous entries.
func (c *Controller) LogPage(ctx context.Context, source, before string) (logs.Snapshot, error) {
	args := []string{"--no-pager", "--quiet", "--reverse", "--lines=" + strconv.Itoa(logs.Lines+1),
		"--output=json", "--output-fields=MESSAGE,_HOSTNAME,SYSLOG_IDENTIFIER,_COMM,_PID,SYSLOG_PID"}
	if before != "" {
		value, err := base64.RawURLEncoding.DecodeString(before)
		cursorSource, cursor, ok := strings.Cut(string(value), ":")
		if err != nil || !ok || cursorSource != source || cursor == "" || len(cursor) > 512 || strings.ContainsRune(cursor, 0) {
			return logs.Snapshot{}, logs.ErrInvalidCursor
		}
		args = append(args, "--after-cursor="+cursor)
	}
	args, err := journalArgs(source, args)
	if err != nil {
		return logs.Snapshot{}, err
	}
	if err := c.check(); err != nil {
		return logs.Snapshot{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	run := c.LogRun
	if run == nil {
		run = journalExportCommand
	}
	raw, err := run(ctx, args...)
	if err != nil {
		return logs.Snapshot{}, err
	}
	return journalPage(source, raw)
}

type journalRecord struct {
	Cursor     string          `json:"__CURSOR"`
	Usec       string          `json:"__REALTIME_TIMESTAMP"`
	Hostname   string          `json:"_HOSTNAME"`
	Identifier string          `json:"SYSLOG_IDENTIFIER"`
	Command    string          `json:"_COMM"`
	PID        string          `json:"_PID"`
	SyslogPID  string          `json:"SYSLOG_PID"`
	Message    json.RawMessage `json:"MESSAGE"`
}

func journalPage(source string, raw logs.Snapshot) (logs.Snapshot, error) {
	data := json.NewDecoder(strings.NewReader(raw.Logs))
	var entries, cursors []string
	for {
		var entry journalRecord
		if err := data.Decode(&entry); errors.Is(err, io.EOF) {
			break
		} else if err != nil || entry.Cursor == "" {
			return logs.Snapshot{}, errors.New("réponse du journal système invalide")
		}
		entries = append(entries, entry.text())
		cursors = append(cursors, entry.Cursor)
	}
	slices.Reverse(entries)
	slices.Reverse(cursors)
	start := logs.PageStart(entries)
	snapshot := logs.Snapshot{Logs: logs.PageText(entries[start:]), Truncated: start > 0 || raw.Truncated}
	if snapshot.Truncated && len(cursors) > start {
		snapshot.PreviousCursor = base64.RawURLEncoding.EncodeToString([]byte(source + ":" + cursors[start]))
	}
	return snapshot, nil
}

func (r journalRecord) text() string {
	us, _ := strconv.ParseInt(r.Usec, 10, 64)
	who := r.Identifier
	if who == "" {
		who = r.Command
	}
	pid := r.PID
	if pid == "" {
		pid = r.SyslogPID
	}
	if pid != "" {
		who += "[" + pid + "]"
	}
	var message string
	if err := json.Unmarshal(r.Message, &message); err != nil || string(r.Message) == "null" {
		var bytes []uint8
		if json.Unmarshal(r.Message, &bytes) == nil && len(bytes) > 0 {
			message = strings.ToValidUTF8(string(bytes), "�")
		} else {
			message = "[Message non disponible]"
		}
	}
	return fmt.Sprintf("%s %s %s: %s", time.UnixMicro(us).Format("2006-01-02T15:04:05.000000-07:00"), r.Hostname, who, message)
}
