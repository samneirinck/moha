package robotmap

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
)

const maxMapImageSide = 1200

// EncodePNG renders a saved frame at the given rotation.
func EncodePNG(f Frame, angle int) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, renderSavedMap(f, angle)); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

var savedMapPalette = color.Palette{
	color.NRGBA{}, color.NRGBA{49, 62, 81, 255}, color.NRGBA{209, 222, 230, 255},
	color.NRGBA{128, 184, 235, 255}, color.NRGBA{246, 188, 138, 255}, color.NRGBA{145, 204, 165, 255},
	color.NRGBA{198, 168, 228, 255}, color.NRGBA{238, 166, 181, 255}, color.NRGBA{123, 200, 196, 255}, color.NRGBA{236, 216, 133, 255},
}

const (
	mapWall  byte = 255
	mapFloor byte = 254
)

// Cell classes share the original segment IDs between PNG and Valetudo.
func mapCell(pixel, layout byte) byte {
	var room byte
	switch layout {
	case 'B':
		room = pixel >> 2
		switch room {
		case 63:
			return mapWall
		case 62:
			return mapFloor
		case 61:
			return 0
		case 0:
			if pixel == 2 {
				return mapWall
			}
			if pixel != 0 {
				return mapFloor
			}
		}
	case 'C':
		room = pixel & 31
		wall := (pixel >> 5) & 3
		if room != 0 && wall != 0 {
			return mapWall
		}
		if room == 31 {
			return mapFloor
		}
	default:
		if pixel&128 != 0 {
			return mapWall
		}
		room = pixel & 63
	}
	return room
}

func mapColorIndex(pixel, layout byte) uint8 {
	switch cell := mapCell(pixel, layout); cell {
	case 0:
		return 0
	case mapWall:
		return 1
	case mapFloor:
		return 2
	default:
		return 3 + (cell-1)%7
	}
}

func (f Frame) rotatedSize(angle int) (int, int) {
	if angle == 90 || angle == 270 {
		return f.height, f.width
	}
	return f.width, f.height
}

// Return a source pixel from top-left, rotated output grid coordinates.
func (f Frame) rotatedPixel(x, y, height, angle int) byte {
	ry := height - 1 - y
	sx, sy := x, ry
	switch angle {
	case 90:
		sx, sy = ry, f.height-1-x
	case 180:
		sx, sy = f.width-1-x, f.height-1-ry
	case 270:
		sx, sy = f.width-1-ry, x
	}
	return f.pixels[sy*f.width+sx]
}

func renderSavedMap(f Frame, angle int) *image.Paletted {
	rw, rh := f.rotatedSize(angle)
	// Keep the published image bounded, using the original aspect ratio.
	w, h := rw*2, rh*2
	if side := max(w, h); side > maxMapImageSide {
		w = max(1, w*maxMapImageSide/side)
		h = max(1, h*maxMapImageSide/side)
	}
	img := image.NewPaletted(image.Rect(0, 0, w, h), savedMapPalette)
	var colors [256]uint8
	for p := range colors {
		colors[p] = mapColorIndex(byte(p), f.layout)
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Pix[y*img.Stride+x] = colors[f.rotatedPixel(x*rw/w, y*rh/h, rh, angle)]
		}
	}
	return img
}
