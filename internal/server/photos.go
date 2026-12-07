package server

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/cderici/depot/internal/items"
	"github.com/cderici/depot/internal/photos"
)

// photoTime is how long an upload, once it holds a slot, may take to
// arrive, be processed and be answered.
const photoTime = 5 * time.Minute

// photoProblem is a refused photo upload, said as a whole sentence, like
// the errors of package photos.
type photoProblem string

func (p photoProblem) Error() string { return string(p) }

// writePhotoProblem answers 400 invalid on the field "photo"; the reason
// and the message are the same sentence.
func writePhotoProblem(w http.ResponseWriter, err error) {
	writeError(w, http.StatusBadRequest, apiError{Code: "invalid", Message: err.Error(), Field: "photo", Reason: err.Error()})
}

func (s *srv) photoTooLarge() photoProblem {
	return photoProblem(fmt.Sprintf("the photo is too large: the limit is %d bytes", s.MaxPhotoBytes))
}

// photoRuleError reports whether err is about the photo (an error that
// package photos returns for a photo it refuses), as opposed to a
// failure of Depot.
func photoRuleError(err error) bool {
	for _, e := range []error{photos.ErrNotJPEG, photos.ErrUnreadable, photos.ErrTooLarge, photos.ErrBadSize, photos.ErrOrientation} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

func (s *srv) uploadPhoto(w http.ResponseWriter, r *http.Request) {
	itemID, ok := parseID(r.PathValue("id"))
	if !ok {
		s.notFound(w, r)
		return
	}
	// The server's own timeouts are for small requests. An upload may wait
	// for a slot and then take photoTime, for reading and for the answer,
	// so the 503 after a full wait reaches the client too. A writer
	// without deadlines (as in tests) has nothing to extend.
	deadline := time.Now().Add(s.PhotoWait + photoTime)
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(deadline)
	_ = rc.SetWriteDeadline(deadline)
	// At most PhotoSlots uploads hold their body and decode at once, so
	// photo memory stays bounded. A waiting request has read nothing.
	wait := time.NewTimer(s.PhotoWait)
	defer wait.Stop()
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	case <-wait.C:
		writeError(w, http.StatusServiceUnavailable, apiError{Code: "busy", Message: "too many photo uploads at once; try again"})
		return
	}

	data, err := s.readPhoto(r)
	if err != nil {
		writePhotoProblem(w, err)
		return
	}
	p, err := photos.Process(data, int(s.MaxPhotoBytes))
	if photoRuleError(err) {
		writePhotoProblem(w, err)
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	ph, version, err := s.Items.AddPhoto(r.Context(), sessionFrom(r.Context()).UserID, itemID,
		items.NewPhoto{Full: p.Full, Thumb: p.Thumb, Width: p.Width, Height: p.Height})
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		Photo   photoJSON `json:"photo"`
		Version int       `json:"version"`
	}{photoJSON{ph.ID, ph.Width, ph.Height}, version})
}

// readPhoto reads a multipart body with exactly one part, named "photo",
// of type image/jpeg, and returns the part's bytes.
func (s *srv) readPhoto(r *http.Request) ([]byte, error) {
	shape := photoProblem(`the photo must be the only part of a multipart/form-data body, named "photo", of type image/jpeg`)
	tooBig := func(err error) bool {
		var e *http.MaxBytesError
		return errors.As(err, &e)
	}
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, shape
	}
	part, err := mr.NextPart()
	if tooBig(err) {
		return nil, s.photoTooLarge()
	}
	if err != nil {
		return nil, shape
	}
	if mt, _, err := mime.ParseMediaType(part.Header.Get("Content-Type")); err != nil || mt != "image/jpeg" || part.FormName() != "photo" {
		return nil, shape
	}
	data, err := io.ReadAll(io.LimitReader(part, s.MaxPhotoBytes+1))
	if tooBig(err) || int64(len(data)) > s.MaxPhotoBytes {
		return nil, s.photoTooLarge()
	}
	if err != nil {
		return nil, photoProblem("the photo broke off before its end")
	}
	switch _, err := mr.NextPart(); {
	case errors.Is(err, io.EOF):
		return data, nil
	case tooBig(err):
		return nil, s.photoTooLarge()
	default:
		return nil, shape
	}
}

func (s *srv) deletePhoto(w http.ResponseWriter, r *http.Request) {
	id, ok := parseID(r.PathValue("id"))
	if !ok {
		s.notFound(w, r)
		return
	}
	version, err := s.Items.DeletePhoto(r.Context(), sessionFrom(r.Context()).UserID, id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Version int `json:"version"`
	}{version})
}

// media serves /media/<id>.jpg and /media/<id>.thumb.jpg. A photo's bytes
// never change, so browsers may keep them for a year.
func (s *srv) media(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("file")
	idText, thumb := strings.CutSuffix(name, ".thumb.jpg")
	if !thumb {
		var ok bool
		if idText, ok = strings.CutSuffix(name, ".jpg"); !ok {
			s.notFound(w, r)
			return
		}
	}
	id, ok := parseID(idText)
	if !ok {
		s.notFound(w, r)
		return
	}
	b, err := s.Items.PhotoJPEG(r.Context(), id, thumb)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b)
}
