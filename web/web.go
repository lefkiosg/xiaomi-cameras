// Package web holds the user interface.
package web

import "embed"

//go:embed *.html *.css *.js *.svg *.png
var Files embed.FS
