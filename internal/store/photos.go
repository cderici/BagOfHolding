package store

import (
	"context"
	"errors"
	"time"

	"github.com/cderici/depot/internal/items"
	"github.com/jackc/pgx/v5"
)

// raiseVersion raises the version of a live item for a photo change and
// returns the new version.
func raiseVersion(ctx context.Context, tx pgx.Tx, itemID, by int64, at time.Time) (int, error) {
	var v int
	err := tx.QueryRow(ctx, `UPDATE live_items SET version = version + 1, updated_at = $2, updated_by = $3
		WHERE id = $1 RETURNING version`, itemID, at, by).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, items.ErrNotFound
	}
	return v, err
}

// AddPhoto stores a photo of a live item and raises the item's version.
// The version goes up first, so the item's row stays locked until the
// photo is stored: a concurrent delete of the item waits, or wins and
// leaves no photo.
func (s *Store) AddPhoto(ctx context.Context, itemID int64, p items.NewPhoto, by int64, at time.Time) (items.Photo, int, error) {
	out := items.Photo{Width: p.Width, Height: p.Height}
	var v int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		if v, err = raiseVersion(ctx, tx, itemID, by, at); err != nil {
			return err
		}
		err = tx.QueryRow(ctx, `INSERT INTO photos (item_id, width, height, bytes, created_at, created_by)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`, itemID, p.Width, p.Height, len(p.Full), at, by).Scan(&out.ID)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO photo_data (photo_id, full_jpeg, thumb_jpeg) VALUES ($1, $2, $3)`,
			out.ID, p.Full, p.Thumb)
		return err
	})
	if err != nil {
		return items.Photo{}, 0, err
	}
	return out, v, nil
}

// DeletePhoto marks a live photo as deleted and raises its item's
// version.
func (s *Store) DeletePhoto(ctx context.Context, photoID int64, by int64, at time.Time) (int, error) {
	var v int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var itemID int64
		err := tx.QueryRow(ctx, `UPDATE live_photos SET deleted_at = $2, deleted_by = $3
			WHERE id = $1 RETURNING item_id`, photoID, at, by).Scan(&itemID)
		if errors.Is(err, pgx.ErrNoRows) {
			return items.ErrNotFound
		}
		if err != nil {
			return err
		}
		v, err = raiseVersion(ctx, tx, itemID, by, at)
		return err
	})
	return v, err
}

// PhotoJPEG returns the JPEG of a live photo, or of its thumbnail.
func (s *Store) PhotoJPEG(ctx context.Context, photoID int64, thumb bool) ([]byte, error) {
	col := "full_jpeg"
	if thumb {
		col = "thumb_jpeg"
	}
	var b []byte
	err := s.pool.QueryRow(ctx, `SELECT d.`+col+` FROM photo_data d
		JOIN live_photos p ON p.id = d.photo_id WHERE d.photo_id = $1`, photoID).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, items.ErrNotFound
	}
	return b, err
}
