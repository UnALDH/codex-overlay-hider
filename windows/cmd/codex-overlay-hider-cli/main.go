package main

import (
	"os"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/app"
)

func main() {
	os.Exit(app.RunCLI(os.Args[1:], os.Stdout, os.Stderr))
}
