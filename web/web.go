// Package web bundles the frontend into the binary.
package web

import "embed"

// Files holds the static frontend under "static/".
//
//go:embed static
var Files embed.FS
