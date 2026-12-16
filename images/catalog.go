package images

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"slices"
)

var shaRE = regexp.MustCompile(`^[0-9a-f]{64}$`)

// maxSide is the most pixels a WebP or AVIF file may have on a side; JPEG
// allows 65535.
const maxSide = 16383

// Photo is what this package needs to know about one photo row.
type Photo struct {
	SHA256 string // of the original; also its file name
	MIME   string // as Intake returned it
	// Upright size, as Intake returned it. Crops are in this frame.
	Width, Height int
	// The current crop per kind. Full is implicit and never listed.
	Crops map[Kind]Rect
	// Key names the photo's variants; see Key.
	Key Key
}

// Catalog is the database's view of photos: the source of truth for which
// photos and crops exist, and so for which files may exist.
type Catalog interface {
	// Photo returns the photo whose original has this sha256, or an error
	// wrapping ErrNotFound.
	Photo(ctx context.Context, sha256 string) (Photo, error)
	// Hold runs fn on the photo as Photo returns it, and no change to the
	// catalogue commits until fn returns.
	Hold(ctx context.Context, sha256 string, fn func(Photo) error) error
	// Photos returns every photo; Run builds what they miss at start.
	Photos(ctx context.Context) ([]Photo, error)
	// Storing is told before an upload's files go into place, so that a
	// crash before its row is written leaves a record (see Forgotten).
	Storing(ctx context.Context, sha256 string) error
	// Forgotten is told that a photo it does not have has lost its files,
	// so it need not name that photo again.
	Forgotten(ctx context.Context, sha256 string) error
}

// group is the variants of one kind of one photo: one decode, many files.
type group struct {
	kind  Kind
	rect  Rect
	specs []VariantSpec // in formats order, then by width
}

// height is the pixel height of a variant w pixels wide cut from r.
func (k Kind) height(r Rect, w int) int {
	an, ad := k.aspect()
	if an == 0 {
		return int(math.Round(float64(w) * float64(r.H) / float64(r.W)))
	}

	return w * ad / an
}

// groups lists the variants a photo should have, Full first because the
// admin preview shows it; a photo too narrow for Full has none, one too
// tall for any of its sizes has no Full. A kind never shows more of the
// photo than its crop.
func groups(p Photo) []group {
	if !shaRE.MatchString(p.SHA256) {
		return nil
	}

	var out []group

	for _, k := range []Kind{Full, Card, Banner, Share} {
		var r Rect

		stored, ok := p.Crops[k]

		switch {
		case k == Full:
			var err error
			if r, err = DefaultCrop(Full, p.Width, p.Height); err != nil {
				return nil
			}
		case ok:
			if !stored.Within(p.Width, p.Height) {
				continue
			}

			// The build cuts the kind's height at the crop's width from its
			// top. Where that would pass its bottom, the slack's short side
			// or a crop older rules allowed, the shape is cut from inside it
			// instead. The window, not the crop, names the files (Key.id),
			// so bytes and name change together.
			r = stored
			if ValidateCrop(k, p.Width, p.Height, stored) != nil || k.height(stored, stored.W) > stored.H {
				r = CentredCrop(k, stored.W, stored.H)
				r.X, r.Y = r.X+stored.X, r.Y+stored.Y
			}

			// Share's fixed size would overflow a narrower window.
			if k == Share && r.W < shareWidth {
				continue
			}
		case k == Share:
			// Fixed size, never upscaled: no crop, no share image.
			continue
		default:
			// No crop chosen, most often because the photo is under the
			// kind's MinWidth: its centred crop, soft, still has the shape
			// the page draws, where the whole photo would not.
			r = CentredCrop(k, p.Width, p.Height)
		}

		g := group{kind: k, rect: r}
		ws, fs := rungs(r.W), formats
		if k == Share {
			ws, fs = []int{shareWidth}, []Format{JPEG}
		}

		// Every format must exist at every width a page offers, and have a row.
		ws = slices.DeleteFunc(ws, func(w int) bool { h := k.height(r, w); return h > maxSide || h < 1 })

		id := p.Key.id(p.SHA256, k, r) // a hash: once per group, not per file
		for _, f := range fs {
			for _, w := range ws {
				g.specs = append(g.specs, VariantSpec{Photo: p.SHA256, Kind: k, Crop: id, Width: w, Format: f})
			}
		}

		if len(g.specs) > 0 {
			out = append(out, g)
		}
	}

	return out
}

// Expected lists every variant a photo should have.
func Expected(p Photo) []VariantSpec {
	var out []VariantSpec
	for _, g := range groups(p) {
		out = append(out, g.specs...)
	}

	return out
}

// RefFor builds the Ref a page uses to show photo p as kind k. It needs no
// files: names are derived, and the worker builds what is missing.
func RefFor(p Photo, k Kind) (Ref, error) {
	return refFor(p, k, VariantSpec.URL)
}

func refFor(p Photo, k Kind, url func(VariantSpec) string) (Ref, error) {
	for _, g := range groups(p) {
		if g.kind != k {
			continue
		}

		var ref Ref
		for _, s := range g.specs {
			ref.Variants = append(ref.Variants, Variant{Format: s.Format, Width: s.Width, URL: url(s)})
			if s.Width > ref.Width {
				ref.Width, ref.Height = s.Width, k.height(g.rect, s.Width)
			}
		}

		return ref, nil
	}

	return Ref{}, fmt.Errorf("photo %s has no %s variants: %w", p.SHA256, k, ErrNotFound)
}
