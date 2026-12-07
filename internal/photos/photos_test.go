package photos

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"testing"
)

var (
	red  = color.RGBA{255, 0, 0, 255}
	blue = color.RGBA{0, 0, 255, 255}
)

// halves returns a JPEG of w×h pixels whose first half (the left half
// when wide, the top half when tall) is red and whose second half is blue.
func halves(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := blue
			if (w >= h && x < w/2) || (w < h && y < h/2) {
				c = red
			}
			i := img.PixOffset(x, y)
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func near(c color.Color, want color.RGBA) bool {
	r, g, b, _ := c.RGBA()
	d := func(x uint32, y uint8) bool { return int(x>>8)-int(y) < 40 && int(y)-int(x>>8) < 40 }
	return d(r, want.R) && d(g, want.G) && d(b, want.B)
}

func TestProcessSizes(t *testing.T) {
	cases := []struct{ w, h, tw, th int }{
		{2048, 1024, 512, 256},
		{1024, 2048, 256, 512},
		{2048, 2048, 512, 512},
		{1000, 750, 512, 384},
		{513, 100, 512, 100},
		{300, 200, 300, 200}, // never enlarged
		{512, 512, 512, 512},
		{2048, 3, 512, 1}, // 0.75 rounds to 1
		{3, 2048, 1, 512},
		{1, 1, 1, 1},
	}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%dx%d", c.w, c.h), func(t *testing.T) {
			t.Parallel()
			processSize(t, c.w, c.h, c.tw, c.th)
		})
	}
}

// processSize checks that a w×h photo keeps its bytes and size and gets
// a tw×th thumbnail.
func processSize(t *testing.T, w, h, tw, th int) {
	data := halves(t, w, h)
	p, err := Process(data, len(data))
	if err != nil {
		t.Fatal(err)
	}
	if p.Width != w || p.Height != h || !bytes.Equal(p.Full, data) {
		t.Errorf("photo %dx%d, full image kept: %v", p.Width, p.Height, bytes.Equal(p.Full, data))
	}
	thumb, err := jpeg.Decode(bytes.NewReader(p.Thumb))
	if err != nil {
		t.Fatalf("thumbnail: %v", err)
	}
	if b := thumb.Bounds(); b.Dx() != tw || b.Dy() != th {
		t.Errorf("thumbnail %dx%d, want %dx%d", b.Dx(), b.Dy(), tw, th)
	}
}

// TestThumbnailOrientation checks that the thumbnail shows the photo the
// same way up: the red half stays first, along the same side.
func TestThumbnailOrientation(t *testing.T) {
	for _, c := range []struct{ w, h int }{{2000, 1000}, {1000, 2000}} {
		t.Run(fmt.Sprintf("%dx%d", c.w, c.h), func(t *testing.T) {
			t.Parallel()
			orientationOf(t, c.w, c.h)
		})
	}
}

// orientationOf checks that the thumbnail of a w×h photo has the red
// half first and the blue half second, along the same side.
func orientationOf(t *testing.T, w, h int) {
	data := halves(t, w, h)
	p, err := Process(data, len(data))
	if err != nil {
		t.Fatal(err)
	}
	thumb, err := jpeg.Decode(bytes.NewReader(p.Thumb))
	if err != nil {
		t.Fatal(err)
	}
	b := thumb.Bounds()
	first, second := thumb.At(b.Dx()/8, b.Dy()/8), thumb.At(b.Dx()*7/8, b.Dy()*7/8)
	if !near(first, red) || !near(second, blue) {
		t.Errorf("thumbnail corners %v and %v, want red and blue", first, second)
	}
}

func TestProcessErrors(t *testing.T) {
	good := halves(t, 64, 48)
	var pngData bytes.Buffer
	png.Encode(&pngData, image.NewRGBA(image.Rect(0, 0, 4, 4)))
	cases := []struct {
		name string
		data []byte
		max  int
		want error
	}{
		{"empty", nil, 100, ErrNotJPEG},
		{"PNG", pngData.Bytes(), 1 << 20, ErrNotJPEG},
		{"text", []byte("hello, this is not a photo"), 100, ErrNotJPEG},
		{"signature only", []byte{0xff, 0xd8, 0xff}, 100, ErrUnreadable},
		{"truncated", good[:len(good)/2], 1 << 20, ErrUnreadable},
		{"one byte over the limit", good, len(good) - 1, ErrTooLarge},
		{"too wide", halves(t, 2049, 10), 1 << 20, ErrBadSize},
		{"too tall", halves(t, 10, 2049), 1 << 20, ErrBadSize},
		{"height 0", withSize(t, halves(t, 8, 8), 8, 0), 1 << 20, ErrBadSize},
		{"width 0", withSize(t, halves(t, 8, 8), 0, 8), 1 << 20, ErrBadSize},
	}
	for _, c := range cases {
		if _, err := Process(c.data, c.max); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	if _, err := Process(good, len(good)); err != nil {
		t.Fatalf("exactly at the limit: %v", err)
	}
	if _, err := Process(good, 10); err == nil || err.Error() != "the photo is too large: the limit is 10 bytes" {
		t.Fatalf("message %v", err)
	}
}

// TestThumbSizeEveryInput compares thumbSize with the plain computation in
// floating point, for every photo size the checks accept.
func TestThumbSizeEveryInput(t *testing.T) {
	for w := 1; w <= MaxSide; w++ {
		for h := 1; h <= MaxSide; h++ {
			gw, gh := thumbSize(w, h)
			ww, wh := w, h
			if long := max(w, h); long > ThumbSide {
				s := float64(ThumbSide) / float64(long)
				ww, wh = max(1, int(math.Round(float64(w)*s))), max(1, int(math.Round(float64(h)*s)))
			}
			if gw != ww || gh != wh {
				t.Fatalf("thumbSize(%d, %d) = %d, %d; want %d, %d", w, h, gw, gh, ww, wh)
			}
		}
	}
}

// withSize returns a copy of a JPEG whose frame header claims w×h pixels.
func withSize(t *testing.T, data []byte, w, h int) []byte {
	t.Helper()
	// The SOF0 segment: FF C0, length, precision, height, width.
	i := bytes.Index(data, []byte{0xff, 0xc0})
	if i < 0 {
		t.Fatal("no SOF0 segment")
	}
	out := append([]byte(nil), data...)
	binary.BigEndian.PutUint16(out[i+5:], uint16(h))
	binary.BigEndian.PutUint16(out[i+7:], uint16(w))
	return out
}

// TestSizeIsCheckedBeforeDecoding gives a JPEG whose header claims
// 30000×30000 pixels and holds the image data of an 8×8 photo: the size
// check refuses it without decoding.
func TestSizeIsCheckedBeforeDecoding(t *testing.T) {
	huge := withSize(t, halves(t, 8, 8), 30000, 30000)
	if _, err := Process(huge, len(huge)); !errors.Is(err, ErrBadSize) {
		t.Fatalf("huge header: %v", err)
	}
}

// dqt returns the first quantization table segment of a JPEG.
func dqt(t *testing.T, data []byte) []byte {
	t.Helper()
	i := bytes.Index(data, []byte{0xff, 0xdb})
	if i < 0 || i+4 > len(data) {
		t.Fatal("no DQT segment")
	}
	return data[i : i+2+int(binary.BigEndian.Uint16(data[i+2:]))]
}

// TestThumbnailQuality compares the thumbnail's quantization tables, which
// depend only on the quality, with those of a JPEG at quality 80.
func TestThumbnailQuality(t *testing.T) {
	p, err := Process(halves(t, 64, 48), 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	var ref bytes.Buffer
	if err := jpeg.Encode(&ref, image.NewRGBA(image.Rect(0, 0, 8, 8)), &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dqt(t, p.Thumb), dqt(t, ref.Bytes())) {
		t.Fatal("the thumbnail's quantization tables are not those of quality 80")
	}
}

func TestErrorMessages(t *testing.T) {
	cases := map[error]string{
		ErrNotJPEG:     "the photo is not a JPEG",
		ErrUnreadable:  "the photo can't be decoded",
		ErrTooLarge:    "the photo is too large",
		ErrBadSize:     "each side of the photo must be from 1 to 2048 pixels",
		ErrOrientation: "the photo is marked as turned (an EXIF orientation other than 1)",
	}
	for err, want := range cases {
		if err.Error() != want {
			t.Errorf("%q, want %q", err, want)
		}
	}
}

// tag is one entry of a TIFF directory.
type tag struct {
	id, typ uint16
	count   uint32
	value   uint32 // a SHORT goes in the first two bytes
}

// exifSegment returns an APP1 segment with an EXIF block whose first
// directory holds tags, in the byte order "II" or "MM".
func exifSegment(order string, tags ...tag) []byte {
	var bo binary.AppendByteOrder = binary.LittleEndian
	if order == "MM" {
		bo = binary.BigEndian
	}
	tiff := []byte(order)
	tiff = bo.AppendUint16(tiff, 42)
	tiff = bo.AppendUint32(tiff, 8)
	tiff = bo.AppendUint16(tiff, uint16(len(tags)))
	for _, t := range tags {
		tiff = bo.AppendUint16(tiff, t.id)
		tiff = bo.AppendUint16(tiff, t.typ)
		tiff = bo.AppendUint32(tiff, t.count)
		if t.typ == 3 {
			tiff = bo.AppendUint16(tiff, uint16(t.value))
			tiff = append(tiff, 0, 0)
		} else {
			tiff = bo.AppendUint32(tiff, t.value)
		}
	}
	tiff = bo.AppendUint32(tiff, 0) // no next directory
	return app1(append([]byte("Exif\x00\x00"), tiff...))
}

func app1(payload []byte) []byte {
	seg := []byte{0xff, 0xe1}
	seg = binary.BigEndian.AppendUint16(seg, uint16(len(payload)+2))
	return append(seg, payload...)
}

// withSegments puts segments right after the SOI marker of a JPEG.
func withSegments(jpg []byte, segments ...[]byte) []byte {
	out := append([]byte(nil), jpg[:2]...)
	for _, s := range segments {
		out = append(out, s...)
	}
	return append(out, jpg[2:]...)
}

func TestOrientation(t *testing.T) {
	jpg := halves(t, 64, 48)
	orient := func(v uint32) tag { return tag{0x0112, 3, 1, v} }
	make_ := tag{0x010f, 2, 4, 0x00636261} // "abc" inline
	truncated := exifSegment("II", orient(6))
	truncated = app1(truncated[4 : len(truncated)-10]) // the directory entry is cut off
	not42 := exifSegment("II", orient(1))
	not42[12] = 43 // after FF E1, the length, "Exif\0\0" and "II"
	cases := []struct {
		name     string
		segments [][]byte
		want     error
	}{
		{"no EXIF", nil, nil},
		{"orientation 1, II", [][]byte{exifSegment("II", make_, orient(1))}, nil},
		{"orientation 1, MM", [][]byte{exifSegment("MM", orient(1))}, nil},
		{"no orientation tag", [][]byte{exifSegment("II", make_)}, nil},
		{"an APP1 that isn't EXIF", [][]byte{app1([]byte("http://ns.adobe.com/xap/1.0/\x00<x/>"))}, nil},
		{"orientation 6, II", [][]byte{exifSegment("II", make_, orient(6))}, ErrOrientation},
		{"orientation 6, MM", [][]byte{exifSegment("MM", orient(6))}, ErrOrientation},
		{"orientation 2 (mirrored)", [][]byte{exifSegment("II", orient(2))}, ErrOrientation},
		{"orientation 0", [][]byte{exifSegment("II", orient(0))}, ErrOrientation},
		{"the second block turned", [][]byte{exifSegment("II", orient(1)), exifSegment("MM", orient(8))}, ErrOrientation},
		{"orientation as a LONG", [][]byte{exifSegment("II", tag{0x0112, 4, 1, 1})}, ErrUnreadable},
		{"two orientation values", [][]byte{exifSegment("II", tag{0x0112, 3, 2, 1})}, ErrUnreadable},
		{"a cut directory", [][]byte{truncated}, ErrUnreadable},
		{"a wrong byte order mark", [][]byte{app1([]byte("Exif\x00\x00XX\x00\x2a\x00\x00\x00\x08"))}, ErrUnreadable},
		{"a directory offset past the end", [][]byte{app1([]byte("Exif\x00\x00II\x2a\x00\xff\x00\x00\x00"))}, ErrUnreadable},
		{"a TIFF number other than 42", [][]byte{not42}, ErrUnreadable},
		{"a TIFF block shorter than its header", [][]byte{app1([]byte("Exif\x00\x00II"))}, ErrUnreadable},
		{"one fill byte before a turned block", [][]byte{{0xff}, exifSegment("II", orient(6))}, ErrOrientation},
		{"fill bytes before a turned block", [][]byte{{0xff, 0xff}, exifSegment("II", orient(6))}, ErrOrientation},
		{"fill bytes before a block", [][]byte{{0xff, 0xff}, exifSegment("II", orient(1))}, nil},
		{"a marker without a length", [][]byte{{0xff, 0xd0}, exifSegment("II", orient(1))}, nil},
		// Decoders skip "FF 00" as stray bytes and then read the block.
		{"a turned block after FF 00", [][]byte{ffZeroOver(exifSegment("II", orient(6)))}, ErrUnreadable},
	}
	for _, c := range cases {
		data := withSegments(jpg, c.segments...)
		_, err := Process(data, len(data))
		if !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	// A block after the tables, right before the image data, counts too.
	sos := bytes.Index(jpg, []byte{0xff, 0xda, 0x00, 0x0c})
	if sos < 0 {
		t.Fatal("no SOS marker")
	}
	late := append(append(append([]byte(nil), jpg[:sos]...), exifSegment("II", orient(3))...), jpg[sos:]...)
	if _, err := Process(late, len(late)); !errors.Is(err, ErrOrientation) {
		t.Errorf("a turned block before the image data: %v", err)
	}
	// In a JFIF file, Go's DecodeConfig stops at the frame header, so only
	// checkOrientation reads the segments between it and the image data.
	jf := withSegments(jpg, jfifSegment)
	sos = bytes.Index(jf, []byte{0xff, 0xda, 0x00, 0x0c})
	before := func(raw ...byte) []byte {
		return append(append(append([]byte(nil), jf[:sos]...), raw...), jf[sos:]...)
	}
	if _, err := Process(before(exifSegment("II", orient(6))...), len(jf)+100); !errors.Is(err, ErrOrientation) {
		t.Errorf("a turned block after the frame header of a JFIF file: %v", err)
	}
	for _, c := range []struct {
		name string
		data []byte
	}{
		{"a segment length under 2", before(0xff, 0xe1, 0x00, 0x01)},
		{"a marker at the end", append(append([]byte(nil), jf[:sos]...), 0xff, 0xe1)},
		{"a segment length past the end", append(append([]byte(nil), jf[:sos]...), 0xff, 0xe1, 0x00, 0x09, 0x00)},
		// Decoders skip stray bytes, so "00 DA" isn't the image data.
		{"stray bytes before a turned block", before(append([]byte{0x00, 0xda}, exifSegment("II", orient(6))...)...)},
	} {
		// No spare capacity, so a read past the end panics.
		data := c.data[:len(c.data):len(c.data)]
		if _, err := Process(data, len(data)); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v, want %v", c.name, err, ErrUnreadable)
		}
	}
}

// jfifSegment is a JFIF APP0 segment: version 1.1, no density, no preview.
var jfifSegment = []byte{0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00, 0x00}

// ffZeroOver returns "FF 00", then a length, four zero bytes and seg,
// where the length covers itself, the zero bytes and seg. A walk that
// reads FF 00 as a segment skips seg.
func ffZeroOver(seg []byte) []byte {
	out := binary.BigEndian.AppendUint16([]byte{0xff, 0x00}, uint16(2+4+len(seg)))
	return append(append(out, 0, 0, 0, 0), seg...)
}
