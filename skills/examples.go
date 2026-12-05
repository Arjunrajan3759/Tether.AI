package examples

import "embed"

// Files contains data-only examples for empty first-run skill directories.
//
//go:embed example-echo/skill.yaml
var Files embed.FS
