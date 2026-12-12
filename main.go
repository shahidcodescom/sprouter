package main

import (
	"embed"
	"os"

	"sprouter/internal/cli"
)

//go:embed all:web/dist
var embeddedWeb embed.FS

func main() {
	os.Exit(cli.Run(os.Args[1:], embeddedWeb))
}
