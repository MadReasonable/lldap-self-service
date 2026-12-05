// Package avatar turns an uploaded photo into what LLDAP stores as a user's
// avatar: a JPEG, upright, scaled to fit 512 pixels a side.
package avatar

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png" // lets image.Decode read PNG uploads

	"golang.org/x/image/draw"
)

// LLDAP's avatar attribute is a JPEG. An upload may be a JPEG or PNG of any
// size a phone produces, so the service scales it to fit a square of
// avatarSide pixels, turns it the way its EXIF orientation says, and stores
// that as a JPEG.
const (
	MaxBytes        = 10 << 20   // an upload larger than this is an error, unread
	maxAvatarPixels = 50_000_000 // decoding takes memory in proportion to this
	avatarSide      = 512
	avatarQuality   = 85
)

// Error is an upload the service will not use; its text is shown beside the
// field.
type Error string

func (e Error) Error() string { return string(e) }

// Check reads only the upload's header, so it is cheap enough to run before
// the signup limits are counted.
func Check(data []byte) error {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") {
		return Error("Choose a JPEG or PNG photo.")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width*cfg.Height > maxAvatarPixels {
		return Error("That photo is too large. Choose a smaller one.")
	}
	return nil
}

// Prepare turns an upload into the JPEG stored in LLDAP.
func Prepare(data []byte) ([]byte, error) {
	if err := Check(data); err != nil {
		return nil, err
	}
	src, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, Error("That photo could not be read. Choose another.")
	}

	// Fit within the square, keeping the shape, and never enlarge.
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > avatarSide || h > avatarSide {
		if w >= h {
			w, h = avatarSide, max(1, h*avatarSide/w)
		} else {
			w, h = max(1, w*avatarSide/h), avatarSide
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	// JPEG has no transparency, so a PNG's clear areas become white.
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, b, draw.Over, nil)

	if format == "jpeg" {
		dst = orient(dst, exifOrientation(data))
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: avatarQuality}); err != nil {
		return nil, errors.New("encoding the avatar: " + err.Error())
	}
	return out.Bytes(), nil
}

// exifOrientation returns a JPEG's EXIF orientation, 1 to 8, or 1 if it has
// none. Cameras and phones store a photo as the sensor saw it and record
// here how to turn it; Go's decoder does not apply it.
func exifOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 {
		return 1
	}
	for i := 2; i+4 <= len(data); {
		if data[i] != 0xFF {
			return 1
		}
		marker := data[i+1]
		if marker == 0xDA || marker == 0xD9 { // image data or end: no EXIF came first
			return 1
		}
		n := int(data[i+2])<<8 | int(data[i+3])
		if n < 2 || i+2+n > len(data) {
			return 1
		}
		segment := data[i+4 : i+2+n]
		if marker == 0xE1 && len(segment) > 6 && string(segment[:6]) == "Exif\x00\x00" {
			return tiffOrientation(segment[6:])
		}
		i += 2 + n
	}
	return 1
}

// tiffOrientation reads the orientation tag, 0x0112, from the first
// directory of the TIFF data that EXIF wraps.
func tiffOrientation(t []byte) int {
	if len(t) < 8 {
		return 1
	}
	var order binary.ByteOrder
	switch string(t[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 1
	}
	dir := int(order.Uint32(t[4:8]))
	if dir < 8 || dir+2 > len(t) {
		return 1
	}
	entries := int(order.Uint16(t[dir : dir+2]))
	for k := 0; k < entries; k++ {
		e := dir + 2 + 12*k
		if e+12 > len(t) {
			return 1
		}
		if order.Uint16(t[e:e+2]) == 0x0112 {
			if v := int(order.Uint16(t[e+8 : e+10])); v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}

// orient turns and flips img as EXIF orientation o says, so it is stored
// upright.
func orient(img *image.RGBA, o int) *image.RGBA {
	if o < 2 || o > 8 {
		return img
	}
	w, h := img.Bounds().Dx(), img.Bounds().Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w // orientations 5 to 8 swap the sides
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			var sx, sy int
			switch o {
			case 2: // mirrored
				sx, sy = w-1-x, y
			case 3: // upside down
				sx, sy = w-1-x, h-1-y
			case 4: // flipped top to bottom
				sx, sy = x, h-1-y
			case 5: // mirrored, then turned a quarter left
				sx, sy = y, x
			case 6: // needs a quarter turn right
				sx, sy = y, h-1-x
			case 7: // mirrored, then turned a quarter right
				sx, sy = w-1-y, h-1-x
			case 8: // needs a quarter turn left
				sx, sy = w-1-y, x
			}
			dst.SetRGBA(x, y, img.RGBAAt(sx, sy))
		}
	}
	return dst
}
