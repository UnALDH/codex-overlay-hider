package main

import (
	"os"
	"slices"

	"github.com/UnALDH/codex-overlay-hider/windows/internal/app"
)

func main() {
	args := os.Args[1:]
	if slices.Contains(args, "--mcp-stdio") {
		os.Exit(app.RunMCPStdio(os.Stdin, os.Stdout))
	}
	if len(args) > 0 {
		os.Exit(app.RunCLI(args, os.Stdout, os.Stderr))
	}
	os.Exit(app.RunDaemon())
}
