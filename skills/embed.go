// Package skills contains the official, versioned agent guides bundled in the CLI.
package skills

import "embed"

//go:embed beeplayer-plugin-*
var Files embed.FS
