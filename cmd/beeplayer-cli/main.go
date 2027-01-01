package main

import (
	"os"

	"github.com/nexmoe/BeePlayer/internal/clicmd"
)

// Preserve the standalone CLI's -X main.version override.
var version = "1.0.0"

func main() {
	clicmd.Version = version
	clicmd.Main(os.Args[1:])
}
