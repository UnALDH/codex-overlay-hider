package main

import (
	"os"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/app"
)

func main() {
	args := os.Args[1:]
	if len(args) > 0 {
		os.Exit(app.RunCLI(args, os.Stdout, os.Stderr))
	}
	os.Exit(app.RunDaemon())
}
