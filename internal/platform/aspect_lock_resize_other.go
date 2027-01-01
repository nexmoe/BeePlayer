//go:build (!darwin || ios) && !windows

package platform

import "github.com/egoist/mygo"

func WindowLiveResize(_ *mygo.Window) (active, known bool) { return false, false }
