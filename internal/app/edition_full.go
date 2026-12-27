//go:build !light

package app

// The app comes in two editions from the same source. Build with -tags light
// for the plain one. Only one of them runs at a time, with the same settings.
const (
	full    = true
	Edition = "full"
	Name    = "Xiaomi Cameras"
)
