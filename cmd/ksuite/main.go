// Command ksuite is an unofficial command-line client for Infomaniak kSuite.
package main

import (
	"os"

	_ "time/tzdata" // timezones work on machines without a zoneinfo database (Windows, scratch containers)

	"github.com/bart1208/ksuite-cli/internal/cli"
)

// version is set at build time: -ldflags "-X main.version=v0.1.0".
var version = "dev"

func main() {
	os.Exit(cli.Execute(version))
}
