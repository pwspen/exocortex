// Package sandbox owns the versioned container build recipe.
package sandbox

import _ "embed"

// Containerfile is the pinned recipe used to build chat containers.
//
//go:embed Containerfile
var Containerfile []byte
