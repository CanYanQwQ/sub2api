package main

import (
	"os"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	"github.com/Wei-Shaw/sub2api/internal/service"
	pluginv1 "github.com/Wei-Shaw/sub2api/pkg/pluginapi/v1"
	"github.com/stretchr/testify/require"
	"golang.org/x/mod/semver"
)

func TestPersonalPluginCompatibilityVersion(t *testing.T) {
	build := handler.BuildInfo{Version: "1.0.0", BuildType: "release"}
	require.Equal(t, build.Version, provideServiceBuildInfo(build).Version)

	data, err := os.ReadFile("UPSTREAM_VERSION")
	require.NoError(t, err)
	host := providePluginHostInfo(build)
	require.Equal(t, strings.TrimSpace(string(data)), host.Version)
	require.True(t, semver.IsValid("v"+host.Version))
	require.NotEqual(t, build.Version, host.Version)
	require.Equal(t, build.BuildType, host.BuildType)

	manifest := service.PluginManifest{Requires: service.PluginRequirements{
		Sub2API:               "=" + host.Version,
		TestedSub2APIVersions: []string{host.Version},
		PluginProtocol:        pluginv1.ProtocolVersion,
		TransportAPI:          pluginv1.TransportAPIVersion,
		UIBridge:              pluginv1.UIBridgeVersion,
	}}
	require.True(t, service.EvaluatePluginCompatibility(manifest, host).Compatible)
	manifest.Requires.Sub2API = ">=" + host.Version + " <" + host.Version
	require.False(t, service.EvaluatePluginCompatibility(manifest, host).Compatible)
	manifest.Requires.Sub2API = "=" + host.Version
	manifest.Requires.PluginProtocol++
	require.False(t, service.EvaluatePluginCompatibility(manifest, host).Compatible)
}
