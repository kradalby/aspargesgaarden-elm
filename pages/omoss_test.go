package pages

import (
	"testing"

	"github.com/kradalby/kra/golden"
)

func TestOmOss(t *testing.T) {
	golden.HTML(t, "omoss", OmOss(testSite).Render())
}
