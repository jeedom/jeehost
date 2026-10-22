package docker

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/url"
	"time"
)

// Docker multiplexes stdout/stderr when TTY is disabled. Never expose framing
// bytes or let a read-only log request stream indefinitely.
func (c *Client) Logs(ctx context.Context, id string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	r, err := c.do(ctx, "GET", c.API+"/containers/"+url.PathEscape(id)+"/logs?stdout=true&stderr=true&tail=100&timestamps=true", nil, true)
	if err != nil {
		return "", err
	}
	defer r.Body.Close()
	reader := io.LimitReader(r.Body, 256<<10)
	var output []byte
	for {
		var header [8]byte
		_, err = io.ReadFull(reader, header[:])
		if errors.Is(err, io.EOF) {
			return string(output), nil
		}
		if err != nil || (header[0] != 1 && header[0] != 2) || header[1] != 0 || header[2] != 0 || header[3] != 0 {
			return "", errors.New("journaux Docker invalides ou trop volumineux")
		}
		size := binary.BigEndian.Uint32(header[4:])
		if size > 256<<10 || len(output)+int(size) > 256<<10 {
			return "", errors.New("journaux Docker trop volumineux ; réduisez leur verbosité")
		}
		start := len(output)
		output = append(output, make([]byte, int(size))...)
		if _, err = io.ReadFull(reader, output[start:]); err != nil {
			return "", errors.New("lecture des journaux Docker interrompue")
		}
	}
}
