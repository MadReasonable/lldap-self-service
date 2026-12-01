package avatar

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/MadReasonable/lldap-self-service/internal/testkit"
)

// withOrientation inserts an EXIF segment carrying orientation o after the
// JPEG's start marker, as a camera writes it.
func withOrientation(data []byte, o byte) []byte {
	tiff := []byte{
		'M', 'M', 0, 42, 0, 0, 0, 8, // big-endian TIFF, first directory at 8
		0, 1, // one entry
		0x01, 0x12, 0, 3, 0, 0, 0, 1, 0, o, 0, 0, // orientation, SHORT, count 1
		0, 0, 0, 0, // no next directory
	}
	payload := append([]byte("Exif\x00\x00"), tiff...)
	n := len(payload) + 2
	segment := append([]byte{0xFF, 0xE1, byte(n >> 8), byte(n)}, payload...)
	out := append([]byte{}, data[:2]...)
	out = append(out, segment...)
	return append(out, data[2:]...)
}

func isRed(c color.Color) bool  { r, _, b, _ := c.RGBA(); return r > 0xC000 && b < 0x4000 }
func isBlue(c color.Color) bool { r, _, b, _ := c.RGBA(); return b > 0xC000 && r < 0x4000 }

func TestAvatarScaledToFit(t *testing.T) {
	for _, tc := range []struct{ w, h, wantW, wantH int }{
		{2000, 1000, 512, 256}, // wide: scaled to the limit, shape kept
		{600, 1200, 256, 512},  // tall
		{200, 100, 200, 100},   // small: never enlarged
	} {
		out, err := Prepare(testkit.JPEG(t, testkit.Photo(tc.w, tc.h)))
		if err != nil {
			t.Fatalf("%dx%d: %v", tc.w, tc.h, err)
		}
		b := testkit.Decoded(t, out).Bounds()
		if b.Dx() != tc.wantW || b.Dy() != tc.wantH {
			t.Errorf("%dx%d became %dx%d, want %dx%d", tc.w, tc.h, b.Dx(), b.Dy(), tc.wantW, tc.wantH)
		}
	}
}

func TestAvatarFromPNG(t *testing.T) {
	var b bytes.Buffer
	img := image.NewRGBA(image.Rect(0, 0, 40, 40)) // fully transparent
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	out, err := Prepare(b.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	// JPEG has no transparency; the clear PNG becomes white, not black.
	if r, g, bl, _ := testkit.Decoded(t, out).At(20, 20).RGBA(); r < 0xF000 || g < 0xF000 || bl < 0xF000 {
		t.Errorf("a transparent PNG became %x %x %x, want white", r, g, bl)
	}
}

// A phone stores a portrait photo on its side and records the turn in EXIF.
// The photo here is red on the left, blue on the right.
func TestAvatarOrientation(t *testing.T) {
	photo := testkit.JPEG(t, testkit.Photo(200, 100))
	for _, tc := range []struct {
		o            byte
		w, h         int
		redX, redY   int // a point that should be red in the result
		blueX, blueY int
	}{
		{1, 200, 100, 20, 50, 180, 50},
		{3, 200, 100, 180, 50, 20, 50}, // upside down: red moves to the right
		{6, 100, 200, 50, 20, 50, 180}, // quarter turn right: the left edge becomes the top
		{8, 100, 200, 50, 180, 50, 20}, // quarter turn left: the left edge becomes the bottom
	} {
		out, err := Prepare(withOrientation(photo, tc.o))
		if err != nil {
			t.Fatalf("orientation %d: %v", tc.o, err)
		}
		img := testkit.Decoded(t, out)
		if b := img.Bounds(); b.Dx() != tc.w || b.Dy() != tc.h {
			t.Errorf("orientation %d: %dx%d, want %dx%d", tc.o, b.Dx(), b.Dy(), tc.w, tc.h)
			continue
		}
		if !isRed(img.At(tc.redX, tc.redY)) || !isBlue(img.At(tc.blueX, tc.blueY)) {
			t.Errorf("orientation %d: red and blue are not where an upright photo has them", tc.o)
		}
	}
	if o := exifOrientation(photo); o != 1 {
		t.Errorf("a JPEG with no EXIF has orientation %d, want 1", o)
	}
	// The EXIF segment is 38 bytes long; this ends in the middle of it.
	if o := exifOrientation(withOrientation(photo, 6)[:24]); o != 1 {
		t.Errorf("a cut-off EXIF segment gave orientation %d, want 1", o)
	}
}

func TestAvatarRefused(t *testing.T) {
	for name, data := range map[string][]byte{
		"text":      []byte("not an image"),
		"gif":       []byte("GIF89a\x01\x00\x01\x00\x00\x00\x00;"),
		"empty":     {},
		"truncated": testkit.JPEG(t, testkit.Photo(100, 100))[:60],
	} {
		if _, err := Prepare(data); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
