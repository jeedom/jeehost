package main

import (
	"fmt"
	"os"

	"github.com/jeedom/jeehost/internal/update"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "Usage: go run ./scripts/check-version.go VERSION")
		os.Exit(2)
	}
	if err := update.ValidateVersion(os.Args[1]); err != nil {
		fmt.Fprintf(os.Stderr, "Version invalide %q (%v)\n", os.Args[1], err)
		os.Exit(2)
	}
}
