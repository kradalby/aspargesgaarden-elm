package pages

import (
	"testing"

	"github.com/kradalby/kra/golden"
	"github.com/stretchr/testify/require"
)

func TestNotFound(t *testing.T) {
	got := NotFound(testSite).Render()

	golden.HTML(t, "notfound", got)
	require.NotContains(t, got, `rel="canonical"`)
}
