package main

import (
	"os"

	"github.com/nickreck/agentctl/internal/cli"
	ver "github.com/nickreck/agentctl/internal/version"
)

// version can be set by a release build with -X main.version=...
var version = "1.1.14"

func main() {
	if version != "" {
		ver.Version = version
	}
	os.Exit(cli.Run(os.Args[1:]))
}
