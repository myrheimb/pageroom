// Package browsertest runs built pages in a headless browser. Only tests use it.
package browsertest

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func find() string {
	if root := os.Getenv("PLAYWRIGHT_BROWSERS_PATH"); root != "" {
		if matches, _ := filepath.Glob(filepath.Join(root, "chromium_headless_shell-*", "*", "chrome-headless-shell")); len(matches) > 0 {
			return matches[0]
		}
	}
	for _, name := range []string{"chrome-headless-shell", "chromium", "google-chrome", "chrome", "/Applications/Chromium.app/Contents/MacOS/Chromium", "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"} {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

// Require returns the browser's path. Without one it skips the test, and fails
// it on CI.
func Require(t *testing.T) string {
	t.Helper()
	browser := find()
	if browser == "" {
		if os.Getenv("CI") != "" {
			t.Fatal("no Chromium or Chrome installed")
		}
		t.Skip("no Chromium or Chrome installed")
	}
	return browser
}

// Probe appends the probe script to a built page and returns the document as it
// looks after the script has run.
func Probe(t *testing.T, page, windowSize, probe string, extraArgs ...string) []byte {
	t.Helper()
	browser := Require(t)
	raw, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(page, append(raw, probe...), 0o644); err != nil {
		t.Fatal(err)
	}

	// chrome-headless-shell honours --window-size=360,800 exactly, unlike the full
	// Chromium whose headless window stays at about 500px wide. --single-process
	// is what lets it start inside the Claude Code sandbox, and HUGO_RELATIVEURLS
	// lets the built page load its CSS from file://.
	args := append([]string{"--no-sandbox", "--single-process", "--disable-gpu", "--user-data-dir=" + t.TempDir(), "--window-size=" + windowSize, "--dump-dom"}, extraArgs...)
	args = append(args, "file://"+page)
	if filepath.Base(browser) != "chrome-headless-shell" {
		args = append([]string{"--headless=new"}, args...)
	}
	out, err := exec.Command(browser, args...).CombinedOutput()
	// A single-process browser sometimes crashes while shutting down, after it has printed the whole page.
	if err != nil && !strings.Contains(string(out), "</html>") {
		t.Fatalf("browser: %v\n%s", err, out)
	}
	return out
}
