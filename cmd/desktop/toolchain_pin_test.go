package main

// Failure list for the desktop toolchain upgrade (written before the module
// edits, per the repo testing rule):
//
//  1. go.mod must require Go 1.27.5, not 1.26.2, and Wails v3.2.0, not a beta.
//  2. The local root replacement `replace github.com/yusefmosiah/go-choir => ../..`
//     must stay in place; this module builds against the checkout.
//  3. The Wails v3.2.0 graph needs github.com/ebitengine/purego v0.11.3,
//     golang.org/x/term v0.46.0 and github.com/klauspost/compress v1.20.2;
//     beta-only github.com/adrg/xdg, github.com/mattn/go-colorable and
//     github.com/go-json-experiment/json must be gone.
//  5. Go 1.27 requires macOS 13 Ventura or later, so build.sh's minimum macOS
//     pin and the README/config/Info.plist deployment target must move from
//     12.0 to 13.0 together.
//  6. The test README requirements and Wails version section must name Go
//     1.27.5+ and stable v3.2.0, not Go 1.25+ and beta.26.

import (
	"os"
	"strings"
	"testing"
)

func desktopTestFile(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	return string(raw)
}

func requireDesktopLine(t *testing.T, name, text string, want string) {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == want {
			return
		}
	}
	t.Errorf("%s: missing exact line %q", name, want)
}

func TestDesktopToolchainPins(t *testing.T) {
	goMod := desktopTestFile(t, "go.mod")
	requireDesktopLine(t, "go.mod", goMod, "go 1.27.5")
	requireDesktopLine(t, "go.mod", goMod, "github.com/wailsapp/wails/v3 v3.2.0")
	requireDesktopLine(t, "go.mod", goMod, "replace github.com/yusefmosiah/go-choir => ../..")
	requireDesktopLine(t, "go.mod", goMod, "github.com/ebitengine/purego v0.11.3 // indirect")
	requireDesktopLine(t, "go.mod", goMod, "github.com/klauspost/compress v1.20.2 // indirect")
	requireDesktopLine(t, "go.mod", goMod, "golang.org/x/term v0.46.0 // indirect")
	for _, stale := range []string{
		"v3.0.0-beta.26",
		"github.com/adrg/xdg",
		"github.com/mattn/go-colorable",
		"github.com/go-json-experiment/json",
		"go 1.26.2",
	} {
		if strings.Contains(goMod, stale) {
			t.Errorf("go.mod still contains stale beta pin %q", stale)
		}
	}
}

func TestDesktopBuildDocsPins(t *testing.T) {
	readme := desktopTestFile(t, "README.md")
	for _, want := range []string{
		"macOS 13+",
		"Go 1.27.5+",
		"`github.com/wailsapp/wails/v3 v3.2.0` (2026-12-23)",
	} {
		if !strings.Contains(readme, want) {
			t.Errorf("README.md: missing %q", want)
		}
	}
	for _, stale := range []string{"macOS 12+", "Go 1.25+", "v3.0.0-beta.26", "beta.26"} {
		if strings.Contains(readme, stale) {
			t.Errorf("README.md still carries stale requirement %q", stale)
		}
	}

	build := desktopTestFile(t, "build.sh")
	requireDesktopLine(t, "build.sh", build, `min_macos="13.0"`)
	if strings.Contains(build, `min_macos="12.0"`) {
		t.Error(`build.sh still pins min_macos="12.0"`)
	}
	if !strings.Contains(desktopTestFile(t, "build/config.yml"), `minimum_version: "13.0"`) {
		t.Error(`build/config.yml: missing minimum_version: "13.0"`)
	}
	info := desktopTestFile(t, "build/darwin/Info.plist")
	for _, want := range []string{"<key>LSMinimumSystemVersion</key>", "<string>13.0</string>"} {
		if !strings.Contains(info, want) {
			t.Errorf("build/darwin/Info.plist: missing %q", want)
		}
	}
}
