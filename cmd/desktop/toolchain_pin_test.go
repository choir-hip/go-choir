package main

// Failure list for the desktop toolchain upgrade:
//
//  1. Root and cmd/desktop go.mod share the language floor `go 1.26.2` and
//     the explicit `toolchain go1.27.5` required by the compiler guard;
//     Wails must be the exact stable v3.2.0 tag, not a beta.
//  2. The local root replacement `replace github.com/yusefmosiah/go-choir => ../..`
//     must stay in place; this module builds against the checkout.
//  3. The Wails v3.2.0 module graph carries github.com/ebitengine/purego,
//     golang.org/x/term and github.com/klauspost/compress; beta-only
//     github.com/adrg/xdg, github.com/mattn/go-colorable and
//     github.com/go-json-experiment/json are gone. Presence is tested, not
//     incidental transitive versions, because the shared root graph may select
//     valid newer minimums.
//  4. Go 1.27 requires macOS 13 Ventura or later, so build.sh's minimum macOS
//     pin and the README/config/Info.plist deployment target must move from
//     12.0 to 13.0 together.
//  5. README requirements and the Wails version section must name macOS 13+,
//     Go 1.27.5+ and stable v3.2.0, not Go 1.25+ and beta.26.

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

func requireDesktopModule(t *testing.T, name, text, module string) {
	t.Helper()
	prefix := module + " "
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), prefix) {
			return
		}
	}
	t.Errorf("%s: missing requirement on %s", name, module)
}

func TestDesktopToolchainPins(t *testing.T) {
	goMod := desktopTestFile(t, "go.mod")
	rootGoMod := desktopTestFile(t, "../../go.mod")
	for _, mod := range []struct {
		name string
		text string
	}{
		{"go.mod", goMod},
		{"../../go.mod", rootGoMod},
	} {
		requireDesktopLine(t, mod.name, mod.text, "go 1.26.2")
		requireDesktopLine(t, mod.name, mod.text, "toolchain go1.27.5")
	}
	requireDesktopLine(t, "go.mod", goMod, "github.com/wailsapp/wails/v3 v3.2.0")
	requireDesktopLine(t, "go.mod", goMod, "replace github.com/yusefmosiah/go-choir => ../..")
	for _, module := range []string{
		"github.com/ebitengine/purego",
		"github.com/klauspost/compress",
		"golang.org/x/term",
	} {
		requireDesktopModule(t, "go.mod", goMod, module)
	}
	for _, stale := range []string{
		"v3.0.0-beta.26",
		"github.com/adrg/xdg",
		"github.com/mattn/go-colorable",
		"github.com/go-json-experiment/json",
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
