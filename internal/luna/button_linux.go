// Package luna controls Luna-specific hardware on the host.
package luna

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/jeedom/jeehost/internal/atomicfile"
)

const hookStart = "# BEGIN JEEHOST PASSWORD RECOVERY\n"
const hookEnd = "# END JEEHOST PASSWORD RECOVERY\n"

// Manufacturer script from jeedom/plugin-luna at b0271051fe866fbb72a77b012cf9342e56292310.
// The RK3328 Device Tree is generic; automatic identification also requires this
// exact Luna firmware handler. Keep its non-executed fixture in testdata.
const manufacturerSHA256 = "3d61da75db5c68066bfef7e9f1f8b0a558b45f0245cd556a53041702bfc85eb3"

type Button struct {
	HandlerPath    string
	ProfilePath    string
	ModelPath      string
	CompatiblePath string
	Executable     string
}

func DefaultButton() *Button {
	return &Button{HandlerPath: "/etc/rc.button/battery_power_switch", ProfilePath: "/etc/jeehost/hardware", ModelPath: "/sys/firmware/devicetree/base/model", CompatiblePath: "/sys/firmware/devicetree/base/compatible", Executable: "/usr/local/bin/jeehost"}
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
	return b.identifyHandler(true)
}

func (b *Button) identifyHandler(allowOverride bool) ([]byte, os.FileMode, bool) {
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
	if err == nil {
		match := bytes.Equal(bytes.TrimSpace(profile), []byte("luna"))
		return data, mode, match && (allowOverride || b.automaticIdentity(data))
	}
	// An explicit invalid/unsafe profile must not fall back to auto-detection.
	if !errors.Is(err, os.ErrNotExist) || !b.automaticIdentity(data) {
		return nil, 0, false
	}
	return data, mode, true
}

func (b *Button) automaticIdentity(data []byte) bool {
	// Strip only our exact hook so Ensure stays idempotent, without accepting
	// another program's hook or changes to the manufacturer script.
	original := data
	prefix := []byte("#!/bin/sh\n" + b.hook())
	if bytes.HasPrefix(data, prefix) {
		original = append([]byte("#!/bin/sh\n"), data[len(prefix):]...)
	}
	digest := sha256.Sum256(original)
	if hex.EncodeToString(digest[:]) != manufacturerSHA256 {
		return false
	}
	model, _, err := readSafe(b.ModelPath)
	if err != nil || !bytes.Equal(bytes.TrimSuffix(model, []byte{0}), []byte("Rockchip RK3328 EVB")) {
		return false
	}
	compatible, _, err := readSafe(b.CompatiblePath)
	return err == nil && bytes.Equal(bytes.TrimSuffix(compatible, []byte{0}), []byte("rockchip,rk3328-evb\x00rockchip,rk3328"))
}
func (b *Button) hook() string {
	quoted := "'" + strings.ReplaceAll(b.Executable, "'", "'\\''") + "'"
	return hookStart + "if " + quoted + " _luna-button \"$ACTION\" \"$SEEN\" >/dev/null 2>&1; then\n  exit 0\nfi\n" + hookEnd
}

// NativeBoard identifies the board-specific tree shipped with the Debian image.
func (b *Button) NativeBoard() bool {
	compatible, err := os.ReadFile(b.CompatiblePath)
	if err != nil {
		return false
	}
	for _, id := range bytes.Split(compatible, []byte{0}) {
		if string(id) == "jeedom,luna" {
			return true
		}
	}
	return false
}

// IsLuna is also used for features independent of password recovery.
func (b *Button) IsLuna() bool {
	if b.NativeBoard() {
		return true
	}
	_, _, ok := b.identified()
	return ok
}

// DetectedLuna requires a hardware match even when a local profile enables
// the button manually. Unattended hardware resets must not rely on that override.
func (b *Button) DetectedLuna() bool {
	if b.NativeBoard() {
		return true
	}
	_, _, ok := b.identifyHandler(false)
	return ok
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
