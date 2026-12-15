package main

import (
	"os"

	"github.com/nickreck/aimessage/internal/cli"
	"github.com/nickreck/aimessage/internal/paths"
	ver "github.com/nickreck/aimessage/internal/version"
)

// version can be set by a release build with -X main.version=...
var version = "1.13.0"

func main() {
	paths.AdoptLegacyEnv()
	if version != "" {
		ver.Version = version
	}
	os.Exit(cli.Run(os.Args[1:]))
}
