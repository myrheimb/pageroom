package wordpress

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/myrheimb/pageroom/internal/appearance"
	"github.com/myrheimb/pageroom/internal/favicon"
	"github.com/myrheimb/pageroom/internal/frontmatter"
	"github.com/myrheimb/pageroom/internal/fsutil"
	"github.com/myrheimb/pageroom/internal/media"
	"github.com/myrheimb/pageroom/internal/site"
)

type Fetcher interface {
	Get(ctx context.Context, rawURL string) ([]byte, error)
}

// HTTPFetcher downloads over HTTP(S) with a size cap. It refuses private
// network addresses, so a crafted export can't make Pageroom probe the local
// network. The check applies to the address being downloaded. A proxy from
// the environment may be on this computer.
type HTTPFetcher struct {
	direct  *http.Client
	proxied *http.Client
	proxy   func(*http.Request) (*url.URL, error)
	lookup  func(ctx context.Context, host string) ([]net.IPAddr, error)
	// allowedHost is the one private host the user allowed, in lower case.
	allowedHost string
}

var errPrivate = errors.New("refusing to download from a private network address")

// errUnresolved is a refusal too, but the host may not exist at all.
var errUnresolved = fmt.Errorf("%w, and the name can't be looked up", errPrivate)

// localHostTimeout keeps a slow DNS server from holding up the summary step.
var localHostTimeout = 3 * time.Second

// LocalHost is the host of the export's address when it is on this computer or
// the local network, and "" otherwise. A lookup that takes too long counts as
// no.
func LocalHost(ctx context.Context, link string, lookup func(ctx context.Context, host string) ([]net.IPAddr, error)) string {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return ""
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); ip != nil {
		if isPrivateIP(ip) {
			return host
		}
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, localHostTimeout)
	defer cancel()
	addrs, err := lookup(ctx, host)
	if err != nil {
		return ""
	}
	if slices.ContainsFunc(addrs, func(addr net.IPAddr) bool { return isPrivateIP(addr.IP) }) {
		return host
	}
	return ""
}

func isPrivateIP(ip net.IP) bool {
	return ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast()
}

// NewHTTPFetcher downloads from the internet. A host that is allowed is
// downloaded from even when it is on this computer or the local network.
func NewHTTPFetcher(allowedHost string) *HTTPFetcher {
	return newHTTPFetcher(http.ProxyFromEnvironment, net.DefaultResolver.LookupIPAddr, allowedHost)
}

func newHTTPFetcher(proxy func(*http.Request) (*url.URL, error), lookup func(ctx context.Context, host string) ([]net.IPAddr, error), allowedHost string) *HTTPFetcher {
	allowedHost = strings.ToLower(allowedHost)
	guarded := &net.Dialer{
		Timeout: 15 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if isPrivateIP(net.ParseIP(host)) {
				return errPrivate
			}
			return nil
		},
	}
	unguarded := &net.Dialer{Timeout: 15 * time.Second}
	// The dial gets the host name, so the allowed host is picked out here and
	// every other name, including one it redirects to, goes through the guard.
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		if host, _, err := net.SplitHostPort(address); err == nil && allowedHost != "" && strings.ToLower(host) == allowedHost {
			return unguarded.DialContext(ctx, network, address)
		}
		return guarded.DialContext(ctx, network, address)
	}
	f := &HTTPFetcher{proxy: proxy, lookup: lookup, allowedHost: allowedHost}
	f.direct = &http.Client{
		Transport: &http.Transport{DialContext: dial, TLSHandshakeTimeout: 15 * time.Second},
		Timeout:   2 * time.Minute,
	}
	// A proxy does the connecting, so the dial goes to the proxy and the
	// target is checked before the request and on every redirect.
	f.proxied = &http.Client{
		Transport: &http.Transport{Proxy: proxy, DialContext: (&net.Dialer{Timeout: 15 * time.Second}).DialContext, TLSHandshakeTimeout: 15 * time.Second},
		Timeout:   2 * time.Minute,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return f.checkTarget(req.Context(), req.URL.Hostname())
		},
	}
	return f
}

// checkTarget refuses a host that is, or resolves to, a private address. A
// name this computer can't resolve is refused too, because a company proxy
// can reach internal names this computer doesn't know.
func (f *HTTPFetcher) checkTarget(ctx context.Context, host string) error {
	if f.allowedHost != "" && strings.ToLower(host) == f.allowedHost {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil {
		if isPrivateIP(ip) {
			return fmt.Errorf("%w: %s", errPrivate, host)
		}
		return nil
	}
	addrs, err := f.lookup(ctx, host)
	if err != nil {
		return fmt.Errorf("%w: %s", errUnresolved, host)
	}
	for _, addr := range addrs {
		if isPrivateIP(addr.IP) {
			return fmt.Errorf("%w: %s", errPrivate, host)
		}
	}
	return nil
}

func (f *HTTPFetcher) Get(ctx context.Context, rawURL string) ([]byte, error) {
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("not a web address: %s", rawURL)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Pageroom WordPress importer")
	// Google Fonts lists woff2 files only for browsers it knows.
	if req.URL.Host == googleFontsHost {
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36")
	}
	client := f.direct
	if proxyURL, err := f.proxy(req); err != nil {
		return nil, err
	} else if proxyURL != nil {
		if err := f.checkTarget(ctx, req.URL.Hostname()); err != nil {
			return nil, err
		}
		client = f.proxied
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, media.MaxUpload+1))
	if err != nil {
		return nil, err
	}
	if len(b) > media.MaxUpload {
		return nil, errors.New("file too large")
	}
	return b, nil
}

type Options struct {
	Site           *site.Site
	PostsSection   string // folder for posts, default "posts"
	DownloadImages bool
	// NewSite says the site was just created, so the import may write its
	// home page.
	NewSite  bool
	Fetch    Fetcher
	Progress func(done, total int, label string)
}

// Warning is something the import couldn't carry over as it was. Key names
// the translated message, Page is the title of the page it is about and
// Detail is the one value the message mentions, such as a host.
type Warning struct {
	Key    string `json:"key"`
	Page   string `json:"page,omitempty"`
	Detail string `json:"detail,omitempty"`
}

// refused warns once per host when a download was refused because the host is
// on this computer or the local network, or because its name can't be looked up.
func (r *Report) refused(rawURL string, err error) {
	if !errors.Is(err, errPrivate) {
		return
	}
	key := "privateAddress"
	if errors.Is(err, errUnresolved) {
		key = "unresolvableHost"
	}
	u, parseErr := url.Parse(rawURL)
	if parseErr != nil {
		return
	}
	host := u.Hostname()
	for _, w := range r.Warnings {
		if w.Key == key && w.Detail == host {
			return
		}
	}
	r.Warnings = append(r.Warnings, Warning{Key: key, Detail: host})
}

// failedHomePage reports why the old home page couldn't be read, which loses
// the logo, fonts, header photo and which page is the home page.
func (r *Report) failedHomePage(rawURL string, err error) {
	if errors.Is(err, errPrivate) {
		r.refused(rawURL, err)
		return
	}
	if u, parseErr := url.Parse(rawURL); parseErr == nil {
		r.Warnings = append(r.Warnings, Warning{Key: "homePageFetch", Detail: u.Hostname()})
	}
}

type Report struct {
	Posts        int       `json:"posts"`
	Pages        int       `json:"pages"`
	Drafts       int       `json:"drafts"`
	Images       int       `json:"images"`
	Files        int       `json:"files"`
	MenuItems    int       `json:"menuItems"`
	Comments     int       `json:"comments"`
	FailedImages []string  `json:"failedImages,omitempty"`
	FailedFiles  []string  `json:"failedFiles,omitempty"`
	Warnings     []Warning `json:"warnings,omitempty"`
	// headerPhotoSaved is set once the old header photo is next to the home
	// page, which is when Studio is picked.
	headerPhotoSaved bool
	// Icon is the WordPress Site Icon. Import doesn't write it, so the
	// caller can keep an icon the owner already chose.
	Icon *favicon.Icons `json:"-"`
	// Style is the old site's colors and fonts, applied by the caller the
	// same way as Icon.
	Style *appearance.Tokens `json:"-"`
	// CustomCSS is the old site's Additional CSS, commented out. The caller
	// appends it to Custom CSS.
	CustomCSS string `json:"-"`
	// ContactForms are the titles of pages that now have Pageroom's contact
	// form. The caller saves ContactEmail, where the old form sent messages, as
	// the site's contact email.
	ContactForms []string `json:"-"`
	ContactEmail string   `json:"-"`
	// Theme is the starter theme closest to the old site, which the caller
	// applies when it creates a new site.
	Theme string `json:"-"`
}

type planned struct {
	item    *Item
	file    string // relative to site root
	url     string // new address
	section bool   // written as _index.md because it has child pages
	photo   string // the old header photo, only for the home page
}

// Import writes the export into the site. Existing files are never
// overwritten: a clash gets a new name.
//
//nolint:gocyclo // The import runs once per site in order, and the importer is well tested.
func Import(ctx context.Context, e *Export, opt Options) (*Report, error) {
	s := opt.Site
	if opt.PostsSection == "" {
		opt.PostsSection = "posts"
	}
	base, _ := url.Parse(e.Link)
	rep := &Report{CustomCSS: customCSSComments(e)}

	var homePage []byte
	if opt.DownloadImages && base != nil {
		page, err := opt.Fetch.Get(ctx, e.Link)
		if err == nil {
			homePage = page
		} else {
			rep.failedHomePage(e.Link, err)
		}
	}
	homeID := 0
	var photoURL string
	if opt.NewSite {
		homeID = homePageID(homePage)
		if base != nil {
			photoURL = HeaderPhoto(homePage, base)
		}
	}

	postsPage := findPostsPage(ctx, e, opt, homePage)

	attachments := map[int]string{}
	blocks := map[int]string{}
	byID := map[int]*Item{}
	children := map[int][]*Item{}
	var content []*Item
	for i := range e.Items {
		it := &e.Items[i]
		byID[it.ID] = it
		switch it.Type {
		case "attachment":
			attachments[it.ID] = it.AttachURL
		case "wp_block":
			blocks[it.ID] = it.Content
		case "post", "page":
			if it.Status == "trash" || it.Status == "auto-draft" || it.Status == "inherit" || it == postsPage {
				continue
			}
			content = append(content, it)
			if it.Type == "page" && it.Parent != 0 {
				children[it.Parent] = append(children[it.Parent], it)
			}
		}
	}

	// Work out where everything goes before writing anything.
	plans := map[int]*planned{}
	var order []*planned
	var place func(it *Item) *planned
	place = func(it *Item) *planned {
		if p := plans[it.ID]; p != nil {
			return p
		}
		if it.ID == homeID && it.Type == "page" {
			p := &planned{item: it, file: s.ContentDir + "/_index.md", url: "/", section: true, photo: photoURL}
			plans[it.ID] = p
			order = append(order, p)
			return p
		}
		slug := it.Slug
		if decoded, err := url.PathUnescape(slug); err == nil {
			slug = decoded
		}
		slug = fsutil.Slugify(firstNonEmpty(slug, it.Title, "post-"+strconv.Itoa(it.ID)))
		dir := path.Join(s.ContentDir, opt.PostsSection, slug)
		if it.Type == "page" {
			dir = path.Join(s.ContentDir, slug)
			// A child of the posts page stays out of the posts section, or Hugo
			// would list it as a post.
			if parent := byID[it.Parent]; parent != nil && parent.Type == "page" && it.Parent != it.ID && parent != postsPage {
				pp := place(parent)
				dir = path.Join(path.Dir(pp.file), slug)
			}
		}
		full := fsutil.UniquePath(filepath.Join(s.Root, filepath.FromSlash(dir)))
		rel, _ := filepath.Rel(s.Root, full)
		rel = filepath.ToSlash(rel)
		p := &planned{item: it, section: len(children[it.ID]) > 0}
		if p.section {
			p.file = rel + "/_index.md"
		} else {
			p.file = rel + "/index.md"
		}
		p.url = "/" + strings.TrimPrefix(rel, s.ContentDir+"/") + "/"
		plans[it.ID] = p
		order = append(order, p)
		// reserve the folder now so siblings with the same slug get another name
		_ = mkdirAll(filepath.Join(s.Root, filepath.FromSlash(rel)))
		return p
	}
	if postsPage != nil {
		sectionDir := path.Join(s.ContentDir, opt.PostsSection)
		plans[postsPage.ID] = &planned{item: postsPage, file: sectionDir + "/_index.md", url: "/" + opt.PostsSection + "/", section: true}
	}
	for _, it := range content {
		place(it)
	}
	pages := map[string]pageLink{}
	for _, p := range order {
		if old := oldPath(p.item.Link, base); old != "" && p.url != "/" {
			pages[oldPathKey(old)] = pageLink{url: p.url, title: p.item.Title}
		}
	}
	if postsPage != nil {
		if old := oldPath(postsPage.Link, base); old != "" {
			pages[oldPathKey(old)] = pageLink{url: plans[postsPage.ID].url, title: postsPage.Title}
		}
	}

	if plans[homeID] != nil {
		if err := os.Remove(filepath.Join(s.Root, filepath.FromSlash(plans[homeID].file))); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return rep, err
		}
	}

	cache := map[string][]byte{}
	for i, p := range order {
		select {
		case <-ctx.Done():
			return rep, ctx.Err()
		default:
		}
		if opt.Progress != nil {
			opt.Progress(i, len(order), p.item.Title)
		}
		if err := writeItem(ctx, e, p, opt, base, attachments, blocks, pages, cache, rep); err != nil {
			return rep, fmt.Errorf("%q: %w", p.item.Title, err)
		}
	}

	if postsPage != nil {
		if err := writePostsPage(opt, postsPage, oldPath(postsPage.Link, base)); err != nil {
			return rep, err
		}
	}
	if len(rep.ContactForms) > 0 {
		if err := opt.Site.AddContactForm(); err != nil {
			return rep, err
		}
	}
	if err := importMenus(e, plans, opt.Site, base, rep); err != nil {
		rep.Warnings = append(rep.Warnings, Warning{Key: "menus", Detail: err.Error()})
	}
	if opt.NewSite && plans[homeID] == nil {
		if err := writeTagline(ctx, opt, e.Description, photoURL, cache, rep); err != nil {
			return rep, err
		}
	}
	if page := homePage; page != nil {
		var stylesheets [][]byte
		var faces []FontFace
		for _, block := range styleBlock.FindAllSubmatch(page, -1) {
			faces = append(faces, FontFaces(string(block[2]), base)...)
		}
		for _, sheetURL := range StylesheetURLs(page, base) {
			if sheet, err := opt.Fetch.Get(ctx, sheetURL); err == nil {
				stylesheets = append(stylesheets, sheet)
				if sheetBase, err := url.Parse(sheetURL); err == nil {
					faces = append(faces, FontFaces(string(sheet), sheetBase)...)
				}
			}
		}
		for _, fontsURL := range GoogleFontsURLs(page, base) {
			if sheet, err := opt.Fetch.Get(ctx, fontsURL); err == nil {
				if sheetBase, err := url.Parse(fontsURL); err == nil {
					faces = append(faces, FontFaces(string(sheet), sheetBase)...)
				}
			}
		}
		var families fontFamilies
		rep.Style, families = readStyles(page, stylesheets...)
		rep.Theme = pickTheme(page, rep.Style)
		if rep.headerPhotoSaved {
			rep.Theme = themeStudio
		}
		rep.Style = importFonts(ctx, faces, families, base, opt, rep.Style)
		if err := importLogo(ctx, page, base, opt, cache, rep); err != nil {
			return rep, err
		}
	}
	if u := siteIcon(e); u != "" && opt.DownloadImages {
		data, err := opt.Fetch.Get(ctx, u)
		if err == nil {
			rep.Icon, err = favicon.FromImage(data)
		}
		if err != nil {
			rep.FailedImages = append(rep.FailedImages, u)
			rep.refused(u, err)
		}
	}
	if opt.Progress != nil {
		opt.Progress(len(order), len(order), "")
	}
	return rep, nil
}

var bodyClass = regexp.MustCompile(`(?is)<body[^>]*\sclass=["']([^"']*)["']`)

// findPostsPage is the published page without content that the old site shows
// as its list of posts, which only the page's own address can tell, since the
// export doesn't say which page that is. It looks only when the home page is a
// static page, because otherwise the home page is the list.
func findPostsPage(ctx context.Context, e *Export, opt Options, homePage []byte) *Item {
	homeID := homePageID(homePage)
	if homeID == 0 {
		return nil
	}
	for i := range e.Items {
		it := &e.Items[i]
		if it.Type != "page" || it.Status != "publish" || it.ID == homeID || strings.TrimSpace(it.Content) != "" {
			continue
		}
		page, err := opt.Fetch.Get(ctx, it.Link)
		if err != nil {
			continue
		}
		if match := bodyClass.FindSubmatch(page); match != nil && slices.Contains(strings.Fields(string(match[1])), "blog") {
			return it
		}
	}
	return nil
}

// writePostsPage gives the posts section the old posts page's title and old
// address.
func writePostsPage(opt Options, it *Item, old string) error {
	s := opt.Site
	rel := path.Join(s.ContentDir, opt.PostsSection, "_index.md")
	title := firstNonEmpty(it.Title, "Untitled")
	keepOld := old != "" && old != "/"+opt.PostsSection+"/"
	page, err := s.GetPage(rel)
	if err == nil {
		set := map[string]any{"title": title}
		aliases := site.Aliases(page.Fields["aliases"])
		if keepOld && !slices.Contains(aliases, any(old)) {
			set["aliases"] = append(aliases, old)
		}
		_, err = s.SavePage(site.SaveRequest{Path: rel, Set: set})
		return err
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	doc, _ := frontmatter.Parse(nil)
	format := s.DefaultFormat()
	_ = doc.Set("title", title, format)
	if keepOld {
		_ = doc.Set("aliases", []any{old}, format)
	}
	out, err := doc.Bytes()
	if err != nil {
		return err
	}
	full := filepath.Join(s.Root, filepath.FromSlash(rel))
	if err := mkdirAll(filepath.Dir(full)); err != nil {
		return err
	}
	return fsutil.CreateExclusive(full, bytes.NewReader(out))
}

var bodyPageID = regexp.MustCompile(`(?is)<body[^>]*\sclass=["'][^"']*?\bpage-id-(\d+)`)

// homePageID is the ID of the page the old site shows as its home page, or 0
// when the home page is not a page, such as a list of posts.
func homePageID(homePage []byte) int {
	match := bodyPageID.FindSubmatch(homePage)
	if match == nil {
		return 0
	}
	id, _ := strconv.Atoi(string(match[1]))
	return id
}

// importHeaderPhoto downloads the old header photo next to the home page and
// returns its file name, or "" when there is none or it can't be downloaded.
func importHeaderPhoto(ctx context.Context, photoURL, dir string, opt Options, cache map[string][]byte, rep *Report) string {
	if photoURL == "" || !opt.DownloadImages {
		return ""
	}
	name, err := download(ctx, photoURL, dir, opt, cache)
	if err != nil {
		rep.FailedImages = append(rep.FailedImages, photoURL)
		rep.refused(photoURL, err)
		return ""
	}
	rep.Images++
	rep.headerPhotoSaved = true
	return name
}

// writeTagline replaces the starter's welcome text with the old site's
// tagline, under the old header photo if there is one.
func writeTagline(ctx context.Context, opt Options, tagline, photoURL string, cache map[string][]byte, rep *Report) error {
	s := opt.Site
	contentDir := filepath.Join(s.Root, filepath.FromSlash(s.ContentDir))
	doc, _ := frontmatter.Parse(nil)
	if err := doc.Set("title", "Home", s.DefaultFormat()); err != nil {
		return err
	}
	if name := importHeaderPhoto(ctx, photoURL, contentDir, opt, cache, rep); name != "" {
		if err := doc.Set("image", name, s.DefaultFormat()); err != nil {
			return err
		}
	}
	doc.SetBody([]byte(tagline))
	out, err := doc.Bytes()
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(contentDir, "_index.md"), out, 0o644)
}

// importFonts copies the body and heading fonts from the old site and from
// Google Fonts into static/fonts/ and lists them in the style. A font that
// can't be downloaded stays as the built-in stack the style already has.
func importFonts(ctx context.Context, faces []FontFace, families fontFamilies, base *url.URL, opt Options, style *appearance.Tokens) *appearance.Tokens {
	bodyFamily := families.body
	headingFamily := cmp.Or(families.heading, families.body)
	downloaded := map[string]string{}
	var fonts []appearance.SiteFont
	for _, family := range uniq(bodyFamily, headingFamily) {
		font := appearance.SiteFont{Family: family}
		for _, face := range faces {
			if !strings.EqualFold(face.Family, family) {
				continue
			}
			link, err := url.Parse(face.URL)
			if err != nil || (link.Host != base.Host && link.Host != googleFontFilesHost) {
				continue
			}
			name, ok := downloaded[face.URL]
			if !ok {
				if name, err = downloadFile(ctx, face.URL, filepath.Join(opt.Site.Root, "static", "fonts"), opt, map[string][]byte{}); err != nil {
					continue
				}
				downloaded[face.URL] = name
			}
			font.Files = append(font.Files, appearance.FontFile{Path: "fonts/" + name, Weight: face.Weight, Style: face.Style, UnicodeRange: face.UnicodeRange})
		}
		if len(font.Files) > 0 {
			fonts = append(fonts, font)
		}
	}
	if len(fonts) == 0 {
		return style
	}

	result := appearance.Tokens{Radius: -1}
	if style != nil {
		result = *style
	}
	for index := range fonts {
		fonts[index].Fallback = fontFallback(fonts[index].Family, bodyFamily, result)
	}
	result.Fonts = fonts
	if slices.ContainsFunc(fonts, func(font appearance.SiteFont) bool { return font.Family == bodyFamily }) {
		result.BodyFont = bodyFamily
	}
	if slices.ContainsFunc(fonts, func(font appearance.SiteFont) bool { return font.Family == headingFamily }) {
		result.HeadingFont = headingFamily
	}
	if result.Validate() != nil {
		return style
	}
	return &result
}

// fontFallback is the built-in stack the style had for the role a family
// plays, so a font that fails to load looks close to the old one.
func fontFallback(family, bodyFamily string, style appearance.Tokens) string {
	if family == bodyFamily {
		return style.BodyFont
	}
	return cmp.Or(style.HeadingFont, style.BodyFont)
}

// importLogo downloads the homepage's logo into static/ and sets
// params.logo, only for Pageroom's starter themes and only if the site has no
// logo yet.
func importLogo(ctx context.Context, page []byte, base *url.URL, opt Options, cache map[string][]byte, rep *Report) error {
	s := opt.Site
	if !strings.HasPrefix(s.Config.Theme(), "pageroom-") || s.Logo() != "" {
		return nil
	}
	logoURL := LogoURL(page, base)
	if logoURL == "" {
		return nil
	}
	name, err := download(ctx, logoURL, filepath.Join(s.Root, "static"), opt, cache)
	if err != nil {
		rep.FailedImages = append(rep.FailedImages, logoURL)
		rep.refused(logoURL, err)
		return nil
	}
	rep.Images++
	return s.SetLogo("/" + name)
}

//nolint:gocyclo // One pass over an item keeps the import steps in order, and the importer is well tested.
func writeItem(ctx context.Context, e *Export, p *planned, opt Options, base *url.URL, attachments, blocks map[int]string, pages map[string]pageLink, cache map[string][]byte, rep *Report) error {
	it := p.item
	dirRel := path.Dir(p.file)
	dirAbs := filepath.Join(opt.Site.Root, filepath.FromSlash(dirRel))

	prepared := prepare(it.Content, attachments, blocks)
	local := map[string]string{}
	var featured string
	wanted := fileURLs(prepared)
	if id, err := strconv.Atoi(it.Meta["_thumbnail_id"]); err == nil {
		if u, ok := attachments[id]; ok {
			wanted = append(wanted, u)
			featured = u
		}
	}
	for _, u := range wanted {
		if !opt.DownloadImages || !sameSite(u, base, attachments) {
			continue
		}
		if isFile(u) {
			name, err := downloadFile(ctx, u, dirAbs, opt, cache)
			if err != nil {
				rep.FailedFiles = append(rep.FailedFiles, u)
				rep.refused(u, err)
				continue
			}
			local[u] = name
			rep.Files++
			continue
		}
		if name, ok := local[originalOf(u)]; ok { // another size of an image we already have
			local[u] = name
			continue
		}
		name, err := download(ctx, u, dirAbs, opt, cache)
		if err != nil {
			rep.FailedImages = append(rep.FailedImages, u)
			rep.refused(u, err)
			continue
		}
		local[u] = name
		local[originalOf(u)] = name
		rep.Images++
	}

	md, unknown, err := toMarkdown(prepared, it.Meta["footnotes"], local, base, pages)
	if err != nil {
		return err
	}
	for _, name := range []string{"audio", "gist", "google-map", "pr-align", "pr-button", "pr-column", "pr-columns", "pr-hero", "pr-latest-posts", "pr-video"} {
		if strings.Contains(md, "{{< "+name+" ") {
			if err := opt.Site.AddShortcode(name); err != nil {
				return err
			}
		}
	}
	for _, host := range otherIframes(prepared) {
		rep.Warnings = append(rep.Warnings, Warning{Key: "embed", Page: it.Title, Detail: host})
	}
	for _, m := range cf7SC.FindAllStringSubmatch(prepared, -1) {
		if !slices.Contains(rep.ContactForms, it.Title) {
			rep.ContactForms = append(rep.ContactForms, it.Title)
		}
		form := cf7Form(e, m[1])
		if form == nil {
			continue
		}
		if rep.ContactEmail == "" {
			rep.ContactEmail = cf7Recipient(form)
		}
		if extra := cf7ExtraFields(form); len(extra) > 0 {
			rep.Warnings = append(rep.Warnings, Warning{Key: "contactFormFields", Page: it.Title, Detail: strings.Join(extra, ", ")})
		}
	}
	for _, sc := range unknown {
		rep.Warnings = append(rep.Warnings, Warning{Key: "pluginShortcode", Page: it.Title, Detail: sc})
	}
	for _, key := range simplifiedBlocks(it.Content) {
		rep.Warnings = append(rep.Warnings, Warning{Key: key, Page: it.Title})
	}
	if it.builtWithElementor() {
		rep.Warnings = append(rep.Warnings, Warning{Key: "elementor", Page: it.Title})
	}

	doc, _ := frontmatter.Parse(nil)
	f := opt.Site.DefaultFormat()
	set := func(k string, v any) { _ = doc.Set(k, v, f) }
	set("title", firstNonEmpty(it.Title, "Untitled"))
	if !it.Date.IsZero() {
		set("date", it.Date)
	}
	if it.Status != "publish" && it.Status != "future" {
		set("draft", true)
		rep.Drafts++
	}
	if it.Type == "page" && it.MenuOrder != 0 {
		set("weight", it.MenuOrder)
	}
	if d := plainText(it.Excerpt); d != "" {
		set("description", d)
	}
	if a := e.Authors[it.Creator]; a != "" {
		set("author", a)
	}
	var cats, tags []string
	for _, t := range it.Terms {
		switch t.Domain {
		case "category":
			if t.Nicename != "uncategorized" {
				cats = append(cats, t.Name)
			}
		case "post_tag":
			tags = append(tags, t.Name)
		}
	}
	if len(cats) > 0 {
		set("categories", cats)
	}
	if len(tags) > 0 {
		set("tags", tags)
	}
	if name, ok := local[featured]; ok && featured != "" {
		set("image", name)
	}
	if name := importHeaderPhoto(ctx, p.photo, dirAbs, opt, cache, rep); name != "" {
		set("image", name)
	}
	if old := oldPath(it.Link, base); old != "" && old != p.url && it.Status == "publish" {
		set("aliases", []string{old})
	}
	doc.SetBody([]byte(md))
	out, err := doc.Bytes()
	if err != nil {
		return err
	}
	full := filepath.Join(opt.Site.Root, filepath.FromSlash(p.file))
	if err := fsutil.CreateExclusive(full, bytes.NewReader(out)); err != nil {
		return err
	}
	if it.Type == "post" {
		rep.Posts++
	} else {
		rep.Pages++
	}
	rep.Comments += it.Comments
	return nil
}

// siteIcon is the newest image cropped for WordPress's Site Icon setting.
// The export doesn't say which one is in use, and the newest is the likeliest.
func siteIcon(e *Export) string {
	var newest *Item
	for i := range e.Items {
		it := &e.Items[i]
		if it.Type == "attachment" && it.Meta["_wp_attachment_context"] == "site-icon" && (newest == nil || it.ID > newest.ID) {
			newest = it
		}
	}
	if newest == nil {
		return ""
	}
	return newest.AttachURL
}

// sameSite limits downloads to the WordPress site's own uploads, and to the
// attachment URLs listed in the export.
func sameSite(u string, base *url.URL, attachments map[int]string) bool {
	for _, a := range attachments {
		if a == u || originalOf(u) == a {
			return true
		}
	}
	pu, err := url.Parse(u)
	if err != nil || base == nil {
		return false
	}
	return strings.TrimPrefix(pu.Hostname(), "www.") == strings.TrimPrefix(base.Hostname(), "www.") && strings.Contains(pu.Path, "/wp-content/uploads/")
}

// downloadFile copies a file such as a PDF into the page's folder as it is.
func downloadFile(ctx context.Context, u, dir string, opt Options, cache map[string][]byte) (string, error) {
	data, ok := cache[u]
	if !ok {
		var err error
		if data, err = opt.Fetch.Get(ctx, u); err != nil {
			return "", err
		}
		cache[u] = data
	}
	if err := mkdirAll(dir); err != nil {
		return "", err
	}
	name := path.Base(urlPath(u))
	ext := strings.ToLower(path.Ext(name))
	target := fsutil.UniquePath(filepath.Join(dir, fsutil.Slugify(strings.TrimSuffix(name, path.Ext(name)))+ext))
	if err := fsutil.CreateExclusive(target, bytes.NewReader(data)); err != nil {
		return "", err
	}
	return filepath.Base(target), nil
}

func download(ctx context.Context, u, dir string, opt Options, cache map[string][]byte) (string, error) {
	var data []byte
	var err error
	// Prefer the full-size original over a resized variant.
	for _, candidate := range uniq(originalOf(u), u) {
		if b, ok := cache[candidate]; ok {
			data, err = b, nil
			break
		}
		data, err = opt.Fetch.Get(ctx, candidate)
		if err == nil {
			cache[candidate] = data
			break
		}
	}
	if err != nil {
		return "", err
	}
	processed, ext, _, err := media.Process(data, media.Options{MaxWidth: opt.Site.Prefs.Media.MaxWidth})
	if err != nil {
		return "", err
	}
	pu, _ := url.Parse(originalOf(u))
	stem := strings.TrimSuffix(path.Base(pu.Path), path.Ext(pu.Path))
	if err := mkdirAll(dir); err != nil {
		return "", err
	}
	target := fsutil.UniquePath(filepath.Join(dir, fsutil.Slugify(stem)+ext))
	if err := fsutil.CreateExclusive(target, bytes.NewReader(processed)); err != nil {
		return "", err
	}
	return filepath.Base(target), nil
}

func oldPath(link string, base *url.URL) string {
	u, err := url.Parse(link)
	if err != nil || u.Path == "" || u.Path == "/" || u.RawQuery != "" {
		return ""
	}
	if base != nil && base.Host != "" && strings.TrimPrefix(u.Hostname(), "www.") != strings.TrimPrefix(base.Hostname(), "www.") {
		return ""
	}
	p := u.Path
	if !strings.HasSuffix(p, "/") && path.Ext(p) == "" {
		p += "/"
	}
	return p
}

// importMenus recreates WordPress navigation menus as Hugo menus. A block
// theme has no menu items, so its navigation post becomes the main menu.
func importMenus(e *Export, plans map[int]*planned, s *site.Site, base *url.URL, rep *Report) error {
	type entry struct {
		navEntry
		menu  string
		order int
	}
	var entries []entry
	for i := range e.Items {
		it := &e.Items[i]
		if it.Type != "nav_menu_item" {
			continue
		}
		id, _ := strconv.Atoi(it.Meta["_menu_item_object_id"])
		nav := navEntry{
			ID: "wp-" + strconv.Itoa(it.ID), Name: strings.TrimSpace(it.Title), Kind: it.Meta["_menu_item_type"],
			Object: it.Meta["_menu_item_object"], ObjectID: id, URL: it.Meta["_menu_item_url"],
		}
		if p := it.Meta["_menu_item_menu_item_parent"]; p != "" && p != "0" {
			nav.Parent = "wp-" + p
		}
		for _, t := range it.Terms {
			if t.Domain == "nav_menu" {
				entries = append(entries, entry{navEntry: nav, menu: t.Nicename, order: it.MenuOrder})
			}
		}
	}
	sort.SliceStable(entries, func(i, j int) bool { return entries[i].order < entries[j].order })
	if len(entries) == 0 {
		for _, nav := range e.navigation() {
			entries = append(entries, entry{navEntry: nav, menu: "main"})
		}
	}
	if len(entries) == 0 {
		return nil
	}
	first := entries[0].menu
	menus := map[string][]site.MenuItem{}
	var names []string
	left := map[string]bool{}
	for _, en := range entries {
		mi, ok := menuItem(e, plans, base, en.navEntry)
		if !ok {
			left[en.ID] = true
			continue
		}
		if left[mi.Parent] {
			mi.Parent = ""
		}
		name := en.menu
		if name == first {
			name = "main"
		}
		if _, ok := menus[name]; !ok {
			names = append(names, name)
		}
		menus[name] = append(menus[name], mi)
		rep.MenuItems++
	}
	for _, name := range names {
		if err := s.SaveMenu(site.Menu{Name: name, Items: menus[name]}); err != nil {
			return err
		}
		if err := s.Reload(); err != nil {
			return err
		}
	}
	return nil
}

// menuItem points a menu entry at its page or link, or says it can't.
func menuItem(e *Export, plans map[int]*planned, base *url.URL, en navEntry) (site.MenuItem, bool) {
	mi := site.MenuItem{ID: en.ID, Name: en.Name, Parent: en.Parent, Source: "config"}
	switch en.Kind {
	case "post_type":
		p := plans[en.ObjectID]
		if p == nil {
			return mi, false
		}
		mi.PageRef = strings.TrimSuffix(p.url, "/")
		if mi.PageRef == "" {
			mi.PageRef = "/"
		}
		if mi.Name == "" {
			mi.Name = p.item.Title
		}
	case "custom":
		mi.URL = en.URL
		if base != nil {
			if u, err := url.Parse(mi.URL); err == nil && strings.TrimPrefix(u.Hostname(), "www.") == strings.TrimPrefix(base.Hostname(), "www.") {
				mi.URL = firstNonEmpty(u.Path, "/")
			}
		}
	case "taxonomy":
		term, ok := e.Terms[en.ObjectID]
		taxonomy := map[string]string{"category": "categories", "post_tag": "tags"}[term.Domain]
		if !ok || taxonomy == "" || term.Domain != en.Object || term.Nicename == "uncategorized" {
			return mi, false
		}
		mi.PageRef = "/" + taxonomy + "/" + term.Name
		if mi.Name == "" {
			mi.Name = term.Name
		}
	default:
		return mi, false
	}
	return mi, mi.Name != ""
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func uniq(v ...string) []string {
	var out []string
	for _, s := range v {
		if len(out) == 0 || out[len(out)-1] != s {
			out = append(out, s)
		}
	}
	return out
}

var htmlTagStart = regexp.MustCompile(`(?i)<(/?(?:style|script))`)

// customCSSComments turns each theme's Additional CSS into a comment.
// WordPress keeps one per theme and the export doesn't say which is active,
// so none is switched on.
func customCSSComments(e *Export) string {
	var blocks []string
	for _, it := range e.Items {
		css := strings.TrimSpace(it.Content)
		if it.Type != "custom_css" || it.Status != "publish" || css == "" {
			continue
		}
		theme := firstNonEmpty(it.Slug, it.Title, "unknown")
		blocks = append(blocks, "/* Additional CSS from the WordPress theme "+commentSafe(theme)+", switched off:\n\n"+commentSafe(css)+"\n*/")
	}
	return strings.Join(blocks, "\n\n")
}

// commentSafe stops text from ending its comment early, and from tripping the
// check that keeps HTML out of Custom CSS.
func commentSafe(text string) string {
	return htmlTagStart.ReplaceAllString(strings.ReplaceAll(text, "*/", "* /"), "< $1")
}
