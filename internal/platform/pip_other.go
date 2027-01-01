//go:build !darwin || ios

package platform

import "github.com/egoist/mygo"

const nativePIPAutoSnap = false

func pipMouseDown() bool { return false }

func animatePIPBounds(*mygo.Window, mygo.Rectangle) bool { return false }
