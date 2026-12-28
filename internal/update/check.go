package update

import (
	"context"
	"fmt"
	"net/http"
	"path"
	"strings"

	"golang.org/x/mod/semver"
)

const LatestReleaseURL = "https://github.com/meap/runecs/releases/latest"

func NewerVersion(ctx context.Context, currentVersion string) (string, error) {
	return newerVersionAt(ctx, LatestReleaseURL, currentVersion)
}

func newerVersionAt(ctx context.Context, latestReleaseURL, currentVersion string) (string, error) {
	currentTag := "v" + currentVersion
	if !semver.IsValid(currentTag) {
		return "", nil
	}

	latestTag, err := fetchLatestTag(ctx, latestReleaseURL)
	if err != nil {
		return "", err
	}

	if semver.Compare(latestTag, currentTag) <= 0 {
		return "", nil
	}

	return strings.TrimPrefix(latestTag, "v"), nil
}

func fetchLatestTag(ctx context.Context, latestReleaseURL string) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodHead, latestReleaseURL, nil)
	if err != nil {
		return "", fmt.Errorf("failed to create latest release request: %w", err)
	}

	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("failed to request latest release: %w", err)
	}
	defer func() { _ = response.Body.Close() }()

	releaseURL, err := response.Location()
	if err != nil {
		return "", fmt.Errorf("latest release responded with %s: %w", response.Status, err)
	}

	tag := path.Base(releaseURL.Path)
	if !semver.IsValid(tag) {
		return "", fmt.Errorf("latest release has an invalid version tag %q", tag)
	}

	return tag, nil
}
