// Package guide contains the offline handbook and its demo screenshots.
package guide

import "embed"

//go:embed index.html guide.css *.png
var Files embed.FS
