package booking

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/kradalby/asparges/site"
)

// The rule over random bookings near a DST change, each a week's window
// with bookings reaching past both its ends.
func TestTakenProperties(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))

	for range 20_000 {
		anchor := day([]string{"2027-03-26", "2027-10-29"}[r.IntN(2)])
		first, last := anchor.AddDays(-2), anchor.AddDays(5)
		spans := randomSpans(r, anchor, 1+r.IntN(6))
		got := taken(spans, first, last)

		fail := func(format string, args ...any) {
			t.Helper()
			t.Fatalf("%s\nbookings: %s\ntaken: %v", fmt.Sprintf(format, args...), show(spans), got)
		}

		for d := range got {
			if d.Before(first) || d.After(last) {
				fail("%s is outside the window", d)
			}

			if !touched(spans, d) {
				fail("%s is taken by no booking on it", d)
			}
		}

		shuffled := append([]span(nil), spans...)
		r.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })

		if !maps.Equal(got, taken(shuffled, first, last)) {
			fail("another order gives %v", taken(shuffled, first, last))
		}

		more := append(append([]span(nil), spans...), randomSpans(r, anchor, 1)...)
		for d := range got {
			if !taken(more, first, last)[d] {
				fail("adding %s frees %s", show(more[len(more)-1:]), d)
			}
		}

		for _, s := range spans {
			inside := !site.DateOf(s.start.In(site.Oslo)).Before(first) && !site.DateOf(s.end.In(site.Oslo)).After(last)
			if inside && s.end.Sub(s.start) >= Long && !takesOne(got, s) {
				fail("%s takes none of its days", show([]span{s}))
			}
		}

		wide := taken(spans, first.AddDays(-3), last.AddDays(3))
		maps.DeleteFunc(wide, func(d site.Date, _ bool) bool { return d.Before(first) || d.After(last) })

		if !maps.Equal(got, wide) {
			fail("a wider window gives %v", wide)
		}
	}
}

// randomSpans are n bookings of up to 40 hours from three days before
// anchor to a week after, in half hours, a third of them starting where
// the one before ends.
func randomSpans(r *rand.Rand, anchor site.Date, n int) []span {
	from := midnight(anchor, -3)

	out := make([]span, n)
	for i := range out {
		start := from.Add(time.Duration(r.IntN(10*48)) * 30 * time.Minute)
		if i > 0 && r.IntN(3) == 0 {
			start = out[i-1].end
		}

		out[i] = span{start, start.Add(time.Duration(r.IntN(81)) * 30 * time.Minute)}
	}

	return out
}

func touched(spans []span, d site.Date) bool {
	for _, s := range spans {
		if s.start.Before(midnight(d, 1)) && midnight(d, 0).Before(s.end) {
			return true
		}
	}

	return false
}

func takesOne(days Days, s span) bool {
	for d := site.DateOf(s.start.In(site.Oslo)); midnight(d, 0).Before(s.end); d = next(d) {
		if days[d] {
			return true
		}
	}

	return false
}

func show(spans []span) string {
	var b strings.Builder
	for _, s := range spans {
		fmt.Fprintf(&b, " %s–%s", s.start.In(site.Oslo).Format("Mon 02 Jan 15:04"), s.end.In(site.Oslo).Format("Mon 02 Jan 15:04"))
	}

	return b.String()
}
