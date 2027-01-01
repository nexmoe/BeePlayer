//go:build !darwin || ios

package platform

import "github.com/egoist/mygo"

func OnAspectLockFullScreenEntry(_ *mygo.Window, _ func()) func() { return func() {} }
