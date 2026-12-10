package images

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/require"
)

// A first failure must show as an increase from zero.
func TestCountersStartAtZero(t *testing.T) {
	require.Equal(t, len(kinds), testutil.CollectAndCount(metricBuildErrors))
	require.Equal(t, len(kinds)*len(formats), testutil.CollectAndCount(metricBuilt))
}
