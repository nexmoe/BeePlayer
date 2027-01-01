// Package buildversion shares the unversioned build default with MyGo.
package buildversion

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var value string

var Default = strings.TrimSpace(value)
