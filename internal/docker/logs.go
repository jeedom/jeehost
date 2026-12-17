package docker

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/url"
	"strconv"
	"time"

	"github.com/jeedom/jeehost/internal/logs"
)

// Logs preserves the short excerpt used by the service and integration APIs.
func (c *Client) Logs(ctx context.Context, id string) (string, error) {
	result, err := c.readLogs(ctx, id, 100, false)
	return result.Logs, err
}

func (c *Client) LogSnapshot(ctx context.Context, id string, tty bool) (logs.Snapshot, error) {
	return c.readLogs(ctx, id, logs.Lines, tty)
}

func (c *Client) readLogs(ctx context.Context, id string, lines int, tty bool) (logs.Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	query := url.Values{"stdout": {"true"}, "stderr": {"true"}, "tail": {strconv.Itoa(lines)}, "timestamps": {"true"}}
	r, err := c.do(ctx, "GET", c.API+"/containers/"+url.PathEscape(id)+"/logs?"+query.Encode(), nil)
	if err != nil {
		return logs.Snapshot{}, err
	}
	defer r.Body.Close()
	return decodeLogs(r.Body, tty)
}

func decodeLogs(body io.Reader, tty bool) (logs.Snapshot, error) {
	var output logs.Buffer
	s, _, err := decodeLogBuffer(body, tty, &output, 4*logs.MaxBytes)
	return s, err
}

// ExportLog retries with fewer recent entries if the wire budget is exhausted.
// It never exports the old prefix of an incomplete Docker response as a tail.
func (c *Client) ExportLog(ctx context.Context, id string, tty bool) (logs.Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	for _, tail := range []string{"all", "10000", "1000", "100", "10", "1"} {
		query := url.Values{"stdout": {"true"}, "stderr": {"true"}, "tail": {tail}, "timestamps": {"true"}}
		r, err := c.do(ctx, "GET", c.API+"/containers/"+url.PathEscape(id)+"/logs?"+query.Encode(), nil)
		if err != nil {
			return logs.Snapshot{}, err
		}
		output := logs.Buffer{ByteLimit: logs.ExportMaxBytes, LineLimit: -1}
		s, wireFull, err := decodeLogBuffer(r.Body, tty, &output, 4*logs.ExportMaxBytes)
		r.Body.Close()
		if err != nil {
			return logs.Snapshot{}, err
		}
		if !wireFull {
			s = logs.CompleteTail(s)
			s.Truncated = s.Truncated || tail != "all"
			return s, nil
		}
	}
	return logs.Snapshot{}, errors.New("entrée Docker trop volumineuse pour un export borné")
}

func decodeLogBuffer(body io.Reader, tty bool, output *logs.Buffer, wireBytes int64) (logs.Snapshot, bool, error) {
	// Bound wire bytes too: many empty frames or enormous entries must not keep a
	// request busy indefinitely. Stop reading and close the response at the cap.
	reader := &io.LimitedReader{R: body, N: wireBytes}
	result := func(err error) (logs.Snapshot, bool, error) {
		s := output.Snapshot()
		s.Truncated = s.Truncated || reader.N == 0
		return s, reader.N == 0, err
	}
	if tty {
		_, err := io.Copy(output, reader)
		return result(err)
	}
	for {
		var header [8]byte
		_, err := io.ReadFull(reader, header[:])
		if errors.Is(err, io.EOF) || reader.N == 0 {
			return result(nil)
		}
		if err != nil || (header[0] != 1 && header[0] != 2) || header[1] != 0 || header[2] != 0 || header[3] != 0 {
			return logs.Snapshot{}, false, errors.New("journaux Docker invalides ou interrompus")
		}
		size := binary.BigEndian.Uint32(header[4:])
		if _, err = io.CopyN(output, reader, int64(size)); err != nil {
			if reader.N == 0 {
				return result(nil)
			}
			return logs.Snapshot{}, false, errors.New("lecture des journaux Docker interrompue")
		}
	}
}
