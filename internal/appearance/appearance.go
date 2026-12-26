// Package appearance turns style choices (colors, fonts, corner roundness)
// and custom CSS into a stylesheet, and hooks it into the site's Hugo theme
// without editing the theme.
package appearance

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/myrheimb/pageroom/internal/fsutil"
)

const MaxRadius = 24

type Tokens struct {
	Primary      string `json:"primary"`
	Background   string `json:"background"`
	Text         string `json:"text"`
	Heading      string `json:"heading"`
	HeadingFont  string `json:"headingFont"`
	BodyFont     string `json:"bodyFont"`
	FontSize     int    `json:"fontSize"`     // px, base
	ContentWidth int    `json:"contentWidth"` // px, 0 = theme default
	Radius       int    `json:"radius"`       // px, -1 = theme default, 0 = square corners

	// Fonts are font files stored on the site (under static/), which
	// HeadingFont and BodyFont may name by family.
	Fonts []SiteFont `json:"fonts,omitempty"`
}

type SiteFont struct {
	Family   string     `json:"family"`
	Fallback string     `json:"fallback"` // FontStacks key used when the files fail to load. Empty means "system".
	Files    []FontFile `json:"files"`
}

type FontFile struct {
	Path         string `json:"path"`                   // under static/, such as fonts/manrope.woff2
	Weight       string `json:"weight"`                 // "400" or a range such as "200 800"
	Style        string `json:"style"`                  // normal, italic or oblique
	UnicodeRange string `json:"unicodeRange,omitempty"` // such as "U+0000-00FF"
}

type Style struct {
	Tokens    Tokens `json:"tokens"`
	CustomCSS string `json:"customCSS"`
}

// FontStacks are curated font choices that use fonts already on visitors'
// devices, so nothing loads from third parties.
var FontStacks = map[string]string{
	"system":       `system-ui, -apple-system, "Segoe UI", Roboto, sans-serif`,
	"humanist":     `Seravek, "Gill Sans Nova", Ubuntu, Calibri, "DejaVu Sans", source-sans-pro, sans-serif`,
	"geometric":    `Avenir, Montserrat, Corbel, "URW Gothic", source-sans-pro, sans-serif`,
	"classical":    `Optima, Candara, "Noto Sans", source-sans-pro, sans-serif`,
	"oldstyle":     `"Iowan Old Style", "Palatino Linotype", "URW Palladio L", P052, serif`,
	"transitional": `Charter, "Bitstream Charter", "Sitka Text", Cambria, serif`,
	"didone":       `Didot, "Bodoni MT", "Noto Serif Display", "URW Palladio L", P052, Sylfaen, serif`,
	"slab":         `Rockwell, "Rockwell Nova", "Roboto Slab", "DejaVu Serif", "Sitka Small", serif`,
	"rounded":      `ui-rounded, "Hiragino Maru Gothic ProN", Quicksand, Comfortaa, Manjari, "Arial Rounded MT", Calibri, source-sans-pro, sans-serif`,
	"mono":         `ui-monospace, "Cascadia Code", "Source Code Pro", Menlo, Consolas, "DejaVu Sans Mono", monospace`,
}

const (
	beginMarker = "/* >>> Pageroom styles (managed by Pageroom; edit in Appearance) >>> */"
	endMarker   = "/* <<< Pageroom styles <<< */"
	customMark  = "/* --- Custom CSS --- */"
	tokensPfx   = "/* pageroom-tokens: "
)

var (
	colorRe        = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)
	familyRe       = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 _-]*$`)
	fontPathRe     = regexp.MustCompile(`^fonts/[A-Za-z0-9][A-Za-z0-9._-]*$`)
	fontWeightRe   = regexp.MustCompile(`^[1-9][0-9]{2}(?: [1-9][0-9]{2})?$`)
	unicodeRangeRe = regexp.MustCompile(`^U\+[0-9A-Fa-f?]{1,6}(?:-[0-9A-Fa-f]{1,6})?(?:, ?U\+[0-9A-Fa-f?]{1,6}(?:-[0-9A-Fa-f]{1,6})?)*$`)
)

func (f SiteFont) validate() error {
	if !familyRe.MatchString(f.Family) {
		return fmt.Errorf("invalid font family %q", f.Family)
	}
	if _, builtIn := FontStacks[f.Family]; builtIn {
		return fmt.Errorf("font family %q clashes with a built-in font", f.Family)
	}
	if _, ok := FontStacks[f.Fallback]; f.Fallback != "" && !ok {
		return fmt.Errorf("unknown fallback font %q", f.Fallback)
	}
	for _, file := range f.Files {
		switch {
		case !fontPathRe.MatchString(file.Path) || strings.Contains(file.Path, ".."):
			return fmt.Errorf("invalid font file path %q", file.Path)
		case !fontWeightRe.MatchString(file.Weight):
			return fmt.Errorf("invalid font weight %q", file.Weight)
		case file.Style != "normal" && file.Style != "italic" && file.Style != "oblique":
			return fmt.Errorf("invalid font style %q", file.Style)
		case file.UnicodeRange != "" && !unicodeRangeRe.MatchString(file.UnicodeRange):
			return fmt.Errorf("invalid unicode range %q", file.UnicodeRange)
		}
	}
	return nil
}

// stack is the font-family value for a font name: a built-in stack, or a
// site font followed by its fallback. Unknown names give "".
func (t Tokens) stack(name string) string {
	if stack, ok := FontStacks[name]; ok {
		return stack
	}
	for _, font := range t.Fonts {
		if font.Family == name {
			fallback := font.Fallback
			if fallback == "" {
				fallback = "system"
			}

			return fmt.Sprintf("%q, %s", font.Family, FontStacks[fallback])
		}
	}

	return ""
}

var fontFormats = map[string]string{".otf": "opentype", ".ttf": "truetype", ".woff": "woff", ".woff2": "woff2"}

// fontFaces renders @font-face rules for the site fonts in use. URLs are
// relative to the stylesheet, so they work when the site is in a subfolder.
func (t Tokens) fontFaces() string {
	var b strings.Builder
	for _, font := range t.Fonts {
		if font.Family != t.HeadingFont && font.Family != t.BodyFont {
			continue
		}
		for _, file := range font.Files {
			format := fontFormats[strings.ToLower(filepath.Ext(file.Path))]
			fmt.Fprintf(&b, "@font-face {\n  font-family: %q;\n  src: url(\"../%s\") format(%q);\n  font-weight: %s;\n  font-style: %s;\n  font-display: swap;\n", font.Family, file.Path, format, file.Weight, file.Style)
			if file.UnicodeRange != "" {
				fmt.Fprintf(&b, "  unicode-range: %s;\n", file.UnicodeRange)
			}
			b.WriteString("}\n")
		}
	}

	return b.String()
}

// Validate rejects values that could break out of the stylesheet.
func (t Tokens) Validate() error {
	for name, c := range map[string]string{"primary": t.Primary, "background": t.Background, "text": t.Text, "heading": t.Heading} {
		if c != "" && !colorRe.MatchString(c) {
			return fmt.Errorf("%s color must look like #1a2b3c", name)
		}
	}
	for _, font := range t.Fonts {
		if err := font.validate(); err != nil {
			return err
		}
	}
	for _, f := range []string{t.HeadingFont, t.BodyFont} {
		if f != "" && t.stack(f) == "" {
			return fmt.Errorf("unknown font %q", f)
		}
	}
	if t.FontSize != 0 && (t.FontSize < 12 || t.FontSize > 28) {
		return errors.New("text size must be between 12 and 28")
	}
	if t.ContentWidth != 0 && (t.ContentWidth < 480 || t.ContentWidth > 2000) {
		return errors.New("content width must be between 480 and 2000")
	}
	if t.Radius < -1 || t.Radius > MaxRadius {
		return fmt.Errorf("rounded corners must be between 0 and %d", MaxRadius)
	}
	return nil
}

// luminance is the WCAG relative luminance of a validated color. Alpha is
// ignored.
func luminance(color string) float64 {
	hex := color[1:]
	if len(hex) == 3 {
		hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	}
	var red, green, blue uint8
	_, _ = fmt.Sscanf(hex, "%02x%02x%02x", &red, &green, &blue)
	return 0.2126*linear(float64(red)/255) + 0.7152*linear(float64(green)/255) + 0.0722*linear(float64(blue)/255)
}

// linear undoes the sRGB gamma of a channel between 0 and 1.
func linear(channel float64) float64 {
	if channel <= 0.04045 {
		return channel / 12.92
	}
	return math.Pow((channel+0.055)/1.055, 2.4)
}

// gamma is the inverse of linear.
func gamma(value float64) float64 {
	if value <= 0.0031308 {
		return value * 12.92
	}
	return 1.055*math.Pow(value, 1/2.4) - 0.055
}

// isDark reports whether white reads better than black on a validated color.
func isDark(color string) bool {
	// The luminance at which black and white contrast equally.
	return luminance(color) < 0.179
}

// isMidTone reports whether a background is too close in lightness to any
// theme's own text color, light or dark, for it to contrast 4.5 to 1.
func isMidTone(color string) bool {
	value := luminance(color)
	return value > 0.12 && value < 0.33
}

// linkLimit is the oklch lightness a link may have at most on a light
// background, or must have at least on a dark one, to contrast 4.5 to 1.
func linkLimit(background string) float64 {
	// The cube root of a grey's luminance is its oklch lightness. Colors of the
	// same lightness differ a little in luminance, hence the margins. The light
	// one is larger, since the browser clips a saturated green or cyan that dark
	// to a lighter color.
	if isDark(background) {
		return min(1, math.Cbrt(4.5*(luminance(background)+0.05)-0.05)+0.03)
	}
	return math.Cbrt((luminance(background)+0.05)/4.5-0.05) - 0.06
}

// outlineLimit is linkLimit for a focus outline, which has to contrast 3 to 1.
// It allows for Soft's outline, which lets 40% of the background through. The
// margin also covers the Banner block, which tints the page behind its button.
func outlineLimit(background string) float64 {
	value, margin := luminance(background), 0.08
	target := 3*(value+0.05) - 0.05
	if !isDark(background) {
		target, margin = (value+0.05)/3-0.05, -margin
	}
	channel := (gamma(target) - 0.4*gamma(value)) / 0.6
	return min(1, max(0, math.Cbrt(linear(max(0, channel)))+margin))
}

// colorScheme is the light or dark mode the chosen colors were picked for, or
// "" when they leave the visitor's mode alone.
func (t Tokens) colorScheme() string {
	if t.Background != "" {
		if isDark(t.Background) {
			return "dark"
		}
		return "light"
	}
	if text := cmp.Or(t.Text, t.Heading); text != "" {
		if isDark(text) {
			return "light"
		}
		return "dark"
	}
	return ""
}

// The starter themes' dark versions of the main color read on a background that
// needs at most this lightness. They are lighter than this, but the browser
// clips a saturated red or blue to a darker color.
const themeDarkest = 0.65

// withMidToneColors chooses black or white for the text and heading colors that
// a mid-tone background leaves unchosen.
func (t Tokens) withMidToneColors() Tokens {
	if t.Background == "" || !isMidTone(t.Background) {
		return t
	}
	readable := "#000"
	if isDark(t.Background) {
		readable = "#fff"
	}
	t.Text, t.Heading = cmp.Or(t.Text, readable), cmp.Or(t.Heading, readable)
	return t
}

// linkColors gives the oklch lightness a link may have at most in light mode
// and must have at least in dark mode, and the chroma it may have in each.
// Without a chosen background, the theme's dark version is left as it is.
func (t Tokens) linkColors() (lightest, darkest float64, lightChroma, darkChroma string) {
	lightest, lightChroma, darkChroma = 0.49, "c", "c"
	if t.Background == "" {
		return
	}
	if isDark(t.Background) {
		darkest = linkLimit(t.Background)
	} else {
		lightest = min(lightest, linkLimit(t.Background))
	}
	// A color that light or dark has to lose chroma, or the browser clips it to
	// one that contrasts less.
	switch {
	case darkest > 0.72:
		darkChroma = "min(c, .08)"
	case darkest > themeDarkest:
		darkChroma = "min(c, .13)"
	}
	if lightest < 0.35 {
		lightChroma = "min(c, .13)"
	}
	// A mid-tone leaves no room for a tint. Only grey is sure to read on it.
	if isMidTone(t.Background) {
		lightChroma, darkChroma = "0", "0"
	}
	return
}

// relativeColors guards the rules that older browsers would get wrong.
const relativeColors = "@supports (color: oklch(from red l c h)) and (color: light-dark(red, red))"

// CSS renders the tokens. Only chosen values produce rules, so an untouched
// Style panel leaves the theme exactly as designed.
func (t Tokens) CSS() string {
	t = t.withMidToneColors()
	var vars, rules []string
	add := func(v, val string) {
		if val != "" {
			vars = append(vars, fmt.Sprintf("  --pr-%s: %s;", v, val))
		}
	}
	add("primary", t.Primary)
	add("bg", t.Background)
	add("text", t.Text)
	add("heading", t.Heading)
	add("heading-font", t.stack(t.HeadingFont))
	add("body-font", t.stack(t.BodyFont))
	if len(vars) == 0 && t.FontSize == 0 && t.ContentWidth == 0 && t.Radius < 0 {
		return ""
	}
	if scheme := t.colorScheme(); scheme != "" {
		// Screen only, so themes can still print in light mode.
		rules = append(rules, fmt.Sprintf("@media screen { :root { color-scheme: %s; } }", scheme))
	}
	if t.Background != "" {
		rules = append(rules, "body { background-color: var(--pr-bg); }")
	}
	lightest, darkest, lightChroma, darkChroma := t.linkColors()
	// Without a chosen main color, a starter theme picks its own versions of its
	// color, and they don't all read on a chosen background.
	accent := ""
	switch {
	case t.Background == "" || t.Primary != "":
	case !isDark(t.Background):
		accent = fmt.Sprintf("min(l, %.3f) %s", lightest, lightChroma)
	case darkest > themeDarkest:
		accent = fmt.Sprintf("max(l, %.3f) %s", darkest, darkChroma)
	}
	if accent != "" {
		// Screen only, since the label color in print is the one for light mode.
		rules = append(rules, "@media screen { "+relativeColors+" { :root { --pr-accent: oklch(from var(--pr-primary) "+accent+" h); } } }")
	}
	if t.Text != "" {
		rules = append(rules, "body { color: var(--pr-text); }")
	}
	if t.BodyFont != "" {
		rules = append(rules, "body { font-family: var(--pr-body-font); }")
	}
	if t.FontSize != 0 {
		rules = append(rules, fmt.Sprintf("html { font-size: %dpx; }", t.FontSize))
	}
	if t.HeadingFont != "" {
		rules = append(rules, "h1, h2, h3, h4, h5, h6 { font-family: var(--pr-heading-font); }")
	}
	if t.Heading != "" {
		rules = append(rules, "h1, h2, h3, h4, h5, h6 { color: var(--pr-heading); }")
	}
	// A version of the accent that is light or dark enough for the page.
	readable := func(lightest, darkest float64) string {
		return fmt.Sprintf("light-dark(oklch(from var(--pr-accent) min(l, %.3f) %s h), oklch(from var(--pr-accent) max(l, %.3f) %s h))", lightest, lightChroma, darkest, darkChroma)
	}
	if t.Primary != "" {
		// The hover shade moves away from the label color, so it stays readable.
		label, away := "#000", "#fff"
		if isDark(t.Primary) {
			label, away = "#fff", "#000"
		}
		// --pr-accent is a theme's own light and dark version of the main color.
		// On buttons it is the main color itself, so the label color fits.
		rules = append(rules,
			"a, a:visited { color: var(--pr-accent, var(--pr-primary)); }",
			// Some themes' versions are too light or too dark to read. --pr-link
			// stays unset without --pr-accent, so other themes get the main color.
			relativeColors+" { a, a:visited { --pr-link: "+readable(lightest, darkest)+"; color: var(--pr-link, var(--pr-primary)); } }",
			fmt.Sprintf("button, .button, .btn, .pr-button, input[type=submit] { --pr-accent: var(--pr-primary); --pr-on-accent: %s; }", label),
			// A button with a class may be an icon or a transparent toggle. The
			// contact form styles its button further down the page, so it takes
			// the longer selector to win.
			"button:not([class]), .button, .btn, input[type=submit], form.contact-form button { background-color: var(--pr-primary); border-color: var(--pr-primary); color: var(--pr-on-accent); }",
			".button:visited, .btn:visited { color: var(--pr-on-accent); }",
			".skip-link:visited { color: var(--pr-on-accent, var(--pr-primary)); }",
			// Pageroom's Button brightens itself from a style further down the page.
			"a.pr-button:hover, a.pr-button:focus-visible { filter: none; }",
			// It takes its background from the accent, which changes on focus.
			"a.pr-button:focus-visible { background-color: var(--pr-primary); }",
			fmt.Sprintf("button:not([class]):hover, .button:hover, .btn:hover, a.pr-button:hover, input[type=submit]:hover { background-color: color-mix(in oklab, var(--pr-primary) 85%%, %s) !important; border-color: color-mix(in oklab, var(--pr-primary) 85%%, %s) !important; color: var(--pr-on-accent) !important; }", away, away))
	}
	if t.Primary != "" || t.Background != "" {
		// The starter themes outline a focused button with their accent, which can
		// vanish against the page. Changing the accent instead of the outline
		// leaves the outlines of themes without it alone.
		outlineLightest, outlineDarkest := outlineLimit("#ffffff"), 0.0
		switch {
		case t.Background == "":
		case isDark(t.Background):
			outlineDarkest = outlineLimit(t.Background)
		default:
			outlineLightest = outlineLimit(t.Background)
		}
		rules = append(rules, relativeColors+" { :root { --pr-ring: "+readable(outlineLightest, outlineDarkest)+"; } button:focus-visible, .button:focus-visible, .btn:focus-visible, .pr-button:focus-visible, input[type=submit]:focus-visible { --pr-accent: var(--pr-ring); } }")
	}
	if t.Radius >= 0 {
		rules = append(rules, fmt.Sprintf("button, .button, .btn, input, textarea, select, img { border-radius: %dpx; }", t.Radius))
	}
	if t.ContentWidth != 0 {
		rules = append(rules, fmt.Sprintf("main, article { max-width: %dpx; margin-left: auto; margin-right: auto; }", t.ContentWidth))
	}
	var b strings.Builder
	b.WriteString(t.fontFaces())
	if len(vars) > 0 {
		b.WriteString(":root {\n" + strings.Join(vars, "\n") + "\n}\n")
	}
	b.WriteString(strings.Join(rules, "\n"))
	b.WriteString("\n")
	return b.String()
}

type Hook struct {
	Kind       string `json:"kind"`   // "custom-css" (theme loads assets/css/custom.css), "partial", or "none"
	Target     string `json:"target"` // file Pageroom writes
	Supported  bool   `json:"supported"`
	Suggestion string `json:"suggestion,omitempty"`
}

type Engine struct {
	Root     string
	Theme    string
	HeadHook string // override from .pageroom.yaml
}

const stylesheet = "assets/css/pageroom.css"

var partialCall = regexp.MustCompile(`partial(?:Cached)?\s+"([^"]+)"`)

func (e *Engine) DetectHook() Hook {
	if e.HeadHook != "" {
		return Hook{Kind: "partial", Target: e.partialPath(e.HeadHook), Supported: true}
	}
	dirs := []string{filepath.Join(e.Root, "layouts")}
	if e.Theme != "" {
		dirs = append(dirs, filepath.Join(e.Root, "themes", e.Theme, "layouts"))
	}
	var calls []string
	customCSS := false
	for _, d := range dirs {
		_ = filepath.WalkDir(d, func(p string, de fs.DirEntry, err error) error {
			if err != nil || de.IsDir() || !strings.HasSuffix(p, ".html") {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return nil
			}
			if bytes.Contains(b, []byte("css/custom.css")) {
				customCSS = true
			}
			for _, m := range partialCall.FindAllSubmatch(b, -1) {
				calls = append(calls, string(m[1]))
			}
			return nil
		})
	}
	if customCSS {
		return Hook{Kind: "custom-css", Target: "assets/css/custom.css", Supported: true}
	}
	if name := bestHeadHook(calls); name != "" {
		return Hook{Kind: "partial", Target: e.partialPath(name), Supported: true}
	}
	return Hook{Kind: "none", Supported: false, Suggestion: `Your theme has no place for extra styles. Ask your developer to add {{ partial "pageroom.html" . }} inside <head> in the theme's base layout.`}
}

// bestHeadHook picks the partial a theme provides for site owners to extend <head>.
func bestHeadHook(calls []string) string {
	preferred := []string{"extend_head.html", "head/custom.html", "hooks/head-end.html", "custom_head.html",
		"custom-head.html", "head-custom.html", "docs/inject/head.html", "custom/head.html", "head/extend.html", "pageroom.html"}
	seen := map[string]bool{}
	for _, c := range calls {
		if !strings.HasSuffix(c, ".html") {
			c += ".html"
		}
		seen[c] = true
	}
	for _, p := range preferred {
		if seen[p] {
			return p
		}
	}
	for c := range seen {
		l := strings.ToLower(c)
		if strings.Contains(l, "head") && (strings.Contains(l, "custom") || strings.Contains(l, "extend") || strings.Contains(l, "inject") || strings.Contains(l, "hook")) {
			return c
		}
	}
	return ""
}

func (e *Engine) partialPath(name string) string {
	if !strings.HasSuffix(name, ".html") {
		name += ".html"
	}
	dir := "layouts/partials"
	// Hugo 0.146+ themes may use the new layouts/_partials folder.
	if e.Theme != "" && fsutil.Exists(filepath.Join(e.Root, "themes", e.Theme, "layouts", "_partials")) {
		dir = "layouts/_partials"
	}
	return dir + "/" + strings.TrimPrefix(name, "/")
}

const linkSnippet = `{{/* Pageroom styles */}}{{ with resources.Get "css/pageroom.css" }}<link rel="stylesheet" href="{{ (. | fingerprint).RelPermalink }}">{{ end }}`

func (e *Engine) Load() Style {
	var s Style
	s.Tokens.Radius = -1
	b, err := os.ReadFile(e.path(stylesheet))
	if err != nil {
		hook := e.DetectHook()
		if hook.Kind == "custom-css" {
			if b2, err := os.ReadFile(e.path(hook.Target)); err == nil {
				b = extractBlock(b2)
			}
		}
	}
	text := string(b)
	if i := strings.Index(text, tokensPfx); i >= 0 {
		rest := text[i+len(tokensPfx):]
		if j := strings.Index(rest, " */"); j >= 0 {
			_ = json.Unmarshal([]byte(rest[:j]), &s.Tokens)
		}
	}
	if i := strings.Index(text, customMark); i >= 0 {
		s.CustomCSS = strings.TrimSpace(text[i+len(customMark):])
	}
	return s
}

// Refresh rewrites the rules Pageroom has generated under root when it now
// writes them differently. The line with the choices, the custom CSS and
// anything outside Pageroom's block in custom.css stay as they are.
func Refresh(root string) error {
	return errors.Join(
		refreshFile(filepath.Join(root, filepath.FromSlash(stylesheet)), ""),
		refreshFile(filepath.Join(root, "assets", "css", "custom.css"), beginMarker),
	)
}

// refreshFile refreshes the rules that follow opening, or that start the file
// when opening is empty.
func refreshFile(path, opening string) error {
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	text := string(content)
	start := strings.Index(text, opening)
	if start < 0 {
		return nil
	}
	start += len(opening)
	if opening != "" {
		start = len(text) - len(strings.TrimLeft(text[start:], "\r\n"))
	}
	header, rest, _ := strings.Cut(text[start:], "\n")
	choices, isPageroom := strings.CutPrefix(header, tokensPfx)
	generated, _, marked := strings.Cut(rest, customMark)
	if !isPageroom || !marked || strings.Contains(generated, endMarker) {
		return nil
	}
	// Rules made from choices that can't be read would replace good ones.
	tokens := Tokens{Radius: -1}
	if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimRight(choices, "\r"), " */")), &tokens); err != nil {
		return err
	}
	if err := tokens.Validate(); err != nil {
		return err
	}
	css := tokens.CSS() + "\n"
	// Git may have checked the file out with Windows line endings.
	if strings.ReplaceAll(generated, "\r\n", "\n") == css {
		return nil
	}
	from := start + len(header) + 1
	return fsutil.WriteFileAtomic(path, []byte(text[:from]+css+text[from+len(generated):]), 0o644)
}

func extractBlock(b []byte) []byte {
	s := string(b)
	i := strings.Index(s, beginMarker)
	j := strings.Index(s, endMarker)
	if i < 0 || j < i {
		return nil
	}
	return []byte(s[i+len(beginMarker) : j])
}

func (e *Engine) path(rel string) string { return filepath.Join(e.Root, filepath.FromSlash(rel)) }

func (e *Engine) render(s Style) string {
	tok, _ := json.Marshal(s.Tokens)
	var b strings.Builder
	b.WriteString(tokensPfx + string(tok) + " */\n")
	b.WriteString(s.Tokens.CSS())
	b.WriteString("\n" + customMark + "\n")
	b.WriteString(strings.TrimSpace(s.CustomCSS) + "\n")
	return b.String()
}

// Save writes the stylesheet and makes sure the theme loads it. It returns
// the hook that was used.
func (e *Engine) Save(s Style) (Hook, error) {
	if err := s.Tokens.Validate(); err != nil {
		return Hook{}, err
	}
	if strings.Contains(s.CustomCSS, "</style") || strings.Contains(strings.ToLower(s.CustomCSS), "<script") {
		return Hook{}, errors.New("custom CSS can't contain HTML tags")
	}
	css := e.render(s)
	hook := e.DetectHook()
	switch hook.Kind {
	case "custom-css":
		// The theme already loads custom.css: put our block inside it,
		// leaving anything else the developer wrote there alone.
		existing, _ := os.ReadFile(e.path(hook.Target))
		return hook, fsutil.WriteFileAtomic(e.path(hook.Target), replaceBlock(existing, css), 0o644)
	case "partial":
		if err := fsutil.WriteFileAtomic(e.path(stylesheet), []byte(css), 0o644); err != nil {
			return hook, err
		}
		return hook, e.ensureSnippet(hook.Target)
	default:
		// Still save the file so nothing is lost. It starts working as
		// soon as the theme includes it.
		return hook, fsutil.WriteFileAtomic(e.path(stylesheet), []byte(css), 0o644)
	}
}

func replaceBlock(existing []byte, css string) []byte {
	block := beginMarker + "\n" + css + endMarker + "\n"
	s := string(existing)
	i := strings.Index(s, beginMarker)
	j := strings.Index(s, endMarker)
	if i >= 0 && j > i {
		end := j + len(endMarker)
		if end < len(s) && s[end] == '\n' {
			end++
		}
		return []byte(s[:i] + block + s[end:])
	}
	if s != "" && !strings.HasSuffix(s, "\n") {
		s += "\n"
	}
	return []byte(s + block)
}

// ensureSnippet adds our <link> to the site's override of the theme's head
// partial. Content the theme had in that partial is copied first.
func (e *Engine) ensureSnippet(target string) error {
	full := e.path(target)
	existing, err := os.ReadFile(full)
	if err != nil && e.Theme != "" {
		themeFile := filepath.Join(e.Root, "themes", e.Theme, filepath.FromSlash(target))
		existing, _ = os.ReadFile(themeFile)
	}
	if bytes.Contains(existing, []byte(`resources.Get "css/pageroom.css"`)) {
		return nil
	}
	out := append(existing, []byte("\n"+linkSnippet+"\n")...)
	if len(existing) == 0 {
		out = []byte(linkSnippet + "\n")
	}
	return fsutil.WriteFileAtomic(full, out, 0o644)
}
