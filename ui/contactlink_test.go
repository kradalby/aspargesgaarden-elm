package ui

import (
	"testing"

	"github.com/kradalby/kra/golden"
)

func TestContactLink(t *testing.T) {
	golden.HTML(t, "contactlink", ContactLink().Render())
}
