package pages

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/kradalby/kra/golden"

	"github.com/kradalby/asparges/site"
)

func TestEvent(t *testing.T) {
	got := Event(testSite, testEvents()[0], testNow).Render()

	golden.HTML(t, "event", got)
	require.Contains(t, got, `<link href="https://aspargesgaarden.no/arrangementer/2026/julemarked" rel="canonical">`)
	require.Contains(t, got, `<meta content="14.–15. november 2026 på Aspargesgården i Tjølling, Larvik: Mer enn 30 utstillere, kafé med hjemmebakst og bålfat på tunet." name="description">`)
	require.Contains(t, got, `href="https://fabnite.com/julemarked"`)
	require.Contains(t, got, "/"+strings.Repeat("a", 64)+"/banner-")
	require.Contains(t, got, "/"+strings.Repeat("b", 64)+"/full-")
	require.Contains(t, got, "Foto: Marianne Ous")
	require.Contains(t, got, `<p class="pb-4 text-xl text-sort">Mer enn 30`)
	require.NotContains(t, got, "Arrangementet er")
}

// A poster sits whole after the opening words and is the share image; the
// banner stays the main photo.
func TestEventPoster(t *testing.T) {
	e := testEvents()[0]
	poster := testPhoto('f', "Plakat: julemarked 14.–15. november")
	e.Poster = &poster

	got := Event(testSite, e, testNow).Render()
	require.Contains(t, got, "/"+strings.Repeat("a", 64)+"/banner-")
	require.Contains(t, got, `alt="Plakat: julemarked 14.–15. november"`)
	require.Less(t, strings.Index(got, "Mer enn 30 utstillere, kafé"), strings.Index(got, `alt="Plakat`), "after the lead")
	require.Regexp(t, `<meta content="https://aspargesgaarden.no/img/v[0-9]+/`+strings.Repeat("f", 64)+`/full-[0-9a-f]{16}-1600.jpg" property="og:image">`, got)
}

// A photo stored before too tall ones were refused has no whole size: as
// poster or further photo it is left out, and the page still renders.
func TestEventSkipsAPhotoWithoutSizes(t *testing.T) {
	e := testEvents()[0]
	tall := testPhoto('9', "For høy")
	tall.Width, tall.Height, tall.Crops = 480, 20000, nil
	e.Poster = &tall
	e.ExtraPhotos = append([]site.Photo{tall}, e.ExtraPhotos...)

	got := Event(testSite, e, testNow).Render()
	require.NotContains(t, got, strings.Repeat("9", 64)+"/full-")
	require.Contains(t, got, `data-gallery="`, "the other photos stay")
}

// Further photos are a gallery with its lightbox; an event without them
// loads no script.
func TestEventGallery(t *testing.T) {
	events := testEvents()
	require.NotEmpty(t, events[0].ExtraPhotos)

	got := Event(testSite, events[0], testNow).Render()
	require.Contains(t, got, `data-gallery="`)
	require.Contains(t, got, "/static/gallery.js")

	events[0].ExtraPhotos = nil
	require.NotContains(t, Event(testSite, events[0], testNow).Render(), "gallery.js")
}

func TestEventWithoutSummaryHasNoLead(t *testing.T) {
	got := Event(testSite, testEvents()[1], testNow).Render()

	require.NotContains(t, got, "text-xl")
	// Search results name its last day too, so it is not read as over after its first.
	require.Contains(t, got, `<title>Takkebakstkurs med Anita Saga – 31. oktober – 29. november 2026 | `)
	require.Contains(t, got, `<meta content="31. oktober – 29. november 2026 på Aspargesgården i Tjølling, Larvik: Invitasjon til takkebakstkurs`)
	require.Contains(t, got, "<strong class=\"font-bold\">Datoer:</strong> 31. oktober, 28. november og 29. november 2026 kl. 10.00–15.00")
}

// A body without a paragraph gives no teaser: the description ends with
// where, not a colon.
func TestEventWithoutProseEndsAtTheVenue(t *testing.T) {
	e := testEvents()[0]
	e.Summary, e.BodyMD = "", "## Program\n\n- Boder\n- Kafé"

	got := Event(testSite, e, testNow).Render()
	require.Contains(t, got, `<meta content="14.–15. november 2026 på Aspargesgården i Tjølling, Larvik" name="description">`)
}

// A past event stays at its address, says it is over and sells nothing.
func TestEventOver(t *testing.T) {
	e := testEvents()[0]

	during := Event(testSite, e, time.Date(2026, 11, 15, 23, 59, 0, 0, testNow.Location())).Render()
	require.NotContains(t, during, "Arrangementet er over")
	require.Contains(t, during, "fabnite.com/julemarked")

	after := Event(testSite, e, time.Date(2026, 11, 16, 0, 0, 0, 0, testNow.Location())).Render()
	require.Contains(t, after, "Arrangementet er over.")
	require.NotContains(t, after, "fabnite.com/julemarked")
	require.Contains(t, after, "Gratis inngang", "the price stays for the record")
}

// The admin previews drafts that break every publish rule.
func TestEventDraftPreview(t *testing.T) {
	empty := Event(testSite, site.Event{}, testNow).Render()
	require.Contains(t, empty, "<h1")
	require.NotContains(t, empty, "<picture>")

	undated := Event(testSite, site.Event{Title: "Kladd", TicketURL: "https://fabnite.com/kladd"}, testNow).Render()
	require.NotContains(t, undated, "Arrangementet er over")
	require.Contains(t, undated, "fabnite.com/kladd")

	undescribed := testPhoto('a', "")
	got := Event(testSite, site.Event{Title: "Kladd", MainPhoto: &undescribed, ExtraPhotos: []site.Photo{undescribed}}, testNow).Render()
	require.Equal(t, 2, strings.Count(got, `alt="`+fallbackAlt+`"`))

	// An end typed before the start would be a run from year 1: a node a day.
	preview := testSite
	preview.Preview = true
	endOnly := site.Event{Title: "Kladd", End: site.Date{Year: 2026, Month: 11, Day: 15}}
	require.NotContains(t, Event(preview, endOnly, testNow).Render(), "application/ld+json")
}

func TestEventCancelled(t *testing.T) {
	e := testEvents()[0]
	e.Cancelled = true

	got := Event(testSite, e, testNow).Render()
	require.Contains(t, got, "Arrangementet er avlyst.")
	require.NotContains(t, got, "fabnite.com/julemarked")
	require.Equal(t, 1, strings.Count(got, "Arrangementet er"))

	// Search results show the head, not the page's notice.
	require.Contains(t, got, "<title>Avlyst: Julemarked på Aspargesgården – 14.–15. november 2026 | Aspargesgården</title>")
	require.Contains(t, got, `<meta content="Avlyst. 14.–15. november 2026 på Aspargesgården i Tjølling, Larvik: `)
}
