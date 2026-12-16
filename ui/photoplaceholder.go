package ui

import (
	"github.com/chasefleming/elem-go"
	"github.com/chasefleming/elem-go/attrs"
)

// pictureOrPlaceholder is Picture, or a plain tinted box where a list has
// no sizes of a photo to show: a draft without one in the admin's preview,
// or an old photo with none of the kind the list draws.
func pictureOrPlaceholder(p PictureProps) elem.Node {
	if len(p.Photo.Variants) == 0 {
		return elem.Div(attrs.Props{attrs.Class: cls(p.Class, "aspect-4/5 bg-brown/20"), attrs.AriaHidden: "true"})
	}

	return Picture(p)
}
