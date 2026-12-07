package photos

import (
	"bytes"
	"encoding/binary"
	"errors"
)

// errExif describes an EXIF block that can't be read.
var errExif = errors.New("unreadable EXIF block")

// checkOrientation reads every EXIF block of a JPEG, up to the start of
// the image data, and refuses the photo when one of them has an
// orientation other than 1 or can't be read. Browsers turn a photo by
// that tag, Go's decoder doesn't, so the thumbnail would show such a
// photo another way up. A JPEG without EXIF or without the tag counts as
// orientation 1.
func checkOrientation(data []byte) error {
	i := 2 // after SOI
	for {
		for i < len(data) && data[i] == 0xff && i+1 < len(data) && data[i+1] == 0xff {
			i++ // fill bytes
		}
		if i+1 >= len(data) || data[i] != 0xff {
			return errExif
		}
		marker := data[i+1]
		i += 2
		switch {
		case marker == 0xda: // SOS: the image data starts
			return nil
		case marker == 0x01 || (marker >= 0xd0 && marker <= 0xd7):
			continue // no length
		case marker == 0x00:
			// Decoders skip "FF 00" here as stray bytes and read on, so
			// reading it as a segment would skip what they read.
			return errExif
		}
		if i+2 > len(data) {
			return errExif
		}
		n := int(binary.BigEndian.Uint16(data[i:]))
		if n < 2 || i+n > len(data) {
			return errExif
		}
		payload := data[i+2 : i+n]
		i += n
		if marker == 0xe1 && bytes.HasPrefix(payload, []byte("Exif\x00\x00")) {
			o, err := orientation(payload[6:])
			if err != nil {
				return err
			}
			if o != 1 {
				return ErrOrientation
			}
		}
	}
}

// orientation reads tag 0x0112 from the first IFD of a TIFF block; it
// returns 1 when the tag is missing.
func orientation(tiff []byte) (int, error) {
	if len(tiff) < 8 {
		return 0, errExif
	}
	var order binary.ByteOrder
	switch string(tiff[:2]) {
	case "II":
		order = binary.LittleEndian
	case "MM":
		order = binary.BigEndian
	default:
		return 0, errExif
	}
	if order.Uint16(tiff[2:]) != 42 {
		return 0, errExif
	}
	ifd := int64(order.Uint32(tiff[4:]))
	if ifd+2 > int64(len(tiff)) {
		return 0, errExif
	}
	count := int64(order.Uint16(tiff[ifd:]))
	if ifd+2+12*count > int64(len(tiff)) {
		return 0, errExif
	}
	for k := range count {
		e := tiff[ifd+2+12*k:]
		if order.Uint16(e) != 0x0112 {
			continue
		}
		// One SHORT (type 3), stored in the first two bytes of the value.
		if order.Uint16(e[2:]) != 3 || order.Uint32(e[4:]) != 1 {
			return 0, errExif
		}
		return int(order.Uint16(e[8:])), nil
	}
	return 1, nil
}
