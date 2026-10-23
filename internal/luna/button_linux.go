// Package luna owns host-side button integration, independently of Jeedom.
package luna

import (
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
	HandlerPath    string
	ProfilePath    string
	ModelPath      string
	CompatiblePath string
	Executable     string
}

func DefaultButton() *Button {
	return &Button{HandlerPath: "/etc/rc.button/battery_power_switch", ProfilePath: "/etc/jeego/hardware", ModelPath: "/sys/firmware/devicetree/base/model", CompatiblePath: "/sys/firmware/devicetree/base/compatible", Executable: "/usr/local/bin/jeego"}
}
func readSafe(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Geteuid()) || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 || info.Size() > 32<<10 {
		return nil, errors.New("fichier Luna non sûr")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, (32<<10)+1))
}
func (b *Button) identified() bool {
	// A handler is necessary, never sufficient: hostname, CPU family and the
	// presence of the Jeedom plugin are not hardware identification.
	data, err := readSafe(b.HandlerPath)
	info, statErr := os.Lstat(b.HandlerPath)
	if err != nil || statErr != nil || info.Mode().Perm()&0111 == 0 || !strings.HasPrefix(string(data), "#!/bin/sh\n") {
		return false
	}
	profile, err := readSafe(b.ProfilePath)
	if err == nil {
		return strings.TrimSpace(string(profile)) == "luna"
	}
	// Pending a real Luna sample: do not guess a generic Rockchip/Dusun match.
	// Exact model/compatible combinations will be added after hardware validation.
	return false
}
func (b *Button) hook() string {
	quoted := "'" + strings.ReplaceAll(b.Executable, "'", "'\\''") + "'"
	return hookStart + "if " + quoted + " _luna-button \"$ACTION\" \"$SEEN\" >/dev/null 2>&1; then\n  exit 0\nfi\n" + hookEnd
}
func (b *Button) Available() bool {
	if b == nil || !b.identified() {
		return false
	}
	data, err := readSafe(b.HandlerPath)
	return err == nil && strings.HasPrefix(string(data), "#!/bin/sh\n"+b.hook())
}

// Ensure preserves the manufacturer handler and is idempotent. It also repairs
// the hook if a plugin update recopies the original script on the host.
func (b *Button) Ensure() error {
	if !b.identified() {
		return nil
	}
	data, err := readSafe(b.HandlerPath)
	if err != nil {
		return err
	}
	body := strings.TrimPrefix(string(data), "#!/bin/sh\n")
	if strings.HasPrefix(body, b.hook()) {
		return nil
	}
	if strings.Contains(body, hookStart) || strings.Contains(body, hookEnd) {
		return errors.New("intégration du bouton Luna à vérifier")
	}
	info, err := os.Lstat(b.HandlerPath)
	if err != nil {
		return err
	}
	return atomicfile.Write(b.HandlerPath, []byte("#!/bin/sh\n"+b.hook()+body), info.Mode().Perm())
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
