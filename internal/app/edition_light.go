//go:build light

package app

// The light edition has no clip search, rules, events, films, activity, wall
// and unusual hours. What branches on full is left out of the program.
const (
	full    = false
	Edition = "light"
	Name    = "Xiaomi Cameras Light"
)
