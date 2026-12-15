package main

import (
	"os"

	"github.com/nickreck/agentctl/internal/cli"
	"github.com/nickreck/agentctl/internal/paths"
	ver "github.com/nickreck/agentctl/internal/version"
)

// version can be set by a release build with -X main.version=...
var version = "1.11.3"

func main() {
	paths.AdoptLegacyEnv()
	if version != "" {
		ver.Version = version
	}
	os.Exit(cli.Run(os.Args[1:]))
}
