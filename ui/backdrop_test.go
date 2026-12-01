package ui

import (
	"testing"

	"github.com/kradalby/kra/golden"
)

func TestBackdrop(t *testing.T) {
	golden.HTML(t, "backdrop", Backdrop("Aspargesgården", testPhoto()).Render())
}
