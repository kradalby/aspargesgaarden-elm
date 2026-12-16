package booking

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kradalby/asparges/site"
)

// The rule over random bookings near a DST change, each a week's window
// with bookings reaching past both its ends, against the rule worked out
// the slow way. The seed is new each run; a failure names it.
func TestTakenProperties(t *testing.T) {
	seed := rand.Uint64()
	r := rand.New(rand.NewPCG(seed, 0))

	for range 20_000 {
		anchor := day([]string{"2027-03-26", "2027-10-29"}[r.IntN(2)])
		first, last := anchor.AddDays(-2), anchor.AddDays(5)
		spans := randomSpans(r, anchor, 1+r.IntN(6))
		got := taken(spans, first, last)

		fail := func(format string, args ...any) {
			t.Helper()
			t.Fatalf("seed %d: %s\nbookings: %s\ntaken: %v", seed, fmt.Sprintf(format, args...), show(spans), got)
		}

		if want := slowTaken(spans, first, last); !maps.Equal(got, want) {
			fail("the rule takes %v", want)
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

// slowTaken is taken's rule counted half hour by half hour, the steps
// randomSpans books in, with no merging or clipping: a day of the window
// is taken when Long of it is in some booking, and a booking of Long that
// has Long of no day to itself takes the day it starts on, if that is in
// the window.
func slowTaken(spans []span, first, last site.Date) Days {
	const slot = 30 * time.Minute

	// cover is how much of day d the spans hold.
	cover := func(d site.Date, spans ...span) time.Duration {
		var c time.Duration

		for at := midnight(d, 0); at.Before(midnight(d, 1)); at = at.Add(slot) {
			if slices.ContainsFunc(spans, func(s span) bool { return !at.Before(s.start) && at.Before(s.end) }) {
				c += slot
			}
		}

		return c
	}

	out := Days{}

	for d := first; !d.After(last); d = d.AddDays(1) {
		if cover(d, spans...) >= Long {
			out[d] = true
		}
	}

	for _, s := range spans {
		start := site.DateOf(s.start.In(site.Oslo))
		if s.end.Sub(s.start) < Long || start.Before(first) || start.After(last) {
			continue
		}

		alone := false
		for d := start; midnight(d, 0).Before(s.end); d = d.AddDays(1) {
			alone = alone || cover(d, s) >= Long
		}

		if !alone {
			out[start] = true
		}
	}

	return out
}

func show(spans []span) string {
	var b strings.Builder
	for _, s := range spans {
		fmt.Fprintf(&b, " %s–%s", s.start.In(site.Oslo).Format("Mon 02 Jan 15:04"), s.end.In(site.Oslo).Format("Mon 02 Jan 15:04"))
	}

	return b.String()
}
