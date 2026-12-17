package auth

import (
	"bufio"
	"os"
	"strings"
)

// RootAccessWarning is an installation diagnostic, never a public login probe.
// It reads no password into a task, log or error and never changes the account.
func RootAccessWarning(shadowPath string) string {
	const unavailable = "Impossible de vérifier l’accès root. Jeehost demande le mot de passe root, distinct de celui de votre utilisateur sudo."
	f, err := os.Open(shadowPath)
	if err != nil {
		return unavailable
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.SplitN(scanner.Text(), ":", 3)
		if fields[0] != "root" {
			continue
		}
		if len(fields) != 3 {
			return unavailable
		}
		if fields[1] == "" || strings.HasPrefix(fields[1], "!") || strings.HasPrefix(fields[1], "*") {
			return "Accès web indisponible : root est verrouillé ou sans mot de passe. Pour autoriser cet accès, définissez son mot de passe avec « sudo passwd root », puis connectez-vous avec root."
		}
		return ""
	}
	return unavailable
}
