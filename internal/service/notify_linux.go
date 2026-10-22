package service

import (
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"time"
)

func Notify(message string) error {
	path := os.Getenv("NOTIFY_SOCKET")
	if path == "" {
		return nil
	}
	if strings.HasPrefix(path, "@") {
		path = "\x00" + path[1:]
	}
	d := net.Dialer{Timeout: time.Second}
	c, err := d.Dial("unixgram", path)
	if err != nil {
		return err
	}
	defer c.Close()
	if err := c.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
		return err
	}
	_, err = c.Write([]byte(message))
	return err
}

func WatchdogInterval() (time.Duration, error) {
	value := os.Getenv("WATCHDOG_USEC")
	if value == "" {
		return 10 * time.Second, nil
	}
	if pid := os.Getenv("WATCHDOG_PID"); pid != "" && pid != strconv.Itoa(os.Getpid()) {
		return 10 * time.Second, nil
	}
	micro, err := strconv.ParseInt(value, 10, 64)
	if err != nil || micro < 3000000 || micro > int64(time.Hour/time.Microsecond) {
		return 0, errors.New("WATCHDOG_USEC invalide (3 secondes à 1 heure)")
	}
	return time.Duration(micro) * time.Microsecond / 3, nil
}

// Cycle is called by the service's actual observation loop. A pulse is emitted
// only when both host observation and a real HTTP request have completed.
func Cycle(ctx context.Context, observe func(context.Context) error, probe func(context.Context) error, notify func(string) error) error {
	if err := observe(ctx); err != nil {
		return err
	}
	if err := probe(ctx); err != nil {
		return err
	}
	return notify("WATCHDOG=1")
}
