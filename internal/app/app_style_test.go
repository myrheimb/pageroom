package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/myrheimb/pageroom/internal/appearance"
	"github.com/myrheimb/pageroom/internal/settings"
	"github.com/myrheimb/pageroom/internal/starter"
)

const (
	pageroomCSS = "assets/css/pageroom.css"
	customCSS   = "assets/css/custom.css"
	choices     = `/* pageroom-tokens: {"primary":"#22c55e","background":"#fdf6e3","text":"","heading":"","headingFont":"","bodyFont":"","fontSize":0,"contentWidth":0,"radius":-1} */`
	oldRules    = ":root {\n  --pr-primary: #22c55e;\n}\na { color: var(--pr-primary); }\n\n"
	ownCSS      = "/* --- Custom CSS --- */\n  .mine { color: red; }\n\n\n.also-mine {}\n"
	blockStart  = "/* >>> Pageroom styles (managed by Pageroom; edit in Appearance) >>> */\n"
	blockEnd    = "/* <<< Pageroom styles <<< */\n"
)

// newRules is what Pageroom writes today for choices.
func newRules() string {
	tokens := appearance.Tokens{Primary: "#22c55e", Background: "#fdf6e3", Radius: -1}
	return tokens.CSS() + "\n"
}

func newSiteWithFiles(t *testing.T, files map[string]string) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "site")
	if err := starter.Create(root, "Bakery", "0.166.0"); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func openSite(t *testing.T, root string) {
	t.Helper()
	store, err := settings.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &App{dirs: settings.Dirs{Data: t.TempDir()}, settings: store}
	t.Cleanup(a.closeSite)
	if _, err := a.OpenSite(root); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, root, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestOpenSiteRewritesOldStyleRules(t *testing.T) {
	windows := func(text string) string { return strings.ReplaceAll(text, "\n", "\r\n") }
	for _, test := range []struct{ name, file, old, want string }{
		{"pageroom.css", pageroomCSS, choices + "\n" + oldRules + ownCSS, choices + "\n" + newRules() + ownCSS},
		{
			"block in custom.css", customCSS,
			".before {}\n" + blockStart + choices + "\n" + oldRules + ownCSS + blockEnd + ".after {}\n",
			".before {}\n" + blockStart + choices + "\n" + newRules() + ownCSS + blockEnd + ".after {}\n",
		},
		{
			"Windows line endings", pageroomCSS,
			windows(choices + "\n" + oldRules + ownCSS),
			windows(choices+"\n") + newRules() + windows(ownCSS),
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := newSiteWithFiles(t, map[string]string{test.file: test.old})
			openSite(t, root)
			if got := readFile(t, root, test.file); got != test.want {
				t.Errorf("got:\n%q\nwant:\n%q", got, test.want)
			}
		})
	}
}

func TestOpenSiteLeavesStylesAlone(t *testing.T) {
	current := choices + "\n" + newRules() + ownCSS
	noChoices := `/* pageroom-tokens: {"primary":"","background":"","text":"","heading":"","headingFont":"","bodyFont":"","fontSize":0,"contentWidth":0,"radius":-1} */` + "\n\n" + ownCSS
	unreadable := func(line string) string { return line + "\n" + oldRules + ownCSS }
	for _, test := range []struct{ name, file, content string }{
		{"current pageroom.css", pageroomCSS, current},
		{"current block in custom.css", customCSS, blockStart + current + blockEnd},
		{"current with Windows line endings", pageroomCSS, strings.ReplaceAll(current, "\n", "\r\n")},
		{"no style choices", pageroomCSS, noChoices},
		{"no first line", pageroomCSS, oldRules + ownCSS},
		{"first line further down", pageroomCSS, "/* mine */\n" + choices + "\n" + oldRules + ownCSS},
		{"custom.css without a block", customCSS, choices + "\n" + oldRules + ownCSS},
		{"block without a first line", customCSS, blockStart + oldRules + ownCSS + blockEnd},
		{"block without the custom CSS line", customCSS, blockStart + choices + "\n" + oldRules + blockEnd + ownCSS},
		{"choices that don't parse", pageroomCSS, unreadable("/* pageroom-tokens: {broken */")},
		{"a color that isn't one", pageroomCSS, unreadable(`/* pageroom-tokens: {"background":"#f"} */`)},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := newSiteWithFiles(t, map[string]string{test.file: test.content})
			path := filepath.Join(root, filepath.FromSlash(test.file))
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			openSite(t, root)
			after, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			// A rewrite puts a new file in place, even with the same text.
			if !os.SameFile(before, after) || readFile(t, root, test.file) != test.content {
				t.Errorf("file was touched:\n%q", readFile(t, root, test.file))
			}
		})
	}

	t.Run("no stylesheet", func(t *testing.T) {
		root := newSiteWithFiles(t, nil)
		openSite(t, root)
		for _, name := range []string{pageroomCSS, customCSS} {
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(name))); !os.IsNotExist(err) {
				t.Errorf("%s was created: %v", name, err)
			}
		}
	})
}

func TestOpenSiteWhenStylesCannotBeWritten(t *testing.T) {
	old := choices + "\n" + oldRules + ownCSS
	root := newSiteWithFiles(t, map[string]string{pageroomCSS: old})
	dir := filepath.Join(root, "assets", "css")
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })

	openSite(t, root)

	if got := readFile(t, root, pageroomCSS); got != old {
		t.Errorf("the write did not fail:\n%q", got)
	}
}

func TestOpenSiteUpdatesShortcodes(t *testing.T) {
	older, err := os.ReadFile("../site/testdata/pr-hero-e211718.html")
	if err != nil {
		t.Fatal(err)
	}
	const template = "layouts/shortcodes/pr-hero.html"
	root := newSiteWithFiles(t, map[string]string{template: string(older)})

	openSite(t, root)

	current, err := os.ReadFile("../site/shortcodes/pr-hero.html")
	if err != nil {
		t.Fatal(err)
	}
	if readFile(t, root, template) != string(current) {
		t.Error("older template not replaced")
	}
}
