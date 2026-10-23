// Package luna owns host-side button integration, independently of Jeedom.
package luna

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/jeedom/jeego/internal/atomicfile"
)

const hookStart = "# BEGIN JEEGO PASSWORD RECOVERY\n"
const hookEnd = "# END JEEGO PASSWORD RECOVERY\n"

type Button struct {
	HandlerPath string
	ProfilePath string
	Executable  string
}

func DefaultButton() *Button {
	return &Button{HandlerPath: "/etc/rc.button/battery_power_switch", ProfilePath: "/etc/jeego/hardware", Executable: "/usr/local/bin/jeego"}
}

// Open without following symlinks and validate the opened descriptor, so the
// owner/mode checks and content come from the same file. NONBLOCK avoids hanging
// on an unexpected FIFO before rejecting non-regular files.
func readSafe(path string) ([]byte, os.FileMode, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, 0, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Size() > 32<<10 {
		return nil, 0, errors.New("fichier Luna non sûr")
	}
	data := make([]byte, info.Size()+1)
	n, err := io.ReadFull(f, data)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, 0, err
	}
	if int64(n) != info.Size() {
		return nil, 0, errors.New("fichier Luna modifié pendant sa lecture")
	}
	data = data[:n]

	return data, info.Mode().Perm(), nil
}
func (b *Button) identified() ([]byte, os.FileMode, bool) {
	// A handler is necessary, never sufficient: hostname, CPU family and the
	// presence of the Jeedom plugin are not hardware identification.
	if b == nil {
		return nil, 0, false
	}
	data, mode, err := readSafe(b.HandlerPath)
	if err != nil || mode&0111 == 0 || !bytes.HasPrefix(data, []byte("#!/bin/sh\n")) {
		return nil, 0, false
	}
	profile, _, err := readSafe(b.ProfilePath)
	if err != nil || !bytes.Equal(bytes.TrimSpace(profile), []byte("luna")) {
		return nil, 0, false
	}
	// Exact Device Tree combinations remain pending a real Luna sample. Do not
	// infer identity from generic Rockchip/Dusun values in the meantime.
	return data, mode, true
}
func (b *Button) hook() string {
	quoted := "'" + strings.ReplaceAll(b.Executable, "'", "'\\''") + "'"
	return hookStart + "if " + quoted + " _luna-button \"$ACTION\" \"$SEEN\" >/dev/null 2>&1; then\n  exit 0\nfi\n" + hookEnd
}
func (b *Button) Available() bool {
	data, _, ok := b.identified()
	return ok && bytes.HasPrefix(data, []byte("#!/bin/sh\n"+b.hook()))
}

// Ensure preserves the manufacturer handler and is idempotent. It also repairs
// the hook if a plugin update recopies the original script on the host.
func (b *Button) Ensure() error {
	data, mode, ok := b.identified()
	if !ok {
		return nil
	}
	body := strings.TrimPrefix(string(data), "#!/bin/sh\n")
	if strings.HasPrefix(body, b.hook()) {
		return nil
	}
	if strings.Contains(body, hookStart) || strings.Contains(body, hookEnd) {
		return errors.New("intégration du bouton Luna à vérifier")
	}
	return atomicfile.Write(b.HandlerPath, []byte("#!/bin/sh\n"+b.hook()+body), mode)
}
func (b *Button) Maintain(ctx context.Context, report func(error)) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := b.Ensure(); err != nil {
				report(err)
			}
		}
	}
}
