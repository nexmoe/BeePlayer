package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nexmoe/BeePlayer/internal/app"
	"github.com/nexmoe/BeePlayer/internal/clicmd"
	"github.com/nexmoe/BeePlayer/internal/plugincmd"
)

var Version = "dev"
var Commit = "unknown"
var BuildDate = "unknown"

func main() {
	// Use the invoked name even when both commands resolve to this executable.
	switch strings.TrimSuffix(strings.ToLower(filepath.Base(os.Args[0])), ".exe") {
	case "beeplayer-cli":
		clicmd.Version = Version
		clicmd.Main(os.Args[1:])
		return
	case "beeplayer-plugin":
		plugincmd.Version = Version
		plugincmd.Main(os.Args[1:])
		return
	}
	app.Version, app.Commit, app.BuildDate = Version, Commit, BuildDate
	if err := app.RunMain(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
