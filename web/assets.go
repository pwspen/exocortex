// Package web owns the embedded frontend build.
package web

import "embed"

// Files contains the built UI, including lazy chunks and speech runtime assets.
//
//go:embed all:dist
var Files embed.FS
