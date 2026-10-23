package docker

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/url"
	"strconv"
	"time"

	"github.com/jeedom/jeego/internal/logs"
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
	// Bound wire bytes too: many empty frames or enormous entries must not keep a
	// request busy indefinitely. Stop reading and close the response at the cap.
	reader := &io.LimitedReader{R: body, N: 4 * logs.MaxBytes}
	var output logs.Buffer
	result := func() logs.Snapshot {
		s := output.Snapshot()
		s.Truncated = s.Truncated || reader.N == 0
		return s
	}
	if tty {
		_, err := io.Copy(&output, reader)
		return result(), err
	}
	for {
		var header [8]byte
		_, err := io.ReadFull(reader, header[:])
		if errors.Is(err, io.EOF) || reader.N == 0 {
			return result(), nil
		}
		if err != nil || (header[0] != 1 && header[0] != 2) || header[1] != 0 || header[2] != 0 || header[3] != 0 {
			return logs.Snapshot{}, errors.New("journaux Docker invalides ou interrompus")
		}
		size := binary.BigEndian.Uint32(header[4:])
		if _, err = io.CopyN(&output, reader, int64(size)); err != nil {
			if reader.N == 0 {
				return result(), nil
			}
			return logs.Snapshot{}, errors.New("lecture des journaux Docker interrompue")
		}
	}
}
