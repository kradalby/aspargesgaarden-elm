package images

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

// A first failure must show as an increase from zero.
func TestCountersStartAtZero(t *testing.T) {
	require.Equal(t, len(kinds), testutil.CollectAndCount(metricBuildErrors))
	require.Equal(t, len(kinds)*len(formats), testutil.CollectAndCount(metricBuilt))
}

// Only a stored photo can be missing from a page: a refused upload is the
// admin's answer, not a build error. Not parallel, as the counter is shared.
func TestBuildErrorsCountStoredPhotosOnly(t *testing.T) {
	count := func() (n float64) {
		for _, k := range kinds {
			n += testutil.ToFloat64(metricBuildErrors.WithLabelValues(string(k)))
		}

		return n
	}
	cat := newFakeCatalog()
	s := newTestStore(t, cat)

	b, err := os.ReadFile(fixture(t, "truncated.jpg"))
	require.NoError(t, err)

	before := count()
	_, err = s.Intake(t.Context(), bytes.NewReader(b), recorded)
	require.ErrorIs(t, err, ErrBroken)
	require.InDelta(t, before, count(), 0)

	p := Photo{SHA256: testSHA, MIME: "image/jpeg", Width: 1200, Height: 800}
	orig := s.originalPath(p.SHA256, p.MIME)
	require.NoError(t, os.MkdirAll(filepath.Dir(orig), dirPerm))
	require.NoError(t, os.WriteFile(orig, b, 0o600))
	cat.put(p)
	s.Enqueue(p.SHA256)
	require.True(t, s.step(t.Context()))
	require.Greater(t, count(), before)
}
