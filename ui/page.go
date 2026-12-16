package ui

import (
	"slices"
	"strings"

	"github.com/chasefleming/elem-go"
	"github.com/chasefleming/elem-go/attrs"
	kraseo "github.com/kradalby/kra/seo"

	"github.com/kradalby/asparges/seo"
	"github.com/kradalby/asparges/static"
)

// Meta is what a page says about itself; kra/seo writes its tags. Page fills
// in the site name, the locale and, without a photo, the default preview.
type Meta = kraseo.Meta

// PageProps configures a Page.
type PageProps struct {
	// BaseURL is the public origin, without a trailing slash.
	BaseURL string
	Meta    Meta
	// Menu is the main menu, in order.
	Menu []MenuItem
	// Umami is the analytics site; the zero value loads no tracker.
	Umami Umami
}

// Page is a whole HTML document: head, header, the body nodes, footer and
// analytics. Every public page goes through it.
func Page(p PageProps, body ...elem.Node) *elem.Element {
	m := p.Meta
	m.SiteName, m.Locale = seo.Venue.Name, seo.Locale

	if m.Image.URL == "" {
		m.Image = seo.DefaultImage()
	}

	tags, err := kraseo.Tags(p.BaseURL, m)
	if err != nil {
		// Only JSON-LD fails, and its nodes are seo's own types.
		panic("ui: page head: " + err.Error())
	}

	head := append([]elem.Node{
		elem.Meta(attrs.Props{attrs.Charset: "utf-8"}),
		elem.Meta(attrs.Props{attrs.Name: "viewport", attrs.Content: "width=device-width, initial-scale=1"}),
	}, tags...)

	// The .ico is for browsers without SVG icons; sizes="any" on it would
	// make Chrome prefer it to the SVG.
	head = append(head,
		elem.Link(attrs.Props{attrs.Rel: "icon", attrs.Href: static.Assets.URL("favicon.ico"), attrs.Sizes: "32x32"}),
		elem.Link(attrs.Props{attrs.Rel: "icon", attrs.Href: static.Assets.URL("favicon.svg"), attrs.Type: "image/svg+xml"}),
	)

	// The stylesheet would ask for the fonts only once it has been parsed.
	// The display font sets only headings (font-display), which some pages
	// (the front) have none of, and an unused preload competes with the
	// page's photo.
	display := holds(body, func(e *elem.Element) bool {
		return slices.Contains(strings.Fields(e.Attrs[attrs.Class]), "font-display")
	})
	for _, u := range static.Assets.FontURLs("site.css") {
		if strings.Contains(u, "Cardillac") && !display {
			continue
		}

		head = append(head, elem.Link(attrs.Props{
			attrs.Rel:         "preload",
			attrs.Href:        u,
			"as":              "font",
			attrs.Type:        "font/woff2",
			attrs.Crossorigin: "anonymous",
		}))
	}

	head = append(head, elem.Link(attrs.Props{attrs.Rel: "stylesheet", attrs.Href: static.Assets.URL("site.css")}))

	if u := p.Umami; u.On() {
		head = append(head, elem.Script(attrs.Props{
			attrs.Src: umamiScript, "data-website-id": u.SiteID, "data-domains": u.Domain, attrs.Defer: "true",
		}))
	}

	// The site's own scripts load only where their markup is, so a page
	// author cannot forget or misplace one.
	if holdsGallery(body) {
		head = append(head, elem.Script(attrs.Props{attrs.Src: static.Assets.URL("gallery.js"), attrs.Defer: "true"}))
	}

	if cal, ok := calendarIn(body); ok {
		head = append(head,
			elem.Script(attrs.Props{attrs.Src: static.Assets.URL("calendar.js"), attrs.Defer: "true"}),
			calendarRefresh(cal))
	}

	kids := append([]elem.Node{Header(p.Menu, p.Meta.Path)},
		// display: contents keeps the body's flex column exactly as the old
		// site laid it out while still marking the main landmark.
		elem.Main(attrs.Props{attrs.Class: "contents"}, body...),
		Footer())

	return elem.Html(attrs.Props{attrs.Lang: "nb"},
		elem.Head(nil, head...),
		elem.Body(nil, elem.Div(attrs.Props{attrs.Class: "antialiased flex flex-col h-screen justify-start"}, kids...)),
	)
}
