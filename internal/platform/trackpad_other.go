//go:build !darwin || ios

package platform

import "github.com/egoist/mygo"

func WatchTrackpad(*mygo.Window, func(bool, float32, float32), func(int, float32, float32)) func() {
	return func() {}
}
