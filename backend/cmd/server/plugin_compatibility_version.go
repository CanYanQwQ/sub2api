package main

import (
	_ "embed"
	"strings"
)

//go:embed UPSTREAM_VERSION
var embeddedPluginCompatibilityVersion string

var pluginCompatibilityVersion = strings.TrimSpace(embeddedPluginCompatibilityVersion)
