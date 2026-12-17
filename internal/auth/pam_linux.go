package auth

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/jeedom/jeehost/internal/atomicfile"
)

// PAM executes native modules in a short-lived worker, never in the HTTP server.
// Passwords travel through stdin, not process arguments or environment variables.
type PAM struct{}
type pamRequest struct {
	Operation string `json:"operation"`
	Current   string `json:"current"`
	Next      string `json:"next,omitempty"`
}

func (PAM) Authenticate(ctx context.Context, password string) error {
	return pamWorker(ctx, pamRequest{Operation: "authenticate", Current: password})
}
func (PAM) ChangePassword(ctx context.Context, current, next string) error {
	return pamWorker(ctx, pamRequest{Operation: "password", Current: current, Next: next})
}
func (PAM) ResetPassword(ctx context.Context, next string) error {
	// Physical recovery must not silently enable a deliberately locked account.
	f, err := os.Open("/etc/shadow")
	if err != nil {
		return ErrUnavailable
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	defer clear(data)
	if err != nil || len(data) > 1<<20 {
		return ErrUnavailable
	}
	if !rootResetAllowed(data) {
		return ErrCredentials
	}
	return pamWorker(ctx, pamRequest{Operation: "reset", Next: next})
}
func rootResetAllowed(data []byte) bool {
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		fields := bytes.SplitN(line, []byte{':'}, 3)
		if len(fields) == 3 && string(fields[0]) == "root" {
			return len(fields[1]) > 0 && fields[1][0] != '!' && fields[1][0] != '*'
		}
	}
	return false
}
func pamWorker(ctx context.Context, req pamRequest) error {
	executable, err := os.Executable()
	if err != nil {
		return ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	data, err := json.Marshal(req)
	if err != nil {
		return ErrUnavailable
	}
	defer clear(data)
	cmd := exec.CommandContext(ctx, executable, "_pam")
	cmd.Stdin = bytes.NewReader(data)
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C", "LC_ALL=C"}
	// Output is a fixed status word. Modules cannot leak messages into HTTP or logs.
	var output cappedOutput
	cmd.Stdout = &output
	cmd.Stderr = io.Discard
	err = cmd.Run()
	switch strings.TrimSpace(output.String()) {
	case "ok":
		if err == nil {
			return nil
		}
	case "denied":
		return ErrCredentials
	case "policy":
		return errors.New("Le système a refusé le nouveau mot de passe")
	}
	return ErrUnavailable
}

type cappedOutput struct{ bytes.Buffer }

func (b *cappedOutput) Write(p []byte) (int, error) {
	n := len(p)
	if b.Len()+n > 64 {
		return 0, errors.New("worker output limit")
	}
	return b.Buffer.Write(p[:n])
}

const Policy = "# Managed by Jeehost. Authentication is restricted to root in the application.\n@include common-auth\n@include common-account\n@include common-password\n@include common-session-noninteractive\n"

func EnsurePolicy() error {
	const path = "/etc/pam.d/jeehost"
	info, err := os.Lstat(path)
	if err == nil {
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Uid != 0 || !info.Mode().IsRegular() || info.Mode().Perm()&0022 != 0 {
			return errors.New("configuration PAM Jeehost non sûre")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return atomicfile.Write(path, []byte(Policy), 0644)
}
func AccountStamp() string {
	info, err := os.Stat("/etc/shadow")
	if err != nil {
		return "unavailable"
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "unavailable"
	}
	return fmt.Sprintf("%d:%d:%d:%d", stat.Dev, stat.Ino, stat.Mtim.Nano(), stat.Ctim.Nano())
}
func Identity() string {
	machine, err := os.ReadFile("/etc/machine-id")
	if err != nil {
		return "unknown"
	}
	identity := strings.TrimSpace(string(machine))
	// Hardware identity also separates cloned disks whose machine-id was retained.
	for _, path := range []string{"/sys/class/dmi/id/product_uuid", "/sys/firmware/devicetree/base/serial-number"} {
		if value, err := os.ReadFile(path); err == nil && len(bytes.Trim(value, "\x00\n ")) > 0 {
			identity += "\n" + string(value)
			break
		}
	}
	sum := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(sum[:])
}

// RunPAM is an internal CLI worker. It has no command or account selection API.
func RunPAM(in io.Reader, out io.Writer) error {
	if os.Geteuid() != 0 {
		fmt.Fprintln(out, "unavailable")
		return nil
	}
	var req pamRequest
	decoder := json.NewDecoder(io.LimitReader(in, 8193))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(new(any)) != io.EOF ||
		(req.Operation != "authenticate" && req.Operation != "password" && req.Operation != "reset") ||
		(req.Operation != "reset" && !validSecret(req.Current)) ||
		(req.Operation != "authenticate" && (!validSecret(req.Next) || len(req.Next) < 8 || IsFactoryPassword(req.Next))) {
		fmt.Fprintln(out, "denied")
		return nil
	}
	code := nativePAM(req, "jeehost", "")
	fmt.Fprintln(out, code)
	return nil
}

type pamMessage struct {
	Style int32
	Text  *byte
}
type pamResponse struct {
	Text *byte
	Code int32
}
type pamConversation struct {
	Callback uintptr
	Data     uintptr
}

// All structures below follow the Linux-PAM 64-bit C ABI (amd64 and arm64).
// Responses must be allocated by libc: PAM owns and frees them after the callback.
func nativePAM(req pamRequest, service, confdir string) (result string) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	result = "unavailable"
	lib, err := purego.Dlopen("libpam.so.0", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return result
	}
	defer purego.Dlclose(lib)
	libc, err := purego.Dlopen("libc.so.6", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return result
	}
	defer purego.Dlclose(libc)
	var calloc func(uintptr, uintptr) unsafe.Pointer
	var strdup func(string) *byte
	var free func(unsafe.Pointer)
	purego.RegisterLibFunc(&calloc, libc, "calloc")
	purego.RegisterLibFunc(&strdup, libc, "strdup")
	purego.RegisterLibFunc(&free, libc, "free")
	var start func(string, string, *pamConversation, *uintptr) int32
	var end func(uintptr, int32) int32
	var authenticate, account, change func(uintptr, int32) int32
	purego.RegisterLibFunc(&start, lib, "pam_start")
	purego.RegisterLibFunc(&end, lib, "pam_end")
	purego.RegisterLibFunc(&authenticate, lib, "pam_authenticate")
	purego.RegisterLibFunc(&account, lib, "pam_acct_mgmt")
	purego.RegisterLibFunc(&change, lib, "pam_chauthtok")
	changing := false
	prompts := 0
	callback := purego.NewCallback(func(count int32, messages **pamMessage, responses **pamResponse, _ uintptr) int32 {
		if count < 1 || count > 32 {
			return 19
		}
		storage := calloc(uintptr(count), unsafe.Sizeof(pamResponse{}))
		if storage == nil {
			return 19
		}
		values := unsafe.Slice((*pamResponse)(storage), int(count))
		input := unsafe.Slice(messages, int(count))
		failed := func() int32 {
			for _, v := range values {
				if v.Text != nil {
					free(unsafe.Pointer(v.Text))
				}
			}
			free(storage)
			return 19
		}
		for i, msg := range input {
			if msg == nil {
				return failed()
			}
			switch msg.Style {
			case 1, 2:
				prompts++
				if prompts > 12 {
					return failed()
				}
				answer := "root"
				if msg.Style == 1 {
					answer = req.Current
					if changing {
						answer = req.Next
						// The helper uses the C locale. Some policies ask for the old token again.
						if msg.Text != nil {
							raw := unsafe.Slice(msg.Text, 512)
							size := 0
							for size < len(raw) && raw[size] != 0 {
								size++
							}
							text := strings.ToLower(string(raw[:size]))
							if strings.Contains(text, "current") || strings.Contains(text, "old") {
								answer = req.Current
							}
						}
					}
				}
				values[i].Text = strdup(answer)
				if values[i].Text == nil {
					return failed()
				}
			case 3, 4: // PAM_ERROR_MSG / PAM_TEXT_INFO are deliberately not logged.
			default:
				return failed()
			}
		}
		*responses = (*pamResponse)(storage)
		return 0
	})
	conversation := pamConversation{Callback: callback}
	var handle uintptr
	status := int32(0)
	if confdir != "" {
		var startConf func(string, string, *pamConversation, string, *uintptr) int32
		symbol, e := purego.Dlsym(lib, "pam_start_confdir")
		if e != nil {
			return result
		}
		purego.RegisterFunc(&startConf, symbol)
		status = startConf(service, "root", &conversation, confdir, &handle)
	} else {
		status = start(service, "root", &conversation, &handle)
	}
	if status != 0 {
		return result
	}
	defer func() { end(handle, status); runtime.KeepAlive(conversation) }()
	if req.Operation != "reset" {
		status = authenticate(handle, 1)
	} // PAM_DISALLOW_NULL_AUTHTOK
	if status != 0 {
		if status == 4 || status == 9 || status == 19 {
			return "unavailable"
		}
		return "denied"
	}
	status = account(handle, 1)
	if status != 0 && !((req.Operation == "password" || req.Operation == "reset") && status == 12) {
		if status == 4 || status == 9 || status == 19 {
			return "unavailable"
		}
		return "denied"
	}
	if req.Operation == "password" || req.Operation == "reset" {
		changing = true
		status = change(handle, 0)
		if status != 0 {
			return "policy"
		}
	}
	return "ok"
}
