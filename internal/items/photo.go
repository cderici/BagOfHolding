package items

import "context"

// Photo is a photo of an item, without its bytes.
type Photo struct {
	ID            int64
	Width, Height int
}

// NewPhoto is a photo to store: the JPEG, its size in pixels and its
// thumbnail. The server makes it only from a photo that package photos
// checked; items can't import that package (see DESIGN.md, the package
// table), and the database checks the sizes again.
type NewPhoto struct {
	Full, Thumb   []byte
	Width, Height int
}

// AddPhoto stores p as a photo of the item, made by the user by, and
// raises the item's version. It returns the photo and the new version.
// There is no version check: a photo adds to the item without replacing
// anything.
func (s *Service) AddPhoto(ctx context.Context, by, itemID int64, p NewPhoto) (Photo, int, error) {
	return s.store.AddPhoto(ctx, itemID, p, by, s.now())
}

// DeletePhoto marks a photo as deleted by the user by and raises its
// item's version, which it returns.
func (s *Service) DeletePhoto(ctx context.Context, by, photoID int64) (int, error) {
	return s.store.DeletePhoto(ctx, photoID, by, s.now())
}

// PhotoJPEG returns the JPEG of a photo, or of its thumbnail.
func (s *Service) PhotoJPEG(ctx context.Context, photoID int64, thumb bool) ([]byte, error) {
	return s.store.PhotoJPEG(ctx, photoID, thumb)
}
