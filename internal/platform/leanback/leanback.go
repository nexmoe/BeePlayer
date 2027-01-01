// Package leanback exposes Android TV capabilities to the platform layer.
package leanback

// Device checks the Android UI mode and Leanback feature.
//
//mygo:native
type Device interface {
	IsTelevision() (bool, error)
}
