package eeprom

import (
	"errors"
	"strings"
)

func configValues(text string) map[string]string {
	values := map[string]string{}
	section := ""
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") {
			section = line
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if ok {
			values[section+"/"+strings.TrimSpace(key)] = strings.TrimSpace(value)
		}
	}
	return values
}
func preservesConfig(before map[string]string, after string) error {
	actual := configValues(after)
	for key, value := range before {
		if actual[key] != value {
			return errors.New("configuration du bootloader différente, notamment l'ordre de démarrage ; résultat EEPROM non validé")
		}
	}
	return nil
}
