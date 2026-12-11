package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestReleaseWorkflowMatchesUpdater pins .github/workflows/release.yml to the
// platform table the self-updater installs: a release must never ship an asset
// the updater cannot find, nor skip a platform the updater supports.
func TestReleaseWorkflowMatchesUpdater(t *testing.T) {
	const workflowPath = ".github/workflows/release.yml"
	content, err := os.ReadFile(workflowPath)
	if err != nil {
		t.Fatalf("read %s: %v", workflowPath, err)
	}

	matrixRe := regexp.MustCompile(`(?m)^\s*-\s*goos:\s*(\w+)\s*\n\s*goarch:\s*(\w+)\s*$`)
	matches := matrixRe.FindAllStringSubmatch(string(content), -1)
	if len(matches) == 0 {
		t.Fatalf("%s: no build matrix entries found", workflowPath)
	}

	builds := make(map[string]bool, len(matches))
	for _, m := range matches {
		goos, goarch := m[1], m[2]
		key := goos + "/" + goarch
		if builds[key] {
			t.Errorf("%s: duplicate matrix entry %s", workflowPath, key)
		}
		builds[key] = true
		if _, err := assetNameFor(goos, goarch); err != nil {
			t.Errorf("%s builds %s, but the updater rejects it: %v", workflowPath, key, err)
		}
	}

	for _, p := range supportedPlatforms {
		key := p.GOOS + "/" + p.GOARCH
		if !builds[key] {
			t.Errorf("%s does not build %s, which the updater supports", workflowPath, key)
		}
		delete(builds, key)
	}
	for key := range builds {
		t.Errorf("%s builds %s, which the updater does not support", workflowPath, key)
	}

	// The workflow must construct asset names with the updater's exact prefix;
	// assetNameFor appends the Windows suffix.
	if !strings.Contains(string(content), `name="`+appName+`-${GOOS}-${GOARCH}${ext}"`) {
		t.Errorf("%s must name assets %q-${GOOS}-${GOARCH}${ext}", workflowPath, appName)
	}
}
