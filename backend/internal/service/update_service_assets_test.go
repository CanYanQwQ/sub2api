//go:build unit

package service

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/require"
)

type updateAssetSelectionClient struct {
	updateServiceGitHubClientStub
	downloadURL string
	downloadErr error
}

func (c *updateAssetSelectionClient) DownloadFile(_ context.Context, url, _ string, _ int64) error {
	c.downloadURL = url
	return c.downloadErr
}

func TestUpdateServiceSelectsExactReleaseArchive(t *testing.T) {
	extension := ".tar.gz"
	otherExtension := ".zip"
	if runtime.GOOS == "windows" {
		extension, otherExtension = otherExtension, extension
	}
	archiveName := fmt.Sprintf("sub2api_1.0.1_%s_%s%s", runtime.GOOS, runtime.GOARCH, extension)
	runtimeName := fmt.Sprintf("sub2api-reauth_1.0.1_%s_%s.tar.gz", runtime.GOOS, runtime.GOARCH)
	cases := []struct {
		name   string
		assets []string
		valid  bool
	}{
		{"main-before-runtime", []string{archiveName, runtimeName}, true},
		{"runtime-before-main", []string{runtimeName, archiveName}, true},
		{"runtime-only", []string{runtimeName}, false},
		{"wrong-version", []string{fmt.Sprintf("sub2api_1.0.0_%s_%s%s", runtime.GOOS, runtime.GOARCH, extension)}, false},
		{"wrong-os", []string{fmt.Sprintf("sub2api_1.0.1_other_%s%s", runtime.GOARCH, extension)}, false},
		{"wrong-architecture", []string{fmt.Sprintf("sub2api_1.0.1_%s_other%s", runtime.GOOS, extension)}, false},
		{"wrong-format", []string{fmt.Sprintf("sub2api_1.0.1_%s_%s%s", runtime.GOOS, runtime.GOARCH, otherExtension)}, false},
		{"wrong-prefix", []string{"other_" + archiveName}, false},
	}
	const downloadBase = "https://github.com/CanYanQwQ/sub2api/releases/download/v1.0.1/"
	for _, operation := range []string{"update", "rollback"} {
		for _, tc := range cases {
			t.Run(operation+"/"+tc.name, func(t *testing.T) {
				release := &GitHubRelease{TagName: "v1.0.1"}
				for _, name := range tc.assets {
					release.Assets = append(release.Assets, GitHubAsset{Name: name, BrowserDownloadURL: downloadBase + name})
				}
				client := &updateAssetSelectionClient{
					updateServiceGitHubClientStub: updateServiceGitHubClientStub{release: release, recentReleases: []*GitHubRelease{release}},
					downloadErr:                   errors.New("selected archive download"),
				}
				currentVersion := "1.0.0"
				if operation == "rollback" {
					currentVersion = "1.0.2"
				}
				svc := NewUpdateService(&updateServiceCacheStub{}, client, currentVersion, "release")
				executable := filepath.Join(t.TempDir(), "sub2api")
				svc.executablePathFn = func() (string, error) { return executable, nil }
				var err error
				if operation == "rollback" {
					err = svc.RollbackToVersion(context.Background(), "v1.0.1")
				} else {
					err = svc.PerformUpdate(context.Background())
				}
				if tc.valid {
					require.ErrorIs(t, err, client.downloadErr)
					require.Equal(t, downloadBase+archiveName, client.downloadURL)
				} else {
					require.ErrorContains(t, err, "no compatible release found")
					require.Empty(t, client.downloadURL)
				}
			})
		}
	}
}
