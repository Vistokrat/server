// Package server exposes the server release and its pinned engine package.
package server

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var release string

// Version returns the server release, independently of protocol and rules.
func Version() string {
	return strings.TrimSpace(release)
}

//go:embed engine.rev
var engineTag string

// EngineVersion returns the version without the release tag's leading v.
func EngineVersion() string {
	return strings.TrimPrefix(strings.TrimSpace(engineTag), "v")
}
