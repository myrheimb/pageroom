package wordpress

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"image"
	"image/jpeg"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/myrheimb/pageroom/internal/appearance"
	"github.com/myrheimb/pageroom/internal/site"
	"github.com/myrheimb/pageroom/internal/starter"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata/golden")

type fakeFetcher struct{ got []string }

func (f *fakeFetcher) Get(_ context.Context, u string) ([]byte, error) {
	f.got = append(f.got, u)
	if strings.HasSuffix(u, "/menu.pdf") || strings.HasSuffix(u, "/oven.mp3") {
		return []byte("file"), nil
	}
	if !strings.HasSuffix(u, "/loaf.jpg") && !strings.HasSuffix(u, "/cropped-icon.png") {
		return nil, errors.New("404")
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil)
	return b.Bytes(), nil
}

func load(t *testing.T) *Export {
	f, err := os.Open("testdata/export.xml")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	e, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestSummarize(t *testing.T) {
	s := load(t).Summarize()
	if s.Title != "Hannah's Bakery" || s.Posts != 5 || s.Pages != 2 || s.Drafts != 1 || s.Images != 3 || s.MenuItems != 3 || s.Comments != 1 ||
		!slices.Equal(s.Skipped, []SkippedKind{{Type: "product", Count: 1}}) {
		t.Fatalf("%+v", s)
	}
}

func TestImport(t *testing.T) {
	// A draft has only a local date, which the importer reads in the machine's time zone.
	local := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = local })

	root := filepath.Join(t.TempDir(), "site")
	if err := starter.CreateEmpty(root, "Hannah's Bakery", "0.168.0"); err != nil {
		t.Fatal(err)
	}
	s, err := site.Open(root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ff := &fakeFetcher{}
	rep, err := Import(context.Background(), load(t), Options{Site: s, DownloadImages: true, NewSite: true, Fetch: ff})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Posts != 5 || rep.Pages != 2 || rep.Drafts != 1 || rep.MenuItems != 3 || rep.Files != 2 {
		t.Fatalf("report %+v", rep)
	}
	if rep.Icon == nil || len(rep.FailedImages) != 0 {
		t.Errorf("the newest Site Icon wasn't downloaded: %v", rep.FailedImages)
	}
	for _, u := range ff.got {
		if strings.Contains(u, "evil.internal") {
			t.Fatal("downloaded from a host that isn't the WordPress site")
		}
	}

	post, err := os.ReadFile(filepath.Join(root, "content/posts/our-new-sourdough/index.md"))
	if err != nil {
		t.Fatal(err)
	}
	p := string(post)
	for _, want := range []string{
		"title = 'Our new sourdough'", "date = 2024-03-02T09:30:00Z", "categories = ['Bread', 'Coffee & cake']", "tags = ['sourdough']",
		"aliases = ['/2024/03/02/our-new-sourdough/']", "description = \"The loaf we're proudest of.\"", "author = 'Hannah Baker'",
		"image = 'loaf.jpg'", "We spent **months** perfecting", "[story](/about/)", "![A sourdough loaf](loaf.jpg)",
		`{{< pr-video id="dQw4w9WgXcQ" >}}`, "_Fresh from the oven_", "- Flour", "{{< contact-form >}}", "https://evil.internal/x.jpg",
	} {
		if !strings.Contains(p, want) {
			t.Errorf("post missing %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "wp:paragraph") || strings.Contains(p, "draft") {
		t.Errorf("leftover WordPress markup or wrong draft flag:\n%s", p)
	}
	if _, err := os.Stat(filepath.Join(root, "content/posts/our-new-sourdough/loaf.jpg")); err != nil {
		t.Error("image not downloaded into the post's folder")
	}
	if len(rep.Warnings) != 5 {
		t.Errorf("warnings %+v", rep.Warnings)
	}
	for _, want := range []Warning{
		{Key: "homePageFetch", Detail: "hannahsbakery.example"},
		{Key: "contactFormFields", Page: "Our new sourdough", Detail: "your-phone"},
		{Key: "embed", Page: "Baking day", Detail: "forms.example.com"},
		{Key: "cover", Page: "Baking day"},
		{Key: "contactFormFields", Page: "About", Detail: "your-phone"},
	} {
		if !slices.Contains(rep.Warnings, want) {
			t.Errorf("missing %+v in %+v", want, rep.Warnings)
		}
	}
	if !slices.Equal(rep.ContactForms, []string{"Our new sourdough", "About"}) || rep.ContactEmail != "hannah@hannahsbakery.example" {
		t.Errorf("contact forms %v, email %q", rep.ContactForms, rep.ContactEmail)
	}
	if _, err := os.Stat(filepath.Join(root, "layouts/shortcodes/contact-form.html")); err != nil {
		t.Error("the contact form shortcode wasn't added")
	}

	classic, _ := os.ReadFile(filepath.Join(root, "content/posts/classic-post/index.md"))
	c := string(classic)
	for _, want := range []string{"draft = true", "First paragraph with a line", "<!--more-->", "Second paragraph.", "Our loaf", "](loaf.jpg)"} {
		if !strings.Contains(c, want) {
			t.Errorf("classic post missing %q:\n%s", want, c)
		}
	}

	baking, _ := os.ReadFile(filepath.Join(root, "content/posts/baking-day/index.md"))
	bakingPage := string(baking)
	for _, want := range []string{
		"Rye[^1] is in the oven.", "\n<!--more-->\n", "[menu](menu.pdf)", `{{< audio src="oven.mp3" >}}`,
		`{{< pr-video src="https://hannahsbakery.example/wp-content/uploads/2024/04/knead.mp4" >}}`,
		`{{< google-map src="https://www.google.com/maps/embed?pb=!1m18!1m12" title="Hannah's Bakery on the map" >}}`,
		`{{< pr-video id="dQw4w9WgXcQ" >}}`, `{{< pr-video vimeo="76979871" >}}`, "{{< gist hannah 0123abcd >}}", "[^1]: Mostly _whole_ rye.",
	} {
		if !strings.Contains(bakingPage, want) {
			t.Errorf("baking day missing %q:\n%s", want, bakingPage)
		}
	}
	if strings.Contains(bakingPage, "forms.example.com") || strings.Contains(bakingPage, "abc-123") || strings.Contains(bakingPage, "tracking") {
		t.Errorf("leftover embed or footnote link:\n%s", bakingPage)
	}
	for _, name := range []string{"content/posts/baking-day/menu.pdf", "content/posts/baking-day/oven.mp3", "layouts/shortcodes/audio.html",
		"layouts/shortcodes/gist.html", "layouts/shortcodes/google-map.html", "layouts/shortcodes/pr-video.html"} {
		if _, err := os.Stat(filepath.Join(root, name)); err != nil {
			t.Errorf("%s wasn't written", name)
		}
	}
	if !slices.Equal(rep.FailedFiles, []string{"https://hannahsbakery.example/wp-content/uploads/2024/04/knead.mp4"}) {
		t.Errorf("failed files %v", rep.FailedFiles)
	}

	checkGolden(t, root)

	// A page with children becomes a section. Its child nests under it.
	about, err := os.ReadFile(filepath.Join(root, "content/about/_index.md"))
	if err != nil {
		t.Error("parent page should be content/about/_index.md")
	}
	if aboutPage := string(about); !strings.Contains(aboutPage, "Open daily from 7.") || strings.Count(aboutPage, "Closed on Mondays.") != 1 ||
		!strings.Contains(aboutPage, "{{< contact-form >}}") || strings.Contains(aboutPage, "wp:block") {
		t.Errorf("reusable blocks not put in once each:\n%s", aboutPage)
	}
	if _, err := os.Stat(filepath.Join(root, "content/about/team/index.md")); err != nil {
		t.Error("child page should be content/about/team/index.md")
	}

	_ = s.Reload()
	menus, _ := s.Menus()
	var main *site.Menu
	for i := range menus {
		if menus[i].Name == "main" {
			main = &menus[i]
		}
	}
	if main == nil || len(main.Items) != 3 || main.Items[0].PageRef != "/about" || main.Items[1].URL != "https://instagram.com/hannahsbakery" ||
		main.Items[2].PageRef != "/categories/Coffee & cake" || main.Items[2].Name != "Coffee & cake" {
		t.Fatalf("menu %+v", main)
	}

	// The imported site must build with Hugo (when Hugo is installed).
	if bin, err := exec.LookPath("hugo"); err == nil {
		out, err := exec.Command(bin, "--source", root, "--renderToMemory", "--noBuildLock", "--quiet").CombinedOutput()
		if err != nil {
			t.Fatalf("imported site doesn't build: %v\n%s", err, out)
		}
	}

	// Importing twice never overwrites. Without downloads, images keep
	// pointing at the old site.
	rep, err = Import(context.Background(), load(t), Options{Site: s, DownloadImages: false, Fetch: ff})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Icon != nil {
		t.Error("downloaded the Site Icon with downloads off")
	}
	again, _ := os.ReadFile(filepath.Join(root, "content/posts/our-new-sourdough-2/index.md"))
	if !strings.Contains(string(again), "](https://hannahsbakery.example/wp-content/uploads/2024/03/loaf-1024x683.jpg)") || !strings.Contains(string(again), "[story](/about-2/)") {
		t.Errorf("undownloaded image or page link wrong:\n%s", again)
	}
	if _, err := os.Stat(filepath.Join(root, "content/posts/our-new-sourdough-2/index.md")); err != nil {
		t.Error("second import should go to a new folder")
	}
}

func TestCustomCSSComments(t *testing.T) {
	got := customCSSComments(load(t))
	for _, want := range []string{
		"/* Additional CSS from the WordPress theme twentytwentyfour, switched off:",
		".hero { color: red; } /* old note * / .cta { margin: 0; }",
		"/* Additional CSS from the WordPress theme oceanwp, switched off:",
		".menu { display: none; }",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in\n%s", want, got)
		}
	}
	if strings.Count(got, "*/") != 2 {
		t.Errorf("an old */ ended a comment early:\n%s", got)
	}
	if got := customCSSComments(&Export{}); got != "" {
		t.Errorf("no custom_css should give nothing, got %q", got)
	}
	if got := commentSafe("</style><SCRIPT>"); strings.Contains(strings.ToLower(got), "</style") || strings.Contains(strings.ToLower(got), "<script") {
		t.Errorf("HTML tags survive: %q", got)
	}
}

func TestParseRejectsNonWXR(t *testing.T) {
	if _, err := Parse(strings.NewReader("<html><body>nope</body></html>")); err == nil {
		t.Fatal("accepted HTML")
	}
}

func TestStylesRadius(t *testing.T) {
	page := func(radius string) []byte {
		return []byte(`<html><head><style id='global-styles-inline-css'>:root{--wp--preset--color--accent: #345C00;}` +
			`.wp-element-button{background-color: var(--wp--preset--color--accent);border-radius:` + radius + `}</style></head></html>`)
	}
	for radius, want := range map[string]int{"0": 0, "6px": 6, "40px": appearance.MaxRadius, "9999px": -1} {
		got := stylesOf(page(radius))
		if got == nil || got.Radius != want {
			t.Errorf("radius %s: got %+v, want %d", radius, got, want)
		}
	}
}

func TestStyles(t *testing.T) {
	page := func(css string) []byte {
		return []byte(`<html><head><style id='global-styles-inline-css'>` + css + `</style></head></html>`)
	}
	presets := `:root{--wp--preset--color--base: #F9F9F9;--wp--preset--color--contrast: #111111;--wp--preset--color--accent: #345C00;` +
		`--wp--preset--font-family--body: "Inter", sans-serif;--wp--preset--font-family--heading: "Source Serif Pro", serif;}` +
		`:root { --wp--style--global--content-size: 620px;--wp--style--global--wide-size: 1280px; }`
	body := `body{background-color: var(--wp--preset--color--base);color: var(--wp--preset--color--contrast);font-family: var(--wp--preset--font-family--body);}` +
		`h1, h2, h3, h4, h5, h6{color: var(--wp--preset--color--contrast);font-family: var(--wp--preset--font-family--heading);}`
	want := appearance.Tokens{Primary: "#345c00", Background: "#f9f9f9", Text: "#111111", Heading: "#111111", BodyFont: "system", HeadingFont: "transitional", ContentWidth: 620, Radius: -1}
	tests := []struct {
		name string
		page []byte
		want *appearance.Tokens
	}{
		{"block theme", page(presets + body + `a:where(:not(.wp-element-button)){color: var(--wp--preset--color--accent);}`), &want},
		{"links follow the text, buttons carry the accent", page(presets + body + `a:where(:not(.wp-element-button)){color: currentColor;}` +
			`:root :where(.wp-element-button, .wp-block-button__link){background-color: var(--wp--preset--color--accent);}`), &want},
		{"WordPress before 6.6", page(presets + body + `.wp-element-button, .wp-block-button__link{background-color: var(--wp--preset--color--accent);}`), &want},
		{"classic theme", []byte(`<html><head><link rel="stylesheet" href="style.css"></head></html>`), nil},
		{"global styles without a design", page(`:root{--wp--preset--color--black: #000000;}body .is-layout-flex{display: flex;}`), nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := stylesOf(test.page)
			if (got == nil) != (test.want == nil) || got != nil && !reflect.DeepEqual(*got, *test.want) {
				t.Fatalf("got %+v, want %+v", got, test.want)
			}
		})
	}
}

func TestStylesOfRealThemes(t *testing.T) {
	tests := []struct {
		theme string
		want  appearance.Tokens
	}{
		{"twentytwentyfive", appearance.Tokens{Primary: "#111111", Background: "#ffffff", Text: "#111111", BodyFont: "system", ContentWidth: 645, Radius: -1}},
		{"astra", appearance.Tokens{Primary: "#060097", Background: "#f9f6fe", Text: "#67768e", Heading: "#1e293b", BodyFont: "system", HeadingFont: "system", FontSize: 18, ContentWidth: 1200, Radius: 4}},
		{"generatepress", appearance.Tokens{Primary: "#1e73be", Background: "#f7f8f9", Text: "#222222", BodyFont: "system", FontSize: 17, Radius: -1}},
		{"oceanwp", appearance.Tokens{Primary: "#13aff0", Background: "#ffffff", Text: "#4a4a4a", Heading: "#333333", BodyFont: "system", FontSize: 14, Radius: -1}},
		{"kadence", appearance.Tokens{Primary: "#2b6cb0", Background: "#f7fafc", Text: "#2d3748", Heading: "#1a202c", BodyFont: "system", FontSize: 17, Radius: 3}},
	}
	for _, test := range tests {
		t.Run(test.theme, func(t *testing.T) {
			page, err := os.ReadFile(filepath.Join("testdata", "themes", test.theme+".html"))
			if err != nil {
				t.Fatal(err)
			}

			var sheets [][]byte
			if sheet, err := os.ReadFile(filepath.Join("testdata", "themes", test.theme+"-style.css")); err == nil {
				sheets = append(sheets, sheet)
			}

			got := stylesOf(page, sheets...)
			if got == nil || !reflect.DeepEqual(*got, test.want) {
				t.Fatalf("got %+v, want %+v", got, test.want)
			}
		})
	}
}

type homepageFetcher struct{ files map[string]string }

func (f homepageFetcher) Get(_ context.Context, rawURL string) ([]byte, error) {
	body, ok := f.files[rawURL]
	if !ok {
		return nil, errors.New("404")
	}
	return []byte(body), nil
}

func TestImportReadsLinkedStylesheets(t *testing.T) {
	oceanwp, err := os.ReadFile(filepath.Join("testdata", "themes", "oceanwp.html"))
	if err != nil {
		t.Fatal(err)
	}
	stylesheet, err := os.ReadFile(filepath.Join("testdata", "themes", "oceanwp-style.css"))
	if err != nil {
		t.Fatal(err)
	}
	styleUrl := "https://wp-themes.com/wp-content/themes/oceanwp/assets/css/style.min.css?ver=4.2.8"
	fontUrl := "https://wp-themes.com/wp-content/themes/oceanwp/assets/fonts/fontawesome/css/all.min.css?ver=6.7.2"
	homepage := string(oceanwp)

	tests := []struct {
		name     string
		homepage string
		files    map[string]string
		want     appearance.Tokens
	}{
		{"downloaded", homepage, map[string]string{styleUrl: string(stylesheet), fontUrl: "body{color:#ff0000}"},
			appearance.Tokens{Primary: "#13aff0", Background: "#ffffff", Text: "#4a4a4a", Heading: "#333333", BodyFont: "system", FontSize: 14, Radius: -1}},
		{"failed download keeps the inline results", homepage + "<style>body{color:#123456}</style>", map[string]string{},
			appearance.Tokens{Text: "#123456", FontSize: 14, Radius: -1}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "site")
			if err := starter.CreateEmpty(root, "Ocean", "0.168.0"); err != nil {
				t.Fatal(err)
			}
			s, err := site.Open(root, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			test.files["https://wp-themes.com/"] = test.homepage
			export := &Export{Title: "Ocean", Link: "https://wp-themes.com/"}

			rep, err := Import(context.Background(), export, Options{Site: s, DownloadImages: true, Fetch: homepageFetcher{test.files}})
			if err != nil {
				t.Fatal(err)
			}
			if rep.Style == nil || !reflect.DeepEqual(*rep.Style, test.want) {
				t.Fatalf("got %+v, want %+v", rep.Style, test.want)
			}
		})
	}
}

func TestImportPicksTheThemeFromTheHomePage(t *testing.T) {
	root := filepath.Join(t.TempDir(), "site")
	if err := starter.CreateEmpty(root, "Bakery", "0.168.0"); err != nil {
		t.Fatal(err)
	}
	s, err := site.Open(root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"https://bakery.example/": `<html><body><div class="wp-block-cover"></div></body></html>`}
	export := &Export{Title: "Bakery", Link: "https://bakery.example/"}

	rep, err := Import(context.Background(), export, Options{Site: s, DownloadImages: true, Fetch: homepageFetcher{files}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Theme != "pageroom-studio" {
		t.Fatalf("got theme %q, want pageroom-studio", rep.Theme)
	}
}

func newBakerySite(t *testing.T) (*site.Site, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "site")
	if err := starter.CreateEmpty(root, "Bakery", "0.168.0"); err != nil {
		t.Fatal(err)
	}
	s, err := site.Open(root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s, root
}

func TestImportWritesTheHomePage(t *testing.T) {
	staticFront := map[string]string{"https://hannahsbakery.example": `<html><body class="page-template page-id-20 logged-out"></body></html>`}
	postsFront := map[string]string{"https://hannahsbakery.example": `<html><body class="home blog"></body></html>`}
	tests := []struct {
		name         string
		files        map[string]string
		newSite      bool
		wantHome     string
		wantMissing  string
		wantMenuPage string
	}{
		{"static front page", staticFront, true, "Open daily from 7.", "content/about/_index.md", "/"},
		{"posts front page", postsFront, true, "Fresh bread daily", "", "/about"},
		{"no fetch", nil, true, "Fresh bread daily", "", "/about"},
		{"existing site", staticFront, false, "Welcome to your new website", "", "/about"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s, root := newBakerySite(t)

			_, err := Import(context.Background(), load(t), Options{Site: s, DownloadImages: test.files != nil, NewSite: test.newSite, Fetch: homepageFetcher{test.files}})
			if err != nil {
				t.Fatal(err)
			}

			home, err := os.ReadFile(filepath.Join(root, "content", "_index.md"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(home), test.wantHome) || (test.newSite && strings.Contains(string(home), "Welcome to your new website")) {
				t.Errorf("home page:\n%s", home)
			}
			if test.wantMissing != "" {
				if _, err := os.Stat(filepath.Join(root, test.wantMissing)); err == nil {
					t.Errorf("%s was written, the page is the home page", test.wantMissing)
				}
			}
			_ = s.Reload()
			menus, _ := s.Menus()
			if len(menus) == 0 || menus[0].Items[0].PageRef != test.wantMenuPage {
				t.Errorf("menu %+v, want first entry %q", menus, test.wantMenuPage)
			}
		})
	}
}

func TestImportCopiesSiteFonts(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("testdata", "themes", "twentytwentyfive.html"))
	if err != nil {
		t.Fatal(err)
	}
	fontUrl := "https://wp-themes.com/wp-content/themes/twentytwentyfive/assets/fonts/manrope/Manrope-VariableFont_wght.woff2"
	fontPath := "fonts/manrope-variablefont-wght.woff2"

	tests := []struct {
		name  string
		files map[string]string
		want  appearance.Tokens
	}{
		{"downloaded", map[string]string{fontUrl: "woff2 data"}, appearance.Tokens{
			Primary: "#111111", Background: "#ffffff", Text: "#111111", BodyFont: "Manrope", HeadingFont: "Manrope", ContentWidth: 645, Radius: -1,
			Fonts: []appearance.SiteFont{{Family: "Manrope", Fallback: "system", Files: []appearance.FontFile{{Path: fontPath, Weight: "200 800", Style: "normal"}}}},
		}},
		{"failed download keeps the built-in stack", map[string]string{}, appearance.Tokens{
			Primary: "#111111", Background: "#ffffff", Text: "#111111", BodyFont: "system", ContentWidth: 645, Radius: -1,
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "site")
			if err := starter.CreateEmpty(root, "Fonts", "0.168.0"); err != nil {
				t.Fatal(err)
			}
			s, err := site.Open(root, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			test.files["https://wp-themes.com/"] = string(page)

			rep, err := Import(context.Background(), &Export{Title: "Fonts", Link: "https://wp-themes.com/"}, Options{Site: s, DownloadImages: true, Fetch: homepageFetcher{test.files}})
			if err != nil {
				t.Fatal(err)
			}
			if rep.Style == nil || !reflect.DeepEqual(*rep.Style, test.want) {
				t.Fatalf("got %+v, want %+v", rep.Style, test.want)
			}

			data, err := os.ReadFile(filepath.Join(root, "static", fontPath))
			if len(test.want.Fonts) > 0 && (err != nil || string(data) != "woff2 data") {
				t.Fatalf("font file: %q, %v", data, err)
			}
			if len(test.want.Fonts) == 0 && err == nil {
				t.Fatal("wrote a font file that wasn't downloaded")
			}
		})
	}
}

func TestImportCopiesGoogleFonts(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("testdata", "themes", "astra.html"))
	if err != nil {
		t.Fatal(err)
	}
	googleUrl := "https://fonts.googleapis.com/css?family=Inter%3A400%7CPlus+Jakarta+Sans%3A600&display=fallback"
	googleCss := `/* latin */
@font-face {
  font-family: 'Inter';
  font-style: normal;
  font-weight: 400;
  src: url(https://fonts.gstatic.com/s/inter/v13/inter-latin.woff2) format('woff2');
  unicode-range: U+0000-00FF, U+0131;
}
@font-face {
  font-family: 'Plus Jakarta Sans';
  font-style: normal;
  font-weight: 600;
  src: url(https://fonts.gstatic.com/s/plusjakartasans/v8/jakarta-latin.woff2) format('woff2');
}`
	adobePage := strings.Replace(string(page), "<head>", `<head><link rel="stylesheet" href="https://use.typekit.net/abc1234.css">`, 1)
	adobeCss := `@font-face{font-family:"Inter";src:url("https://use.typekit.net/af/inter.woff2") format("woff2");font-weight:400}`

	tests := []struct {
		name  string
		page  string
		files map[string]string
		want  appearance.Tokens
	}{
		{"downloaded", string(page), map[string]string{
			googleUrl: googleCss,
			"https://fonts.gstatic.com/s/inter/v13/inter-latin.woff2":            "inter data",
			"https://fonts.gstatic.com/s/plusjakartasans/v8/jakarta-latin.woff2": "jakarta data",
		}, appearance.Tokens{
			Primary: "#060097", Background: "#f9f6fe", Text: "#67768e", Heading: "#1e293b", BodyFont: "Inter", HeadingFont: "Plus Jakarta Sans", FontSize: 18, ContentWidth: 1200, Radius: 4,
			Fonts: []appearance.SiteFont{
				{Family: "Inter", Fallback: "system", Files: []appearance.FontFile{{Path: "fonts/inter-latin.woff2", Weight: "400", Style: "normal", UnicodeRange: "U+0000-00FF, U+0131"}}},
				{Family: "Plus Jakarta Sans", Fallback: "system", Files: []appearance.FontFile{{Path: "fonts/jakarta-latin.woff2", Weight: "600", Style: "normal"}}},
			},
		}},
		{"other font services keep the built-in stack", adobePage, map[string]string{
			"https://use.typekit.net/abc1234.css":    adobeCss,
			"https://use.typekit.net/af/inter.woff2": "adobe data",
		}, appearance.Tokens{
			Primary: "#060097", Background: "#f9f6fe", Text: "#67768e", Heading: "#1e293b", BodyFont: "system", HeadingFont: "system", FontSize: 18, ContentWidth: 1200, Radius: 4,
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "site")
			if err := starter.CreateEmpty(root, "Fonts", "0.168.0"); err != nil {
				t.Fatal(err)
			}
			s, err := site.Open(root, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			test.files["https://wp-themes.com/"] = test.page

			rep, err := Import(context.Background(), &Export{Title: "Fonts", Link: "https://wp-themes.com/"}, Options{Site: s, DownloadImages: true, Fetch: homepageFetcher{test.files}})
			if err != nil {
				t.Fatal(err)
			}
			if rep.Style == nil || !reflect.DeepEqual(*rep.Style, test.want) {
				t.Fatalf("got %+v, want %+v", rep.Style, test.want)
			}
			for _, font := range test.want.Fonts {
				if _, err := os.Stat(filepath.Join(root, "static", font.Files[0].Path)); err != nil {
					t.Fatal(err)
				}
			}
			if entries, _ := os.ReadDir(filepath.Join(root, "static", "fonts")); len(test.want.Fonts) == 0 && len(entries) > 0 {
				t.Fatal("copied a font from a service that forbids it")
			}
		})
	}
}

func TestImportLogo(t *testing.T) {
	var logo bytes.Buffer
	_ = jpeg.Encode(&logo, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil)
	customLogoPage := `<a class="custom-logo-link"><img width="8" class="custom-logo" src="https://example.com/wp-content/uploads/logo-150x150.jpg"></a>`
	blockLogoPage := `<div class="wp-block-site-logo"><a><img src="/wp-content/uploads/logo.jpg"></a></div>`
	elsewhere := `<img class="custom-logo" src="https://cdn.other.com/logo.jpg">`

	tests := []struct {
		name     string
		homepage string
		existing string
		want     string
	}{
		{"custom logo", customLogoPage, "", "/logo.jpg"},
		{"site logo block", blockLogoPage, "", "/logo.jpg"},
		{"existing logo is left alone", customLogoPage, "/mine.png", "/mine.png"},
		{"logo from another host is skipped", elsewhere, "", ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "site")
			if err := starter.CreateEmpty(root, "Logo", "0.168.0"); err != nil {
				t.Fatal(err)
			}
			s, err := site.Open(root, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if test.existing != "" {
				if err := s.SetLogo(test.existing); err != nil {
					t.Fatal(err)
				}
			}
			fetcher := homepageFetcher{map[string]string{
				"https://example.com/":                                    test.homepage,
				"https://example.com/wp-content/uploads/logo.jpg":         logo.String(),
				"https://example.com/wp-content/uploads/logo-150x150.jpg": logo.String(),
			}}

			_, err = Import(context.Background(), &Export{Title: "Logo", Link: "https://example.com/"}, Options{Site: s, DownloadImages: true, Fetch: fetcher})
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Reload(); err != nil {
				t.Fatal(err)
			}
			if got := s.Logo(); got != test.want {
				t.Fatalf("params.logo is %q, want %q", got, test.want)
			}
			if test.want == "/logo.jpg" {
				if _, err := os.Stat(filepath.Join(root, "static", "logo.jpg")); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// stylesOf reads the colors, fonts and content width from the inline styles
// of a homepage and from its linked stylesheets. WordPress's global styles
// go first, being the core defaults and the block theme's design, then the
// stylesheets, then the inline blocks, so that a classic theme's own rules
// win. It returns nil when the page has no design to read.
func stylesOf(page []byte, stylesheets ...[]byte) *appearance.Tokens {
	tokens, _ := readStyles(page, stylesheets...)
	return tokens
}

// checkGolden compares every imported Markdown file under content/ with
// testdata/golden, leaving out the posts index the starter site has. The flattened path names the golden file.
func checkGolden(t *testing.T, root string) {
	t.Helper()
	content := filepath.Join(root, "content")
	var found []string
	err := filepath.WalkDir(content, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(path) != ".md" {
			return err
		}
		rel, err := filepath.Rel(content, path)
		if err != nil {
			return err
		}
		if rel == filepath.Join("posts", "_index.md") {
			return nil
		}
		name := strings.ReplaceAll(filepath.ToSlash(rel), "/", "__")
		found = append(found, name)
		got, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		golden := filepath.Join("testdata", "golden", name)
		if *update {
			if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
				return err
			}
			return os.WriteFile(golden, got, 0o644)
		}
		want, err := os.ReadFile(golden)
		if err != nil {
			t.Errorf("%s: no golden file, run with -update: %v", rel, err)
		} else if !bytes.Equal(got, want) {
			t.Errorf("%s differs from %s, run with -update to accept:\n%s", rel, golden, got)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if entries, err := os.ReadDir(filepath.Join("testdata", "golden")); err == nil {
		for _, entry := range entries {
			if !slices.Contains(found, entry.Name()) && !*update {
				t.Errorf("golden file %s has no imported page", entry.Name())
			}
		}
	}
}

func TestPickTheme(t *testing.T) {
	cover := []byte(`<div class="wp-block-cover alignfull"></div>`)
	plain := []byte(`<div class="wp-block-cover__inner-container"></div>`)
	tests := []struct {
		name  string
		page  []byte
		style *appearance.Tokens
		want  string
	}{
		{"cover on the home page", cover, &appearance.Tokens{BodyFont: "transitional", ContentWidth: 620, Radius: 24}, "pageroom-studio"},
		{"cover without a style", cover, nil, "pageroom-studio"},
		{"serif body in a narrow column", plain, &appearance.Tokens{BodyFont: "transitional", ContentWidth: 620, Radius: 24}, "pageroom-paper"},
		{"serif heading in a narrow column", plain, &appearance.Tokens{BodyFont: "system", HeadingFont: "transitional", ContentWidth: 720, Radius: -1}, "pageroom-paper"},
		{"serif in a wide column", plain, &appearance.Tokens{BodyFont: "transitional", ContentWidth: 1100, Radius: -1}, "pageroom-tinted"},
		{"serif without a width", plain, &appearance.Tokens{BodyFont: "transitional", Radius: -1}, "pageroom-tinted"},
		{"narrow column in sans", plain, &appearance.Tokens{BodyFont: "system", ContentWidth: 620, Radius: -1}, "pageroom-tinted"},
		{"large button radius", plain, &appearance.Tokens{BodyFont: "system", ContentWidth: 1100, Radius: 16}, "pageroom-soft"},
		{"small button radius", plain, &appearance.Tokens{Radius: 6}, "pageroom-tinted"},
		{"no style", plain, nil, "pageroom-tinted"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := pickTheme(test.page, test.style); got != test.want {
				t.Fatalf("got %s, want %s", got, test.want)
			}
		})
	}
}

const (
	madeUpHeaderPage  = `<html><head><style id="skin-inline-css">.header{background-image:url(https://example.com/wp-content/uploads/beach.jpg)}</style></head><body><header id="header" class="header cf"><div class="tagline">Life</div><h1 class="logo"><a href="/"><span>Dog &amp; Max</span></a></h1></header></body></html>`
	madeUpThemePage   = `<html><head><style>#masthead{color:red}.site-header{background:#fff url('/wp-content/uploads/beach.jpg') no-repeat}</style></head><body><header class="site-header"><h1>Beach house</h1></header></body></html>`
	logoOnlyPage      = `<html><head><style>.header{color:red}</style></head><body><header class="header"><h1><img class="custom-logo" src="https://example.com/logo.png"></h1></header></body></html>`
	otherHostPhotoCss = `<html><head><style>.header{background-image:url(https://cdn.other.com/beach.jpg)}</style></head><body></body></html>`
)

func TestHeaderPhoto(t *testing.T) {
	base, _ := url.Parse("https://example.com/")
	tests := []struct {
		name    string
		page    string
		wantURL string
	}{
		{"Dog life Max markup", madeUpHeaderPage, "https://example.com/wp-content/uploads/beach.jpg"},
		{"theme with a header background", madeUpThemePage, "https://example.com/wp-content/uploads/beach.jpg"},
		{"no photo", `<html><body><header><h1>Plain</h1></header></body></html>`, ""},
		{"only a logo", logoOnlyPage, ""},
		{"photo on another host", otherHostPhotoCss, ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := HeaderPhoto([]byte(test.page), base); got != test.wantURL {
				t.Fatalf("got %q, want %q", got, test.wantURL)
			}
		})
	}
}

func TestHeaderPhotoOfSavedHomePage(t *testing.T) {
	page, err := os.ReadFile(filepath.Join("testdata", "home-doglifemax.html"))
	if err != nil {
		t.Skip("the saved Dog life Max home page is not in testdata")
	}
	base, _ := url.Parse("https://doglifemax.com/")

	got := HeaderPhoto(page, base)

	if got != "https://doglifemax.com/wp-content/uploads/2026/10/DSC00312-2.jpg" {
		t.Fatalf("got %q", got)
	}
}

func TestImportCarriesTheHeaderPhotoToTheHomePage(t *testing.T) {
	var photo bytes.Buffer
	_ = jpeg.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil)
	photoURL := "https://hannahsbakery.example/wp-content/uploads/beach.jpg"
	headerPage := func(body string) string {
		return `<html><head><style>.header{background-image:url(` + photoURL + `)}</style></head><body class="` + body + `"><header class="header"><h1>Hannah's</h1></header></body></html>`
	}
	tests := []struct {
		name      string
		page      string
		newSite   bool
		want      bool
		downloads bool
		broken    bool
	}{
		{"tagline home page", headerPage("home blog"), true, true, true, false},
		{"static front page", headerPage("page-id-20"), true, true, true, false},
		{"existing site", headerPage("home blog"), false, false, true, false},
		{"no photo", `<html><body class="home blog"></body></html>`, true, false, true, false},
		{"photo fails to download", headerPage("home blog"), true, false, true, true},
		{"image downloads off", headerPage("home blog"), true, false, false, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			s, root := newBakerySite(t)
			files := map[string]string{"https://hannahsbakery.example": test.page, photoURL: photo.String()}
			if test.broken {
				delete(files, photoURL)
			}
			fetcher := homepageFetcher{files}

			rep, err := Import(context.Background(), load(t), Options{Site: s, DownloadImages: test.downloads, NewSite: test.newSite, Fetch: fetcher})
			if err != nil {
				t.Fatal(err)
			}

			home, err := os.ReadFile(filepath.Join(root, "content", "_index.md"))
			if err != nil {
				t.Fatal(err)
			}
			_, statErr := os.Stat(filepath.Join(root, "content", "beach.jpg"))
			if got := statErr == nil; got != test.want {
				t.Errorf("photo downloaded %v, want %v", got, test.want)
			}
			if got := strings.Contains(string(home), "beach.jpg"); got != test.want {
				t.Errorf("front matter has the photo %v, want %v:\n%s", got, test.want, home)
			}
			if strings.Contains(string(home), "imageAlt") {
				t.Errorf("front matter has an imageAlt:\n%s", home)
			}
			if got := rep.Theme == "pageroom-studio"; got != test.want {
				t.Errorf("theme %q, studio is %v, want %v", rep.Theme, got, test.want)
			}
		})
	}
}

func TestReplaceOutsideCodeKeepsIndentedCode(t *testing.T) {
	md := "Text\n\n    https://example.com/a\n\n- item\n\n    https://example.com/b\n\nhttps://example.com/c\n"
	got := replaceOutsideCode(md, bareURLLine, func(string) string { return "X" })
	want := "Text\n\n    https://example.com/a\n\n- item\n\nX\n\nX\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func loadFile(t *testing.T, name string) *Export {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	e, err := Parse(f)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func importWarnings(t *testing.T, name string) []Warning {
	t.Helper()
	root := filepath.Join(t.TempDir(), "site")
	if err := starter.CreateEmpty(root, "Hannah's Bakery", "0.168.0"); err != nil {
		t.Fatal(err)
	}
	s, err := site.Open(root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Import(context.Background(), loadFile(t, name), Options{Site: s, NewSite: true, Fetch: &fakeFetcher{}})
	if err != nil {
		t.Fatal(err)
	}
	return rep.Warnings
}

func TestImportWarnsAboutSimplifiedContent(t *testing.T) {
	warnings := importWarnings(t, "export-block-theme.xml")
	for _, want := range []Warning{
		{Key: "gallery", Page: "Cinnamon bun season is here"},
		{Key: "pullquote", Page: "Meet our new pastry chef"},
		{Key: "cover", Page: "Home"},
		{Key: "cover", Page: "Coffee and cake Fridays"},
	} {
		if !slices.Contains(warnings, want) {
			t.Errorf("missing %+v in %+v", want, warnings)
		}
	}
	if len(warnings) != 4 {
		t.Errorf("warnings %+v", warnings)
	}
	for _, w := range warnings {
		if w.Key == "elementor" {
			t.Errorf("block theme export has no Elementor pages: %+v", w)
		}
	}
}

func TestImportWarnsAboutElementorPages(t *testing.T) {
	warnings := importWarnings(t, "export-elementor.xml")
	var pages []string
	for _, w := range warnings {
		if w.Key == "elementor" {
			pages = append(pages, w.Page)
		}
	}
	slices.Sort(pages)
	if !slices.Equal(pages, []string{"About", "Home", "Our bread"}) {
		t.Errorf("elementor warnings %v in %+v", pages, warnings)
	}
}

func TestSummarizeCountsElementorPages(t *testing.T) {
	if got := loadFile(t, "export-elementor.xml").Summarize().ElementorPages; got != 3 {
		t.Errorf("elementor pages %d, want 3", got)
	}
	if got := loadFile(t, "export-block-theme.xml").Summarize().ElementorPages; got != 0 {
		t.Errorf("elementor pages %d, want 0", got)
	}
}

func TestImportWarnsAboutPluginShortcodes(t *testing.T) {
	root := filepath.Join(t.TempDir(), "site")
	if err := starter.CreateEmpty(root, "Shop", "0.168.0"); err != nil {
		t.Fatal(err)
	}
	s, err := site.Open(root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &Export{Title: "Shop", Items: []Item{{ID: 1, Title: "Order", Type: "page", Status: "publish", Slug: "order", Content: "<p>[bakery-orders limit=3]</p><p>[bakery_orders]</p>"}}}
	rep, err := Import(context.Background(), e, Options{Site: s, Fetch: &fakeFetcher{}})
	if err != nil {
		t.Fatal(err)
	}
	want := []Warning{
		{Key: "pluginShortcode", Page: "Order", Detail: "bakery-orders"},
		{Key: "pluginShortcode", Page: "Order", Detail: "bakery_orders"},
	}
	if !slices.Equal(rep.Warnings, want) {
		t.Errorf("warnings %+v, want %+v", rep.Warnings, want)
	}
}

func TestImportBlockThemeMenu(t *testing.T) {
	root := filepath.Join(t.TempDir(), "site")
	if err := starter.CreateEmpty(root, "Hannah's Bakery", "0.168.0"); err != nil {
		t.Fatal(err)
	}
	s, err := site.Open(root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	rep, err := Import(context.Background(), loadFile(t, "export-block-theme.xml"), Options{Site: s, NewSite: true, Fetch: &fakeFetcher{}})
	if err != nil {
		t.Fatal(err)
	}
	if rep.MenuItems != 5 {
		t.Errorf("menu items %d, want 5", rep.MenuItems)
	}

	_ = s.Reload()
	menus, _ := s.Menus()
	var main *site.Menu
	for index := range menus {
		if menus[index].Name == "main" {
			main = &menus[index]
		}
	}
	if main == nil {
		t.Fatalf("menus %+v", menus)
	}
	type entry struct{ name, target, parent string }
	var got []entry
	for _, item := range main.Items {
		got = append(got, entry{item.Name, firstNonEmpty(item.PageRef, item.URL), item.Parent})
	}
	want := []entry{
		{"Journal", "/journal", ""},
		{"About", "/about", ""},
		{"Our team", "/about/team", "About"},
		{"Visit us", "/visit", ""},
		{"Instagram", "https://www.instagram.com/", ""},
	}
	if !slices.Equal(got, want) {
		t.Errorf("menu %+v, want %+v", got, want)
	}
}

func TestPageListBecomesOneEntryPerTopLevelPage(t *testing.T) {
	e := &Export{Items: []Item{
		{ID: 1, Type: "wp_navigation", Status: "publish", Content: "<!-- wp:page-list /-->"},
		{ID: 2, Type: "page", Status: "publish", Title: "Visit"},
		{ID: 3, Type: "page", Status: "publish", Title: "About", MenuOrder: -1},
		{ID: 4, Type: "page", Status: "publish", Title: "Team", Parent: 3},
		{ID: 5, Type: "page", Status: "draft", Title: "Secret"},
	}}
	var got []int
	for _, entry := range e.navigation() {
		got = append(got, entry.ObjectID)
	}
	if !slices.Equal(got, []int{3, 2}) {
		t.Errorf("page list entries %v, want [3 2]", got)
	}
}

func TestSummarizeCountsBlockThemeMenu(t *testing.T) {
	if got := loadFile(t, "export-block-theme.xml").Summarize().MenuItems; got != 5 {
		t.Errorf("menu items %d, want 5", got)
	}
}

func TestImportKeepsThePostsPage(t *testing.T) {
	files := map[string]string{
		"http://hannahsbakery.test":          `<html><body class="home page-template page-id-21"></body></html>`,
		"http://hannahsbakery.test/journal/": `<html><body class="page-template blog page-id-20"></body></html>`,
	}
	const removeIndex = "remove"
	tests := []struct {
		name      string
		section   string
		index     string
		downloads bool
		posts     bool
		aliases   []any
		teamFile  string
	}{
		{name: "home page fetched", section: "posts", downloads: true, posts: true, aliases: []any{"/journal/"}},
		{name: "section has no index file", section: "posts", index: removeIndex, downloads: true, posts: true, aliases: []any{"/journal/"}},
		{name: "downloads off", section: "posts", downloads: false, posts: false},
		{name: "existing TOML aliases kept", section: "posts", index: "+++\ntitle = 'Blog'\naliases = ['/blog/']\n+++\n", downloads: true, posts: true, aliases: []any{"/blog/", "/journal/"}},
		{name: "existing YAML aliases kept", section: "posts", index: "---\ntitle: Blog\naliases:\n  - /blog/\n---\n", downloads: true, posts: true, aliases: []any{"/blog/", "/journal/"}},
		{name: "existing single alias kept", section: "posts", index: "+++\ntitle = 'Blog'\naliases = '/blog/'\n+++\n", downloads: true, posts: true, aliases: []any{"/blog/", "/journal/"}},
		{name: "existing JSON aliases kept", section: "posts", index: "{\"title\": \"Blog\", \"aliases\": [\"/blog/\"]}\n", downloads: true, posts: true, aliases: []any{"/blog/", "/journal/"}},
		{name: "empty YAML aliases", section: "posts", index: "---\ntitle: Blog\naliases:\n---\n", downloads: true, posts: true, aliases: []any{"/journal/"}},
		{name: "old address already an alias", section: "posts", index: "+++\ntitle = 'Blog'\naliases = ['/journal/']\n+++\n", downloads: true, posts: true, aliases: []any{"/journal/"}},
		{name: "old address is the section's", section: "journal", index: "+++\ntitle = 'Blog'\n+++\n", downloads: true, posts: true},
		{name: "child of the posts page", section: "posts", downloads: true, posts: true, aliases: []any{"/journal/"}, teamFile: "content/team/index.md"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "site")
			if err := starter.CreateEmpty(root, "Hannah's Bakery", "0.168.0"); err != nil {
				t.Fatal(err)
			}
			index := filepath.Join(root, "content", test.section, "_index.md")
			switch test.index {
			case "":
			case removeIndex:
				if err := os.Remove(index); err != nil {
					t.Fatal(err)
				}
			default:
				if err := os.MkdirAll(filepath.Dir(index), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(index, []byte(test.index), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			s, err := site.Open(root, t.TempDir())
			if err != nil {
				t.Fatal(err)
			}

			export := loadFile(t, "export-block-theme.xml")
			if test.teamFile != "" {
				team := slices.IndexFunc(export.Items, func(item Item) bool { return item.Title == "Our team" })
				export.Items[team].Parent = 20
			}

			rep, err := Import(context.Background(), export, Options{Site: s, PostsSection: test.section, DownloadImages: test.downloads, NewSite: true, Fetch: homepageFetcher{files}})
			if err != nil {
				t.Fatal(err)
			}

			if test.teamFile != "" {
				if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(test.teamFile))); err != nil {
					t.Errorf("child of the posts page not at %s: %v", test.teamFile, err)
				}
			}

			_, journalErr := os.Stat(filepath.Join(root, "content", "journal", "index.md"))
			if got := journalErr == nil; got == test.posts {
				t.Errorf("content/journal/index.md exists %v, want %v", got, !test.posts)
			}
			if wantPages := map[bool]int{true: 5, false: 6}[test.posts]; rep.Pages != wantPages {
				t.Errorf("pages %d, want %d", rep.Pages, wantPages)
			}
			page, err := s.GetPage(path.Join("content", test.section, "_index.md"))
			if err != nil {
				t.Fatal(err)
			}
			if got, want := page.Fields["title"], map[bool]string{true: "Journal", false: "Blog"}[test.posts]; got != want {
				t.Errorf("posts list title %v, want %s", got, want)
			}
			gotAliases, hasAliases := page.Fields["aliases"]
			if test.aliases == nil && hasAliases {
				t.Errorf("posts list has aliases %#v, want no aliases key", gotAliases)
			}
			if test.aliases != nil && !reflect.DeepEqual(gotAliases, test.aliases) {
				t.Errorf("posts list aliases %#v, want %#v", gotAliases, test.aliases)
			}

			if err := s.Reload(); err != nil {
				t.Fatal(err)
			}
			menus, err := s.Menus()
			if err != nil {
				t.Fatal(err)
			}
			mainMenu := slices.IndexFunc(menus, func(menu site.Menu) bool { return menu.Name == "main" })
			if mainMenu < 0 {
				t.Fatalf("no main menu in %+v", menus)
			}
			want := map[bool]string{true: "/" + test.section, false: "/journal"}[test.posts]
			if got := menus[mainMenu].Items[0]; got.Name != "Journal" || got.PageRef != want {
				t.Errorf("first menu entry %+v, want Journal at %s", got, want)
			}
		})
	}
}

func TestImportMapsLatestPostsBlock(t *testing.T) {
	files := map[string]string{"http://hannahsbakery.test": `<html><body class="home page-template page-id-21"></body></html>`}
	root := filepath.Join(t.TempDir(), "site")
	if err := starter.CreateEmpty(root, "Hannah's Bakery", "0.168.0"); err != nil {
		t.Fatal(err)
	}
	s, err := site.Open(root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	_, err = Import(context.Background(), loadFile(t, "export-block-theme.xml"), Options{Site: s, DownloadImages: true, NewSite: true, Fetch: homepageFetcher{files}})
	if err != nil {
		t.Fatal(err)
	}

	home, err := os.ReadFile(filepath.Join(root, "content", "_index.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(home), "## From the journal\n\n{{< pr-latest-posts count=\"3\" >}}\n") {
		t.Errorf("home page:\n%s", home)
	}
	if _, err := os.Stat(filepath.Join(root, "layouts", "shortcodes", "pr-latest-posts.html")); err != nil {
		t.Errorf("the shortcode template is missing: %v", err)
	}
	if strings.Contains(string(home), "wp:latest-posts") {
		t.Errorf("block comment left in the home page:\n%s", home)
	}
}

func TestLatestPostsBlock(t *testing.T) {
	tests := []struct {
		name  string
		block string
		want  string
	}{
		{"no attributes", `<!-- wp:latest-posts /-->`, "5"},
		{"a count", `<!-- wp:latest-posts {"postsToShow":3} /-->`, "3"},
		{"nested style and a count", `<!-- wp:latest-posts {"postsToShow":4,"displayPostDate":true,"style":{"spacing":{"margin":{"top":"var:preset|spacing|40"}},"typography":{"fontSize":"1.2rem"}}} /-->`, "4"},
		{"nested style and no count", `<!-- wp:latest-posts {"style":{"spacing":{"padding":{"left":"1rem"}}},"className":"is-style-default"} /-->`, "5"},
		{"a count over what the editor accepts", `<!-- wp:latest-posts {"postsToShow":2500} /-->`, "999"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			md, _, err := toMarkdown(prepare("<p>Before.</p>\n"+test.block+"\n<p>After.</p>", nil, nil), "", nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if want := "Before.\n\n{{< pr-latest-posts count=\"" + test.want + "\" >}}\n\nAfter.\n"; md != want {
				t.Errorf("markdown %q, want %q", md, want)
			}
		})
	}
}

func TestImportPutsAnImageInAParagraphOnItsOwnLine(t *testing.T) {
	root := filepath.Join(t.TempDir(), "site")
	if err := starter.CreateEmpty(root, "Hannah's Bakery", "0.168.0"); err != nil {
		t.Fatal(err)
	}
	s, err := site.Open(root, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Import(context.Background(), loadFile(t, "export-elementor.xml"), Options{Site: s, NewSite: true, Fetch: &fakeFetcher{}}); err != nil {
		t.Fatal(err)
	}
	home, err := os.ReadFile(filepath.Join(root, "content/home/index.md"))
	if err != nil {
		t.Fatal(err)
	}
	want := "[Our story](/about/) The best sourdough in the city. I cycle across town every Saturday for it.\n\n" +
		"![](http://hannahs-elementor.test/wp-content/plugins/elementor/assets/images/placeholder.png)\n\n" +
		"Ola N. Regular since 2010\n"
	if !strings.Contains(string(home), want) {
		t.Errorf("image not on its own line:\n%s", home)
	}
}

func TestImagesOnTheirOwnLine(t *testing.T) {
	for name, tc := range map[string]struct{ in, want string }{
		"image alone":       {"![a](b.jpg)", "![a](b.jpg)"},
		"between text":      {"one ![a](b.jpg) two", "one\n\n![a](b.jpg)\n\ntwo"},
		"after text":        {"one ![a](b.jpg)", "one\n\n![a](b.jpg)"},
		"two images":        {"![a](b.jpg) ![c](d.jpg)", "![a](b.jpg)\n\n![c](d.jpg)"},
		"parentheses":       {"one ![a](b_(1).jpg) two", "one\n\n![a](b_(1).jpg)\n\ntwo"},
		"angle brackets":    {"one ![a](<b c.jpg>) two", "one\n\n![a](<b c.jpg>)\n\ntwo"},
		"title":             {`one ![a](b.jpg "t") two`, "one\n\n![a](b.jpg \"t\")\n\ntwo"},
		"linked image":      {"one [![a](b.jpg)](/c/) two", "one [![a](b.jpg)](/c/) two"},
		"list item":         {"- one ![a](b.jpg)", "- one ![a](b.jpg)"},
		"quote":             {"> one ![a](b.jpg)", "> one ![a](b.jpg)"},
		"heading":           {"# one ![a](b.jpg)", "# one ![a](b.jpg)"},
		"fenced code":       {"```\none ![a](b.jpg)\n```", "```\none ![a](b.jpg)\n```"},
		"after a paragraph": {"x\n\none ![a](b.jpg)", "x\n\none\n\n![a](b.jpg)"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := imagesOnTheirOwnLine(tc.in); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
