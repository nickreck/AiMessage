package main

import (
	"os"

	"github.com/nickreck/guild/internal/cli"
	"github.com/nickreck/guild/internal/paths"
	ver "github.com/nickreck/guild/internal/version"
)

// version can be set by a release build with -X main.version=...
var version = "3.19.0"

func main() {
	paths.AdoptLegacyEnv()
	if version != "" {
		ver.Version = version
	}
	os.Exit(cli.Run(os.Args[1:]))
}
