// Package assets embeds the dashboard as a read-only filesystem.
package assets

import "embed"

//go:embed *.html *.js *.css *.svg
var Files embed.FS
