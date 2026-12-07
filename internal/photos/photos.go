// Package photos checks uploaded JPEG photos and makes their thumbnails.
// It works on bytes only.
package photos

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/jpeg"

	"golang.org/x/image/draw"
)

const (
	MaxSide      = 2048 // the most pixels of a photo's longer side
	ThumbSide    = 512  // the most pixels of a thumbnail's longer side
	thumbQuality = 80
)

// The errors of Process about the photo itself; each error wraps one of
// these. Any other error is a failure of Depot.
var (
	ErrNotJPEG    = errors.New("the photo is not a JPEG")
	ErrUnreadable = errors.New("the photo can't be decoded")
	ErrTooLarge   = errors.New("the photo is too large")
	ErrBadSize    = fmt.Errorf("each side of the photo must be from 1 to %d pixels", MaxSide)
	// The page turns photos before uploading them, so their JPEG has no
	// orientation tag.
	ErrOrientation = errors.New("the photo is marked as turned (an EXIF orientation other than 1)")
)

// Photo is a checked photo: the uploaded JPEG, its size in pixels, and a
// JPEG thumbnail.
type Photo struct {
	Full          []byte
	Width, Height int
	Thumb         []byte
}

// Process checks that data is a JPEG of at most maxBytes bytes whose
// sides are from 1 to MaxSide pixels and whose EXIF blocks, if any, have
// no orientation other than 1 (see checkOrientation). Then it decodes the
// JPEG and makes a thumbnail whose longer side is at most ThumbSide
// pixels. The checks read only the JPEG headers, so a refused photo is
// never decoded.
func Process(data []byte, maxBytes int) (Photo, error) {
	if len(data) > maxBytes {
		return Photo{}, fmt.Errorf("%w: the limit is %d bytes", ErrTooLarge, maxBytes)
	}
	if !bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}) {
		return Photo{}, ErrNotJPEG
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return Photo{}, fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	if cfg.Width < 1 || cfg.Width > MaxSide || cfg.Height < 1 || cfg.Height > MaxSide {
		return Photo{}, ErrBadSize
	}
	if err := checkOrientation(data); errors.Is(err, errExif) {
		return Photo{}, fmt.Errorf("%w: %w", ErrUnreadable, err)
	} else if err != nil {
		return Photo{}, err
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return Photo{}, fmt.Errorf("%w: %w", ErrUnreadable, err)
	}
	thumb, err := thumbnail(img)
	if err != nil {
		return Photo{}, err
	}
	return Photo{Full: data, Width: cfg.Width, Height: cfg.Height, Thumb: thumb}, nil
}

// thumbSize returns the size of the thumbnail of a w×h image: the longer
// side becomes at most ThumbSide, the shorter one keeps the proportion,
// rounded, and at least 1. An image that fits keeps its size.
func thumbSize(w, h int) (int, int) {
	long := max(w, h)
	if long <= ThumbSide {
		return w, h
	}
	scale := func(n int) int { return max(1, (n*ThumbSide+long/2)/long) }
	return scale(w), scale(h)
}

func thumbnail(img image.Image) ([]byte, error) {
	b := img.Bounds()
	w, h := thumbSize(b.Dx(), b.Dy())
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: thumbQuality}); err != nil {
		return nil, fmt.Errorf("photos: thumbnail: %w", err)
	}
	return out.Bytes(), nil
}
