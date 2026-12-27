package main

import (
	"os"

	"github.com/nexmoe/BeePlayer/internal/plugincmd"
)

func main() {
	plugincmd.Main(os.Args[1:])
}
