// This ELF fixture answers --version but intentionally cannot start a service.
// It is compiled only by CI and is never shipped in a release.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("jeehost 99.0.0 (test fixture)")
		return
	}
	os.Exit(1)
}
