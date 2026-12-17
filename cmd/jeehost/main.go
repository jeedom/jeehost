package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/jeedom/jeehost/internal/cli"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr); err != nil {
		if len(os.Args) > 1 && os.Args[1] == "run" && os.Getenv("JOURNAL_STREAM") != "" {
			fmt.Fprintf(os.Stderr, "<2>Erreur : %q\n", err.Error())
		} else {
			fmt.Fprintln(os.Stderr, "Erreur :", err)
		}
		os.Exit(1)
	}
}
