package appearance

import (
	"encoding/json"
	"html"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/myrheimb/pageroom/internal/browsertest"
	pages "github.com/myrheimb/pageroom/internal/site"
	"github.com/myrheimb/pageroom/internal/starter"
)

func site(t *testing.T, files map[string]string) string {
	root := t.TempDir()
	for p, c := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		_ = os.WriteFile(full, []byte(c), 0o644)
	}
	return root
}

func TestEmptyTokensChangeNothing(t *testing.T) {
	if css := (Tokens{Radius: -1}).CSS(); css != "" {
		t.Fatalf("got %q", css)
	}
}

func TestRadius(t *testing.T) {
	for radius, valid := range map[int]bool{-2: false, -1: true, 0: true, MaxRadius: true, MaxRadius + 1: false} {
		if got := (Tokens{Radius: radius}).Validate() == nil; got != valid {
			t.Errorf("radius %d: valid = %v, want %v", radius, got, valid)
		}
	}
	if css := (Tokens{Radius: 0}).CSS(); !strings.Contains(css, "border-radius: 0px;") {
		t.Fatalf("square corners missing: %q", css)
	}
	if css := (Tokens{Radius: 6}).CSS(); !strings.Contains(css, "border-radius: 6px;") {
		t.Fatalf("got %q", css)
	}
}

func TestSavedStyleWithoutRadiusIsThemeDefault(t *testing.T) {
	root := site(t, map[string]string{"assets/css/pageroom.css": tokensPfx + `{"primary":"#ff6600"} */` + "\n"})
	got := (&Engine{Root: root}).Load()
	if got.Tokens.Primary != "#ff6600" || got.Tokens.Radius != -1 {
		t.Fatalf("got %+v", got.Tokens)
	}
}

func TestValidateBlocksInjection(t *testing.T) {
	if err := (Tokens{Primary: "red;} body{display:none"}).Validate(); err == nil {
		t.Fatal("accepted CSS injection via color")
	}
	if err := (Tokens{BodyFont: "Comic Sans"}).Validate(); err == nil {
		t.Fatal("accepted unknown font")
	}
}

func TestPartialHookRoundTrip(t *testing.T) {
	root := site(t, map[string]string{
		"themes/paper/layouts/_default/baseof.html":      `<head>{{ partial "extend_head.html" . }}</head>`,
		"themes/paper/layouts/partials/extend_head.html": `<!-- theme extension point -->`,
	})
	e := &Engine{Root: root, Theme: "paper"}
	hook := e.DetectHook()
	if hook.Kind != "partial" || hook.Target != "layouts/partials/extend_head.html" {
		t.Fatalf("%+v", hook)
	}
	in := Style{Tokens: Tokens{Primary: "#ff6600", BodyFont: "humanist", Radius: 6}, CustomCSS: ".hero { padding: 2rem; }"}
	if _, err := e.Save(in); err != nil {
		t.Fatal(err)
	}
	override, _ := os.ReadFile(filepath.Join(root, "layouts/partials/extend_head.html"))
	if !strings.Contains(string(override), "theme extension point") || !strings.Contains(string(override), "pageroom.css") {
		t.Fatalf("override: %s", override)
	}
	_, _ = e.Save(in) // idempotent
	override2, _ := os.ReadFile(filepath.Join(root, "layouts/partials/extend_head.html"))
	if strings.Count(string(override2), "pageroom.css") != 1 {
		t.Fatal("snippet added twice")
	}
	if _, err := os.Stat(filepath.Join(root, "themes/paper/layouts/partials/extend_head.html")); err != nil {
		t.Fatal("theme file touched")
	}
	got := e.Load()
	if !reflect.DeepEqual(got.Tokens, in.Tokens) || got.CustomCSS != in.CustomCSS {
		t.Fatalf("load: %+v", got)
	}
}

func TestCustomCSSHookPreservesDeveloperCSS(t *testing.T) {
	root := site(t, map[string]string{
		"themes/blow/layouts/partials/head.html": `{{ $c := resources.Get "css/custom.css" }}`,
		"assets/css/custom.css":                  ".dev { color: red; }\n",
	})
	e := &Engine{Root: root, Theme: "blow"}
	in := Style{Tokens: Tokens{Background: "#ffffff", Radius: -1}}
	if _, err := e.Save(in); err != nil {
		t.Fatal(err)
	}
	in.Tokens.Background = "#000000"
	_, _ = e.Save(in)
	b, _ := os.ReadFile(filepath.Join(root, "assets/css/custom.css"))
	s := string(b)
	if !strings.Contains(s, ".dev { color: red; }") || strings.Count(s, beginMarker) != 1 || !strings.Contains(s, "#000000") {
		t.Fatalf("custom.css:\n%s", s)
	}
	if got := e.Load(); got.Tokens.Background != "#000000" {
		t.Fatalf("load %+v", got)
	}
}

func TestNoHook(t *testing.T) {
	root := site(t, map[string]string{"themes/bare/layouts/_default/baseof.html": `<head></head>`})
	e := &Engine{Root: root, Theme: "bare"}
	if h := e.DetectHook(); h.Supported || h.Suggestion == "" {
		t.Fatalf("%+v", h)
	}
}

var manrope = SiteFont{Family: "Manrope", Fallback: "geometric", Files: []FontFile{
	{Path: "fonts/manrope.woff2", Weight: "200 800", Style: "normal", UnicodeRange: "U+0000-00FF, U+0131"},
}}

func TestSiteFontCSS(t *testing.T) {
	tokens := Tokens{BodyFont: "Manrope", HeadingFont: "Manrope", Fonts: []SiteFont{manrope}, Radius: -1}
	if err := tokens.Validate(); err != nil {
		t.Fatal(err)
	}
	css := tokens.CSS()
	for _, want := range []string{
		`@font-face {`,
		`font-family: "Manrope";`,
		`src: url("../fonts/manrope.woff2") format("woff2");`,
		`font-weight: 200 800;`,
		`font-style: normal;`,
		`unicode-range: U+0000-00FF, U+0131;`,
		`--pr-body-font: "Manrope", ` + FontStacks["geometric"] + `;`,
		`--pr-heading-font: "Manrope", ` + FontStacks["geometric"] + `;`,
	} {
		if !strings.Contains(css, want) {
			t.Errorf("missing %q in:\n%s", want, css)
		}
	}
	if strings.Contains(css, "url(\"/") || strings.Contains(css, "http") {
		t.Errorf("font URL is not relative:\n%s", css)
	}
}

func TestSiteFontUnusedOrUnlisted(t *testing.T) {
	if err := (Tokens{BodyFont: "Manrope"}).Validate(); err == nil {
		t.Fatal("accepted a font that is not listed")
	}
	if css := (Tokens{BodyFont: "humanist", Fonts: []SiteFont{manrope}, Radius: -1}).CSS(); strings.Contains(css, "@font-face") {
		t.Fatalf("unused font emitted:\n%s", css)
	}
}

func TestSiteFontValidationBlocksInjection(t *testing.T) {
	bad := manrope
	bad.Files = []FontFile{{Path: "fonts/a.woff2\") ;} body{display:none", Weight: "400", Style: "normal"}}
	if err := (Tokens{Fonts: []SiteFont{bad}}).Validate(); err == nil {
		t.Fatal("accepted a hostile font path")
	}
	bad = manrope
	bad.Family = `x"; } body{display:none`
	if err := (Tokens{Fonts: []SiteFont{bad}}).Validate(); err == nil {
		t.Fatal("accepted a hostile family")
	}
}

func TestSiteFontFormats(t *testing.T) {
	for extension, format := range map[string]string{"woff2": "woff2", "woff": "woff", "ttf": "truetype", "otf": "opentype"} {
		font := SiteFont{Family: "Manrope", Fallback: "geometric", Files: []FontFile{{Path: "fonts/manrope." + extension, Weight: "400", Style: "normal"}}}
		css := Tokens{BodyFont: "Manrope", Fonts: []SiteFont{font}, Radius: -1}.CSS()
		want := `src: url("../fonts/manrope.` + extension + `") format("` + format + `");`
		if !strings.Contains(css, want) {
			t.Errorf("missing %q in:\n%s", want, css)
		}
	}
}

func TestColorSchemeFollowsChosenColors(t *testing.T) {
	for name, test := range map[string]struct {
		tokens Tokens
		scheme string
	}{
		"light background":            {Tokens{Background: "#faf3e0"}, "light"},
		"dark background":             {Tokens{Background: "#0b1a3a"}, "dark"},
		"short and alpha background":  {Tokens{Background: "#000000cc"}, "dark"},
		"background beats text":       {Tokens{Background: "#fff", Text: "#eeeeee"}, "light"},
		"dark text":                   {Tokens{Text: "#222"}, "light"},
		"light text":                  {Tokens{Text: "#eee"}, "dark"},
		"text beats heading":          {Tokens{Text: "#222222", Heading: "#eeeeee"}, "light"},
		"dark heading":                {Tokens{Heading: "#14532d"}, "light"},
		"light heading":               {Tokens{Heading: "#fde68a"}, "dark"},
		"main color alone fixes none": {Tokens{Primary: "#2563eb"}, ""},
	} {
		test.tokens.Radius = -1
		css := test.tokens.CSS()
		if test.scheme == "" && strings.Contains(css, "color-scheme") {
			t.Errorf("%s: mode is fixed:\n%s", name, css)
		}
		if test.scheme != "" && !strings.Contains(css, "color-scheme: "+test.scheme+";") {
			t.Errorf("%s: want %s:\n%s", name, test.scheme, css)
		}
	}
}

func TestButtonLabelIsBlackOrWhite(t *testing.T) {
	for primary, label := range map[string]string{"#f97316": "#000", "#2563eb": "#fff", "#facc15": "#000", "#fff": "#000", "#000": "#fff"} {
		if css := (Tokens{Primary: primary, Radius: -1}).CSS(); !strings.Contains(css, "--pr-on-accent: "+label+";") {
			t.Errorf("%s: want %s labels:\n%s", primary, label, css)
		}
	}
}

// markStates swaps the states a script can't set for attributes it can. They
// aren't classes, since those would stop button:not([class]) from matching.
var markStates = strings.NewReplacer(":visited", "[data-visited]", ":hover", "[data-hovered]", ":focus-visible", "[data-focused]")

// themedSite builds one page with every kind of text the colors reach, styled
// with the tokens. Visited links, hover and keyboard focus can be probed by
// marking elements as markStates describes.
func themedSite(t *testing.T, theme string, tokens Tokens) string {
	t.Helper()
	hugo, err := exec.LookPath("hugo")
	if err != nil {
		t.Skip("hugo is not installed")
	}
	dir := filepath.Join(t.TempDir(), "site")
	if err := starter.Create(dir, "Colors", "0.166.0"); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"content/colors.md": "---\ntitle: Colors\n---\n\n## Heading\n\nBody text with a [link](https://example.com/).\n\n{{< button href=\"/colors\" text=\"Theme button\" />}}\n\n{{< pr-button link=\"/colors\" >}}Button{{< /pr-button >}}\n\n{{< pr-hero button=\"Banner button\" link=\"/colors\" >}}\nBanner text.\n{{< /pr-hero >}}\n\n" + pages.ContactFormShortcode + "\n",
	}
	for _, name := range []string{"pr-button", "pr-hero"} {
		template, err := os.ReadFile(filepath.Join("..", "site", "shortcodes", name+".html"))
		if err != nil {
			t.Fatal(err)
		}
		files["layouts/shortcodes/"+name+".html"] = string(template)
	}
	for name, body := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	config, err := os.OpenFile(filepath.Join(dir, "hugo.toml"), os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := config.WriteString("\n[params.contactForm]\naction = \"https://example.com/send\"\n"); err != nil {
		t.Fatal(err)
	}
	if err := config.Close(); err != nil {
		t.Fatal(err)
	}
	opened, err := pages.Open(dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := opened.AddContactForm(); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Engine{Root: dir, Theme: theme}).Save(Style{Tokens: tokens}); err != nil {
		t.Fatal(err)
	}
	public := filepath.Join(dir, "public")
	cmd := exec.Command(hugo, "--source", dir, "--destination", public, "--theme", theme, "--cacheDir", t.TempDir())
	cmd.Env = append(os.Environ(), "HUGO_RELATIVEURLS=true")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("hugo: %v\n%s", err, out)
	}

	rewriteBuilt(t, public, markStates)
	return filepath.Join(public, "colors", "index.html")
}

// rewriteBuilt replaces text in the built pages and stylesheets.
func rewriteBuilt(t *testing.T, public string, replacer *strings.Replacer) {
	t.Helper()
	err := filepath.WalkDir(public, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || (!strings.HasSuffix(path, ".css") && !strings.HasSuffix(path, ".html")) {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(path, []byte(replacer.Replace(string(content))), 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// colorProbe paints each element's backgrounds and text color on a canvas, so
// the browser resolves oklch, color-mix and transparency to plain pixels.
const colorProbe = `<style>*, *::before, *::after { transition: none !important; animation: none !important; }</style><script>
const context = Object.assign(document.createElement("canvas"), {width: 1, height: 1}).getContext("2d", {willReadFrequently: true})
const paint = (color) => { context.fillStyle = color; context.fillRect(0, 0, 1, 1) }
const pixel = () => Array.from(context.getImageData(0, 0, 1, 1).data)
const paintBackgrounds = (element) => {
  const chain = []
  for (let node = element; node; node = node.parentElement) chain.unshift(getComputedStyle(node))
  context.filter = "none"
  context.clearRect(0, 0, 1, 1)
  paint("white")
  for (const style of chain) {
    context.filter = style.filter
    paint(style.backgroundColor)
  }
}
const colorsOf = (element) => {
  paintBackgrounds(element)
  const background = pixel()
  paint(getComputedStyle(element).color)
  return {foreground: pixel(), background}
}
const outlineOf = (element) => {
  paintBackgrounds(element.parentElement)
  const background = pixel()
  const style = getComputedStyle(element)
  context.filter = style.filter
  if (style.outlineStyle !== "none" && parseFloat(style.outlineWidth) > 0) paint(style.outlineColor)
  return {foreground: pixel(), background}
}
const selectors = {
  "body text": "main p:not(.meta):not(:has(a))",
  "text with link": "main p:has(a[href^='https://example.com'])",
  "title": "main h1",
  "heading": "main h2",
  "link": "main a[href^='https://example.com']",
  "theme button": "main a.button",
  "Pageroom button": "main a.pr-button",
  "banner button": "main .pr-hero a.pr-button",
  "plain button": "main button:not([class]):not([type=submit])",
  "send button": ".contact-form button",
  "nav button": ".nav .btn",
  "toggle": "main button.toggle",
}
const result = {dark: matchMedia("(prefers-color-scheme: dark)").matches, elements: {}, hovered: {}, focused: {}, outlines: {}}
const inState = (element, state, measure) => {
  element.dataset[state] = ""
  const colors = measure(element)
  delete element.dataset[state]
  return colors
}
for (const visited of [false, true]) {
  if (visited) document.querySelectorAll("a").forEach((link) => { link.dataset.visited = "" })
  for (const [name, selector] of Object.entries(selectors)) {
    const element = document.querySelector(selector)
    if (!element) continue
    const key = (visited ? "visited " : "") + name
    result.elements[key] = colorsOf(element)
    if (!["theme button", "Pageroom button", "banner button", "plain button", "send button", "nav button"].includes(name)) continue
    result.hovered[key] = inState(element, "hovered", colorsOf)
    result.focused[key] = inState(element, "focused", colorsOf)
    result.outlines[key] = inState(element, "focused", outlineOf)
  }
}
const skipLink = document.querySelector(".skip-link")
delete skipLink.dataset.visited
result.skipLink = [colorsOf(skipLink).foreground]
skipLink.dataset.visited = ""
result.skipLink.push(colorsOf(skipLink).foreground)
const header = document.querySelector(".site-header")
context.clearRect(0, 0, 1, 1)
paint(getComputedStyle(header).backgroundColor)
result.header = pixel()
document.documentElement.dataset.probe = JSON.stringify(result)
</script>`

type rgba [4]float64

type colorPair struct {
	Foreground rgba `json:"foreground"`
	Background rgba `json:"background"`
}

type colorReport struct {
	Dark     bool                 `json:"dark"`
	Elements map[string]colorPair `json:"elements"`
	Hovered  map[string]colorPair `json:"hovered"`
	Focused  map[string]colorPair `json:"focused"`
	Outlines map[string]colorPair `json:"outlines"`
	Header   rgba                 `json:"header"`
	SkipLink []rgba               `json:"skipLink"`
}

func probeColors(t *testing.T, page string, dark bool) colorReport {
	t.Helper()
	scheme := "1"
	if dark {
		scheme = "0"
	}
	out := browsertest.Probe(t, page, "1200,800", colorProbe, "--blink-settings=preferredColorScheme="+scheme)
	match := regexp.MustCompile(`<html[^>]* data-probe="([^"]*)"`).FindSubmatch(out)
	if match == nil {
		t.Fatalf("no probe result in\n%s", out)
	}
	var report colorReport
	if err := json.Unmarshal([]byte(html.UnescapeString(string(match[1]))), &report); err != nil {
		t.Fatal(err)
	}
	if report.Dark != dark {
		t.Fatalf("the visitor's dark mode is %v, want %v", report.Dark, dark)
	}
	return report
}

// forEachVisitor probes the page for a visitor in light and in dark mode.
func forEachVisitor(t *testing.T, page string, check func(dark bool, report colorReport)) {
	t.Helper()
	original, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}
	for _, dark := range []bool{false, true} {
		if err := os.WriteFile(page, original, 0o644); err != nil {
			t.Fatal(err)
		}
		check(dark, probeColors(t, page, dark))
	}
}

// requireReadable measures the named elements, visited and not.
func requireReadable(t *testing.T, page string, names ...string) {
	t.Helper()
	forEachVisitor(t, page, func(dark bool, report colorReport) {
		for _, name := range names {
			for _, element := range []string{name, "visited " + name} {
				colors, ok := report.Elements[element]
				if !ok {
					t.Fatalf("%s was not measured", element)
				}
				if ratio := contrast(colors.Foreground, colors.Background); ratio < 4.5 {
					t.Errorf("dark visitor %v: %s is %.2f to 1, %v on %v", dark, element, ratio, colors.Foreground, colors.Background)
				}
			}
		}
	})
}

func contrast(first, second rgba) float64 {
	luminance := func(color rgba) float64 {
		sum := 0.0
		for index, weight := range []float64{0.2126, 0.7152, 0.0722} {
			value := color[index] / 255
			if value <= 0.04045 {
				value /= 12.92
			} else {
				value = math.Pow((value+0.055)/1.055, 2.4)
			}
			sum += weight * value
		}
		return sum
	}
	high, low := luminance(first), luminance(second)
	if low > high {
		high, low = low, high
	}
	return (high + 0.05) / (low + 0.05)
}

var starterThemes = []string{"pageroom-paper", "pageroom-soft", "pageroom-studio", "pageroom-tinted"}

func TestChosenColorsStayReadable(t *testing.T) {
	cases := map[string]Tokens{}
	for colorName, primary := range map[string]string{"no": "", "orange": "#f97316", "blue": "#2563eb", "yellow": "#facc15"} {
		for backgroundName, background := range map[string]string{"cream": "#faf3e0", "navy": "#0b1a3a", "pink": "#fbcfe8", "medium-dark": "#475569"} {
			cases[backgroundName+" background, "+colorName+" main color"] = Tokens{Primary: primary, Background: background}
		}
		if primary != "" {
			cases[colorName+" main color only"] = Tokens{Primary: primary}
		}
	}
	// No "#" in the names, which end up in the path of the page's file:// URL.
	for _, hex := range []string{"22c55e", "10b981", "06b6d4", "00ff00"} {
		cases[hex+" main color only"] = Tokens{Primary: "#" + hex}
		cases["pink background, "+hex+" main color"] = Tokens{Primary: "#" + hex, Background: "#fbcfe8"}
	}
	cases["14532d main color only"] = Tokens{Primary: "#14532d"}
	for name, tokens := range cases {
		tokens.Radius = -1
		for _, theme := range starterThemes {
			t.Run(theme+"/"+name, func(t *testing.T) {
				t.Parallel()
				browsertest.Require(t)
				if strings.Contains(tokens.CSS(), "@container") {
					t.Error("the CSS needs container queries, which many browsers lack")
				}
				forEachVisitor(t, themedSite(t, theme, tokens), func(dark bool, report colorReport) {
					if len(report.Elements) != 18 {
						t.Fatalf("measured %d elements, want 18: %+v", len(report.Elements), report.Elements)
					}
					if report.SkipLink[0] != report.SkipLink[1] {
						t.Errorf("dark visitor %v: the visited skip link is %v, want %v", dark, report.SkipLink[1], report.SkipLink[0])
					}
					if len(report.Hovered) != 8 || len(report.Focused) != 8 || len(report.Outlines) != 8 {
						t.Fatalf("measured %d hovered buttons, %d focused buttons and %d outlines, want 8 of each", len(report.Hovered), len(report.Focused), len(report.Outlines))
					}
					if tokens.Primary != "" {
						main := Tokens{Primary: tokens.Primary}.rgb()
						for _, element := range []string{"send button", "visited send button"} {
							if got := report.Elements[element].Background; got != main {
								t.Errorf("dark visitor %v: %s is %v at rest, want the main color %v", dark, element, got, main)
							}
						}
					}
					for _, check := range []struct {
						state   string
						colors  map[string]colorPair
						minimum float64
					}{
						{"", report.Elements, 4.5},
						{"hovered ", report.Hovered, 4.5},
						{"focused ", report.Focused, 4.5},
						{"focus outline of ", report.Outlines, 3},
					} {
						for element, colors := range check.colors {
							if ratio := contrast(colors.Foreground, colors.Background); ratio < check.minimum {
								t.Errorf("dark visitor %v: %s%s is %.2f to 1, %v on %v", dark, check.state, element, ratio, colors.Foreground, colors.Background)
							}
						}
					}
				})
			})
		}
	}
}

// rgb is the main color as the probe reports it.
func (t Tokens) rgb() rgba {
	color := rgba{0, 0, 0, 255}
	for index := range 3 {
		channel, _ := strconv.ParseUint(t.Primary[1+2*index:3+2*index], 16, 8)
		color[index] = float64(channel)
	}
	return color
}

// The last two are the darkest and lightest greys on which no theme's own text
// color reads.
func TestMidToneBackgroundsStayReadable(t *testing.T) {
	for _, hex := range []string{"808080", "64748b", "16a34a", "dc2626", "2563eb", "646464", "999999"} {
		for _, theme := range starterThemes {
			t.Run(theme+"/"+hex, func(t *testing.T) {
				t.Parallel()
				browsertest.Require(t)
				page := themedSite(t, theme, Tokens{Background: "#" + hex, Radius: -1})
				requireReadable(t, page, "body text", "text with link", "title", "heading", "link")
			})
		}
	}
}

// The browser clips a saturated red or blue link to a color that contrasts less.
func TestSaturatedLinksStayReadable(t *testing.T) {
	for _, background := range []string{"333333", "3b0764", "9c9c9c"} {
		for name, primary := range map[string]string{"no": "", "blue": "#0000ff", "red": "#ff0000"} {
			for _, theme := range starterThemes {
				t.Run(theme+"/"+background+" background, "+name+" main color", func(t *testing.T) {
					t.Parallel()
					browsertest.Require(t)
					requireReadable(t, themedSite(t, theme, Tokens{Primary: primary, Background: "#" + background, Radius: -1}), "link")
				})
			}
		}
	}
}

func TestPrintedButtonsStayReadable(t *testing.T) {
	for _, hex := range []string{"646464", "475569"} {
		for _, theme := range starterThemes {
			t.Run(theme+"/"+hex, func(t *testing.T) {
				t.Parallel()
				browsertest.Require(t)
				page := themedSite(t, theme, Tokens{Background: "#" + hex, Radius: -1})
				rewriteBuilt(t, filepath.Dir(filepath.Dir(page)), strings.NewReplacer("@media print", "@media all", "@media screen", "@media not all"))
				requireReadable(t, page, "theme button", "Pageroom button", "banner button")
			})
		}
	}
}

func TestChosenTextColorIsKeptOnMidTone(t *testing.T) {
	css := Tokens{Background: "#808080", Text: "#123456", Radius: -1}.CSS()
	if !strings.Contains(css, "--pr-text: #123456;") || !strings.Contains(css, "--pr-heading: #000;") {
		t.Fatalf("want the chosen text color and a black heading:\n%s", css)
	}
}

func hue(color rgba) float64 {
	red, green, blue := color[0], color[1], color[2]
	degrees := math.Atan2(math.Sqrt(3)*(green-blue), 2*red-green-blue) * 180 / math.Pi
	return math.Mod(degrees+360, 360)
}

func TestStudioHeaderKeepsTheBackgroundHue(t *testing.T) {
	browsertest.Require(t)
	page := themedSite(t, "pageroom-studio", Tokens{Background: "#faf3e0", Radius: -1})
	// Some browsers mix "transparent" as a red hue. This one doesn't, so spell
	// the hue out.
	rewriteBuilt(t, filepath.Dir(filepath.Dir(page)), strings.NewReplacer("transparent)", "oklch(0 0 0 / 0))"))
	header := probeColors(t, page, false).Header
	cream := rgba{0xfa, 0xf3, 0xe0}
	if difference := math.Abs(hue(header) - hue(cream)); difference > 8 {
		t.Fatalf("header %v has hue %.0f, the background has %.0f", header, hue(header), hue(cream))
	}
}

func TestColorsOnAnotherTheme(t *testing.T) {
	const theme = `<style>a { color: #7b1fa2; } .button { background: #333; color: #fff; } .skip-link { background: #fff; color: #000; } button { color: inherit; } .toggle { background: none; } .nav .btn:hover { background: transparent; } :focus-visible { outline: 3px solid #1d4ed8; }</style>`
	probe := func(t *testing.T, tokens Tokens) colorReport {
		browsertest.Require(t)
		tokens.Radius = -1
		styles := markStates.Replace(theme + "<style>" + tokens.CSS() + "</style>")
		body := `<nav class="nav"><a class="btn" href="#">Menu button</a></nav><header class="site-header"></header><a class="skip-link" href="#">Skip</a><main><a href="https://example.com/">Link</a><a class="button" href="#">Button</a><button>Plain</button><button class="toggle">Menu</button></main>`
		root := site(t, map[string]string{"page.html": styles + body})
		return probeColors(t, filepath.Join(root, "page.html"), false)
	}

	t.Run("main color", func(t *testing.T) {
		report := probe(t, Tokens{Primary: "#facc15"})
		for _, element := range []string{"link", "visited link"} {
			if got, want := report.Elements[element].Foreground, (rgba{0xfa, 0xcc, 0x15, 255}); got != want {
				t.Errorf("%s is %v, want %v", element, got, want)
			}
		}
		for _, element := range []string{"theme button", "visited theme button"} {
			colors := report.Elements[element]
			if ratio := contrast(colors.Foreground, colors.Background); ratio < 4.5 {
				t.Errorf("%s is %.2f to 1, %v on %v", element, ratio, colors.Foreground, colors.Background)
			}
		}
	})

	t.Run("buttons", func(t *testing.T) {
		report := probe(t, Tokens{Primary: "#2563eb"})
		if got, want := report.Elements["toggle"].Foreground, (rgba{0, 0, 0, 255}); got != want {
			t.Errorf("the toggle's text is %v, want the inherited %v", got, want)
		}
		plain := report.Elements["plain button"]
		if got, want := plain.Background, (rgba{0x25, 0x63, 0xeb, 255}); got != want {
			t.Errorf("the plain button's background is %v, want %v", got, want)
		}
		if ratio := contrast(plain.Foreground, plain.Background); ratio < 4.5 {
			t.Errorf("the plain button is %.2f to 1, %v on %v", ratio, plain.Foreground, plain.Background)
		}
	})

	t.Run("hovered buttons", func(t *testing.T) {
		report := probe(t, Tokens{Primary: "#2563eb"})
		for _, element := range []string{"nav button", "plain button"} {
			colors := report.Hovered[element]
			if ratio := contrast(colors.Foreground, colors.Background); ratio < 4.5 {
				t.Errorf("the hovered %s is %.2f to 1, %v on %v", element, ratio, colors.Foreground, colors.Background)
			}
		}
	})

	for name, tokens := range map[string]Tokens{"cream background": {Background: "#faf3e0"}, "yellow main color": {Primary: "#facc15"}} {
		t.Run("focus outline of the theme with a "+name, func(t *testing.T) {
			report := probe(t, tokens)
			for _, element := range []string{"theme button", "plain button", "nav button"} {
				colors := report.Outlines[element]
				if ratio := contrast(colors.Foreground, colors.Background); ratio < 3 {
					t.Errorf("the outline of the %s is %.2f to 1, %v on %v", element, ratio, colors.Foreground, colors.Background)
				}
			}
		})
	}

	t.Run("background only", func(t *testing.T) {
		report := probe(t, Tokens{Background: "#faf3e0"})
		if got, want := report.Elements["link"].Foreground, (rgba{0x7b, 0x1f, 0xa2, 255}); got != want {
			t.Errorf("the theme's link is %v, want %v", got, want)
		}
	})
}
