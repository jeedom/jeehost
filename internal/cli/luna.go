package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/jeedom/jeehost/internal/config"
	"github.com/jeedom/jeehost/internal/service"
)

// The manufacturer handler calls this helper. There is no public HTTP fallback:
// failure leaves the original button behavior in place.
func lunaButton(ctx context.Context, args []string) error {
	if os.Geteuid() != 0 || len(args) != 2 || (args[0] != "pressed" && args[0] != "released") {
		return errors.New("événement bouton local invalide")
	}
	seen := 0
	var err error
	if args[1] != "" {
		seen, err = strconv.Atoi(args[1])
	}
	if err != nil || seen < 0 || seen > 86400 {
		return errors.New("durée bouton invalide")
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	client := service.ControlClient(config.DefaultRuntimeDir, 0)
	defer client.CloseIdleConnections()
	data, _ := json.Marshal(map[string]any{"action": args[0], "seen": seen})
	req, _ := http.NewRequestWithContext(ctx, "POST", "http://localhost/api/v1/auth/recovery/button", bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	response, err := client.Do(req)
	if err != nil {
		return errors.New("bouton non pris en charge")
	}
	defer response.Body.Close()
	var result struct {
		Handled bool `json:"handled"`
	}
	if response.StatusCode != 200 || json.NewDecoder(io.LimitReader(response.Body, 1024)).Decode(&result) != nil || !result.Handled {
		return errors.New("bouton non pris en charge")
	}
	return nil
}
