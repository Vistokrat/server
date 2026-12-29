// Package server provides the engine version pinned by this server build.
package server

import (
	_ "embed"
	"strings"
)

//go:embed engine.rev
var engineTag string

// EngineVersion returns the version without the release tag's leading v.
func EngineVersion() string {
	return strings.TrimPrefix(strings.TrimSpace(engineTag), "v")
}
