package catalog

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestCatalog(t *testing.T) {
	t.Run("user regenerates the runtime catalog without a source checkout at installation", func(t *testing.T) {
		// Given the private runtime bindings and the committed standalone snapshot.
		file := filepath.Join("..", "catalog_gen.go")
		want, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		// When the source catalog is rebuilt, then the distributable copy is identical.
		got, err := Generate("../..")
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(want, got) {
			t.Fatalf("%s is stale, run go generate ./internal/plugin/docsgen", file)
		}
	})
}
