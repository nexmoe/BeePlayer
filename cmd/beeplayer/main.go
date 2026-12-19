package main

import (
	"fmt"
	"os"

	"github.com/nexmoe/BeePlayer/internal/app"
)

var Version = "dev"
var Commit = "unknown"
var BuildDate = "unknown"

func main() {
	app.Version, app.Commit, app.BuildDate = Version, Commit, BuildDate
	if err := app.RunMain(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
