//go:build ignore

package main

import (
	"os"

	"github.com/nexmoe/BeePlayer/internal/plugin/docsgen/catalog"
)

func main() {
	b, err := catalog.Generate("..")
	if err != nil {
		panic(err)
	}
	if err = os.WriteFile("catalog_gen.go", b, 0644); err != nil {
		panic(err)
	}
}
