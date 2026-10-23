package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net/url"
	"time"
)

const execMaxBytes = 64 << 10

// Exec runs argv directly, without a shell or TTY. Neither command output nor
// argv may be included in errors: callers can use this for credential recovery.
func (c *Client) Exec(ctx context.Context, id string, argv []string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	var created struct {
		ID string `json:"Id"`
	}
	if err := c.json(ctx, "POST", c.API+"/containers/"+url.PathEscape(id)+"/exec", struct {
		AttachStdout, AttachStderr bool
		User, WorkingDir           string
		Cmd                        []string
	}{true, true, "www-data", "/var/www/html", argv}, &created); err != nil {
		return nil, err
	}
	if created.ID == "" {
		return nil, errors.New("identifiant d’exécution Docker absent")
	}
	r, err := c.do(ctx, "POST", c.API+"/exec/"+url.PathEscape(created.ID)+"/start", struct{ Detach, Tty bool }{})
	if err != nil {
		return nil, err
	}
	output, err := decodeExec(r.Body)
	r.Body.Close()
	if err != nil {
		return nil, err
	}
	var state struct {
		Running  bool
		ExitCode int
	}
	if err = c.json(ctx, "GET", c.API+"/exec/"+url.PathEscape(created.ID)+"/json", nil, &state); err != nil {
		return nil, err
	}
	if state.Running || state.ExitCode != 0 {
		return nil, errors.New("la commande du Core Jeedom a échoué ou dépassé son délai")
	}
	return output, nil
}

func decodeExec(body io.Reader) ([]byte, error) {
	reader := &io.LimitedReader{R: body, N: execMaxBytes + 1}
	var stdout bytes.Buffer
	stderr := false
	for {
		var header [8]byte
		_, err := io.ReadFull(reader, header[:])
		if errors.Is(err, io.EOF) && reader.N > 0 {
			if stderr {
				return nil, errors.New("la commande du Core Jeedom a signalé une erreur")
			}
			return stdout.Bytes(), nil
		}
		if err != nil || reader.N == 0 || (header[0] != 1 && header[0] != 2) || header[1] != 0 || header[2] != 0 || header[3] != 0 {
			return nil, errors.New("sortie de commande Docker invalide, interrompue ou trop volumineuse")
		}
		size := int64(binary.BigEndian.Uint32(header[4:]))
		if size >= reader.N {
			return nil, errors.New("sortie de commande Docker trop volumineuse")
		}
		var dest io.Writer = &stdout
		if header[0] == 2 {
			stderr = stderr || size > 0
			dest = io.Discard
		}
		if _, err = io.CopyN(dest, reader, size); err != nil {
			return nil, errors.New("sortie de commande Docker interrompue")
		}
	}
}
