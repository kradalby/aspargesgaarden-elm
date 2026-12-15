package images

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const testSHA = "3fa91c2e5b8d4f6a7c9e0b1d2f3a4b5c6d7e8f9011223344556677889900aabb"

func TestSpecNames(t *testing.T) {
	r := Rect{X: 700, Y: 150, W: 480, H: 600}
	id := Key("").id(testSHA, Card, r)
	s := VariantSpec{Photo: testSHA, Kind: Card, Crop: id, Width: 480, Format: AVIF}

	v := fmt.Sprintf("v%d", PipelineVersion)
	require.Len(t, id, 16)
	require.Equal(t, v+"/"+testSHA+"/card-"+id+"-480.avif", s.Name())
	require.Equal(t, "/img/"+s.Name(), s.URL())
	require.Equal(t,
		filepath.Join("variants", v, "3f", testSHA, "card-"+id+"-480.avif"),
		s.Path())

	s.Format = JPEG
	require.True(t, strings.HasSuffix(s.URL(), "-480.jpg"), s.URL())
}

const testKey = Key("abcdefghijklmnopqrstuvwxyz")

// A crop's id changes with anything that makes it another picture: the
// rectangle, the kind, the photo; and with the key.
func TestKeyIDChangesWithCrop(t *testing.T) {
	a := Rect{X: 0, Y: 0, W: 800, H: 1000}
	b := a
	b.X = 1
	require.Equal(t, testKey.id(testSHA, Card, a), testKey.id(testSHA, Card, Rect{W: 800, H: 1000}))
	require.NotEqual(t, testKey.id(testSHA, Card, a), testKey.id(testSHA, Card, b))
	require.NotEqual(t, testKey.id(testSHA, Card, a), testKey.id(testSHA, Full, a))
	require.NotEqual(t, testKey.id(testSHA, Card, a), testKey.id(strings.Repeat("0", 64), Card, a))
	require.NotEqual(t, testKey.id(testSHA, Card, a), Key("").id(testSHA, Card, a))
}

func TestParseURLRoundTrip(t *testing.T) {
	crop := testKey.id(testSHA, Banner, Rect{X: 1, Y: 2, W: 1600, H: 900})
	for _, k := range kinds {
		for _, f := range formats {
			for _, w := range widths {
				s := VariantSpec{Photo: testSHA, Kind: k, Crop: crop, Width: w, Format: f}
				got, err := ParseURL(s.URL())
				require.NoError(t, err, s.URL())
				require.Equal(t, s, got)
			}
		}
	}

	// And every name a photo has.
	p := Photo{SHA256: testSHA, Width: 3000, Height: 2000, Key: testKey}
	for _, s := range Expected(p) {
		got, err := ParseURL(s.URL())
		require.NoError(t, err, s.URL())
		require.Equal(t, s, got)
	}
}

func TestParseURLRejects(t *testing.T) {
	good := VariantSpec{Photo: testSHA, Kind: Card, Crop: "0123abcd4567ef89", Width: 800, Format: WebP}.URL()
	_, err := ParseURL(good)
	require.NoError(t, err)

	bad := []string{
		"",
		"/img/",
		strings.Replace(good, fmt.Sprintf("/v%d/", PipelineVersion), fmt.Sprintf("/v%d/", PipelineVersion+1), 1),
		strings.Replace(good, "/v", "/v0", 1),
		strings.Replace(good, "3fa9", "3FA9", 1),
		strings.Replace(good, testSHA, testSHA[:63], 1),
		strings.Replace(good, "card-", "poster-", 1),
		strings.Replace(good, "0123abcd4567ef89", "0123abcd4567ef8", 1),
		strings.Replace(good, "0123abcd4567ef89", "0123abcd", 1),
		strings.Replace(good, "-800.", "-0800.", 1),
		strings.Replace(good, "-800.", "-.", 1),
		strings.Replace(good, ".webp", ".jpeg", 1),
		strings.Replace(good, ".webp", ".png", 1),
		good + "/",
		good + "?x=1",
		strings.Replace(good, "/img/", "/img//", 1),
		strings.Replace(good, "/img/", "/img/../", 1),
		strings.Replace(good, "/img/", "/static/", 1),
	}
	for _, u := range bad {
		_, err := ParseURL(u)
		require.ErrorIs(t, err, ErrNotFound, u)
	}
}
