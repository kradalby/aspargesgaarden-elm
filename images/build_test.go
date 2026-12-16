package images

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// photoFromFixture describes a fixture as the catalogue would after Intake.
func photoFromFixture(t *testing.T, v *vips, name string, crops map[Kind]Rect) (Photo, string) {
	t.Helper()

	path := fixture(t, name)
	b, err := os.ReadFile(path)
	require.NoError(t, err)

	sum := sha256.Sum256(b)
	p := Photo{SHA256: hex.EncodeToString(sum[:]), MIME: sniff(b), Crops: crops}

	hdr, err := v.preflight(context.Background(), path, p.MIME)
	require.NoError(t, err)

	p.Width, p.Height = hdr.width, hdr.height

	return p, path
}

func buildAll(t *testing.T, v *vips, p Photo, orig, out string, only ...Kind) []string {
	t.Helper()

	var files []string
	for _, g := range groups(p) {
		if len(only) > 0 && g.kind != only[0] {
			continue
		}

		dst := func(s VariantSpec) string { return filepath.Join(out, s.Path()) }
		require.NoError(t, v.build(context.Background(), p, orig, g, g.specs, dst), g.kind)

		for _, s := range g.specs {
			require.FileExists(t, dst(s))
			files = append(files, dst(s))
		}
	}

	return files
}

func near(t *testing.T, got color.NRGBA, want [3]uint8, what string) {
	t.Helper()

	g := [3]uint8{got.R, got.G, got.B}
	for i := range 3 {
		require.InDelta(t, want[i], g[i], 12, "%s: got %v want %v", what, g, want)
	}
}

// TestBuildUpright cuts the manifest's example card from every accepted
// fixture: whatever the orientation, colour space or format, the markers
// must land where they are in the upright sRGB scene.
func TestBuildUpright(t *testing.T) {
	t.Parallel()
	v := newTestVips(t)

	for _, name := range []string{
		"upright.jpg", "orient2.jpg", "orient3.jpg", "orient4.jpg",
		"orient5.jpg", "orient6.jpg", "orient7.jpg", "orient8.jpg",
		"rotated.heic", "p3.jpg", "gps.jpg", "cmyk.jpg", "alpha.png",
		"rgb16.png", "upright.webp", "orient6.webp",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p, orig := photoFromFixture(t, v, name, map[Kind]Rect{Card: exampleCrop})
			files := buildAll(t, v, p, orig, t.TempDir(), Card)
			require.Len(t, files, 3)

			for _, f := range files {
				img := look(t, f)
				require.Equal(t, image.Rect(0, 0, 480, 600), img.Bounds(), f)

				// The built-in CMYK profile shifts colours; geometry is enough.
				if name == "cmyk.jpg" {
					continue
				}

				near(t, at(img, 180, 170), [3]uint8{255, 0, 255}, f+" magenta")
				near(t, at(img, 410, 550), [3]uint8{255, 255, 0}, f+" yellow")
				near(t, at(img, 410, 4), [3]uint8{0, 255, 0}, f+" green")
			}
		})
	}
}

func TestBuildAlpha(t *testing.T) {
	t.Parallel()
	v := newTestVips(t)
	p, orig := photoFromFixture(t, v, "alpha.png", map[Kind]Rect{Card: exampleCrop})

	for _, f := range buildAll(t, v, p, orig, t.TempDir(), Card) {
		// (10,250) is inside the transparent hole.
		px := at(look(t, f), 10, 250)
		if filepath.Ext(f) == ".jpg" {
			near(t, px, [3]uint8{255, 255, 255}, f+" flattened on white")
			continue
		}

		require.LessOrEqual(t, px.A, uint8(8), "%s keeps the hole transparent", f)
	}
}

// TestBuildStripsMetadata builds every kind of each fixture with planted
// metadata, in every container an upload brings it in: no output may carry
// EXIF, XMP, IPTC, an ICC profile or a gain map, by vips's fields and by
// the bytes themselves.
func TestBuildStripsMetadata(t *testing.T) {
	t.Parallel()
	v := newTestVips(t)

	crops := map[Kind]Rect{}
	for _, k := range CropKinds {
		r, err := DefaultCrop(k, 1200, 800)
		require.NoError(t, err)

		crops[k] = r
	}

	// Planted by testdata/gen.sh: EXIF Make, XMP GPS, IPTC city, the XMP
	// namespace, the MPF segment that holds an Ultra HDR gain map.
	needles := []string{"SpikeCam", "59,54.834N", "Oslo", "http://ns.adobe.com/xap", "MPF\x00"}

	tests := []struct {
		file    string
		planted []string // needles the fixture carries
	}{
		{"gps.jpg", []string{"SpikeCam", "59,54.834N", "Oslo", "http://ns.adobe.com/xap"}},
		{"gps.heic", []string{"SpikeCam", "59,54.834N"}},
		{"gps.png", []string{"SpikeCam", "59,54.834N"}},
		{"uhdr.jpg", []string{"SpikeCam", "59,54.834N", "Oslo", "http://ns.adobe.com/xap", "MPF\x00"}},
	}
	for _, tt := range tests {
		t.Run(tt.file, func(t *testing.T) {
			t.Parallel()
			p, orig := photoFromFixture(t, v, tt.file, crops)

			b, err := os.ReadFile(orig)
			require.NoError(t, err)

			for _, n := range tt.planted {
				require.Contains(t, string(b), n, "the fixture must carry it")
			}

			files := buildAll(t, v, p, orig, t.TempDir())
			require.Len(t, files, len(Expected(p)))

			for _, f := range files {
				for _, field := range []string{"exif-data", "xmp-data", "iptc-data", "icc-profile-data", "gainmap-data"} {
					require.False(t, hasField(t, f, field), "%s still has %s", f, field)
				}

				out, err := os.ReadFile(f)
				require.NoError(t, err)

				for _, n := range needles {
					require.NotContains(t, string(out), n, f)
				}
			}
		})
	}
}

func TestBuildSizes(t *testing.T) {
	t.Parallel()
	v := newTestVips(t)
	crops := map[Kind]Rect{
		Banner: {X: 0, Y: 62, W: 1200, H: 675},
		Share:  {X: 0, Y: 85, W: 1200, H: 630},
		// Between rungs and odd: its top rung is the crop's own pixels.
		Card: {X: 99, Y: 25, W: 601, H: 751},
	}
	p, orig := photoFromFixture(t, v, "upright.jpg", crops)
	require.Contains(t, Expected(p), VariantSpec{Photo: p.SHA256, Kind: Card, Crop: p.Key.id(p.SHA256, Card, crops[Card]), Width: 601, Format: AVIF})

	out := t.TempDir()
	buildAll(t, v, p, orig, out)

	for _, s := range Expected(p) {
		w, h := dims(t, filepath.Join(out, s.Path()))
		require.Equal(t, s.Width, w, s.Name())

		var r Rect
		if s.Kind == Full {
			r = Rect{W: 1200, H: 800}
		} else {
			r = crops[s.Kind]
		}

		require.InDelta(t, s.Kind.height(r, s.Width), h, 1, s.Name())
	}
}

// A crop a little short of its shape and as wide as the photo, so its own
// top rung: every file is cut from inside it, where the exact shape would
// take rows from around it.
func TestBuildNeverPastTheCrop(t *testing.T) {
	t.Parallel()
	v := newTestVips(t)

	for _, tt := range []struct {
		kind Kind
		w, h int
		crop Rect
	}{
		{Card, 600, 1000, Rect{X: 0, Y: 200, W: 600, H: 744}},
		{Banner, 900, 1000, Rect{X: 0, Y: 300, W: 900, H: 502}},
	} {
		t.Run(string(tt.kind), func(t *testing.T) {
			t.Parallel()
			require.NoError(t, ValidateCrop(tt.kind, tt.w, tt.h, tt.crop))

			// White inside the crop, red around it.
			inside := image.Rect(tt.crop.X, tt.crop.Y, tt.crop.X+tt.crop.W, tt.crop.Y+tt.crop.H)
			img := image.NewNRGBA(image.Rect(0, 0, tt.w, tt.h))
			for y := range tt.h {
				for x := range tt.w {
					c := color.NRGBA{255, 0, 0, 255}
					if image.Pt(x, y).In(inside) {
						c = color.NRGBA{255, 255, 255, 255}
					}

					img.SetNRGBA(x, y, c)
				}
			}

			orig := filepath.Join(t.TempDir(), "marked.png")
			f, err := os.Create(orig)
			require.NoError(t, err)
			require.NoError(t, png.Encode(f, img))
			require.NoError(t, f.Close())

			p := Photo{SHA256: testSHA, MIME: "image/png", Width: tt.w, Height: tt.h, Crops: map[Kind]Rect{tt.kind: tt.crop}}
			for _, f := range buildAll(t, v, p, orig, t.TempDir(), tt.kind) {
				out := look(t, f)
				b := out.Bounds()
				for _, pt := range []image.Point{{b.Dx() / 2, 0}, {b.Dx() / 2, b.Dy() - 1}, {0, b.Dy() / 2}, {b.Dx() - 1, b.Dy() / 2}} {
					require.Greater(t, int(at(out, pt.X, pt.Y).G), 200, "%s at %v is outside the crop", f, pt)
				}
			}
		})
	}
}

// A crop under the ladder's first step is the crop at its own pixels: the
// magenta marker on top, the grey under it, nothing of the frame around.
func TestBuildNarrowCrop(t *testing.T) {
	t.Parallel()
	v := newTestVips(t)
	crop := Rect{X: 800, Y: 240, W: 160, H: 200}
	p, orig := photoFromFixture(t, v, "upright.jpg", map[Kind]Rect{Card: crop})

	out := t.TempDir()
	files := buildAll(t, v, p, orig, out, Card)
	require.Len(t, files, len(formats))

	for _, f := range files {
		w, h := dims(t, f)
		require.Equal(t, [2]int{160, 200}, [2]int{w, h}, f)

		img := look(t, f)
		require.InDelta(t, 255, int(at(img, 80, 40).R), 12, f)
		require.InDelta(t, 255, int(at(img, 80, 40).B), 12, f)
		require.InDelta(t, 0, int(at(img, 80, 40).G), 12, f)
		require.Less(t, int(at(img, 80, 190).B), 160, f)
	}
}

// A photo taller than WebP and AVIF allow at its own width still gets every
// size it lists, in every format.
func TestBuildTall(t *testing.T) {
	t.Parallel()
	v := newTestVips(t)

	orig := filepath.Join(t.TempDir(), "tall.png")
	out, err := exec.Command("vips", "black", orig, "1000", "17000").CombinedOutput()
	require.NoError(t, err, string(out))

	hdr, err := v.preflight(t.Context(), orig, "image/png")
	require.NoError(t, err)

	p := Photo{SHA256: testSHA, MIME: "image/png", Width: hdr.width, Height: hdr.height}
	require.Len(t, buildAll(t, v, p, orig, t.TempDir(), Full), 6)
}

func TestBuildLeavesNothingOnFailure(t *testing.T) {
	v := newTestVips(t)
	p := Photo{SHA256: testSHA, MIME: "image/jpeg", Width: 1200, Height: 800, Crops: map[Kind]Rect{Card: exampleCrop}}
	out := t.TempDir()

	g := groups(p)[1]
	require.Equal(t, Card, g.kind)

	err := v.build(context.Background(), p, fixture(t, "truncated.jpg"), g, g.specs,
		func(s VariantSpec) string { return filepath.Join(out, s.Path()) })
	require.ErrorIs(t, err, ErrBroken)

	entries, err := os.ReadDir(out)
	require.NoError(t, err)
	require.Empty(t, entries)

	entries, err = os.ReadDir(v.tmp)
	require.NoError(t, err)
	require.Empty(t, entries, "work files are removed")
}

// A file has the same bytes whichever path built it: the upload's preview,
// or the worker after a restore without variants/.
func TestBuildSameBytesEveryPath(t *testing.T) {
	t.Parallel()
	cat := newFakeCatalog()
	s := newTestStore(t, cat)

	// Wider than the preview, and detailed, so the master's size shows.
	path := filepath.Join(t.TempDir(), "noise.jpg")
	out, err := exec.Command("vips", "gaussnoise", path, "2400", "1600", "--seed", "1").CombinedOutput()
	require.NoError(t, err, string(out))

	f, err := os.Open(path)
	require.NoError(t, err)
	defer f.Close()

	o, err := s.Intake(t.Context(), f, recorded)
	require.NoError(t, err)

	p := photoOf(o)
	cat.put(p)

	pv, ok := previewSpec(p)
	require.True(t, ok)

	upload, err := os.ReadFile(s.path(pv))
	require.NoError(t, err)

	require.NoError(t, os.RemoveAll(s.photoDir(p.SHA256)))
	require.NoError(t, s.prepare(t.Context(), p.SHA256))

	rebuilt, err := os.ReadFile(s.path(pv))
	require.NoError(t, err)
	require.Equal(t, upload, rebuilt)
}
