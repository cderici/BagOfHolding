package store_test

import (
	"bytes"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/cderici/depot/internal/items"
)

func photo(name string) items.NewPhoto {
	return items.NewPhoto{Full: []byte("full " + name), Thumb: []byte("thumb " + name), Width: 640, Height: 480}
}

func (e *env) addPhoto(t *testing.T, itemID int64, name string) (items.Photo, int) {
	t.Helper()
	p, v, err := e.svc.AddPhoto(ctx, e.bora, itemID, photo(name))
	if err != nil {
		t.Fatalf("AddPhoto %s: %v", name, err)
	}
	return p, v
}

func (e *env) jpeg(t *testing.T, photoID int64, thumb bool) ([]byte, error) {
	t.Helper()
	return e.svc.PhotoJPEG(ctx, photoID, thumb)
}

func TestAddPhoto(t *testing.T) {
	e := newEnv(t)
	it := e.create(t, box(1, "a"))
	e.clock.Advance(time.Minute)
	p, v, err := e.svc.AddPhoto(ctx, e.bora, it.ID, items.NewPhoto{Full: []byte("full"), Thumb: []byte("thumb"), Width: 2048, Height: 1})
	if err != nil {
		t.Fatal(err)
	}
	if v != 2 || p.Width != 2048 || p.Height != 1 {
		t.Fatalf("AddPhoto = %+v, version %d", p, v)
	}
	got, err := e.svc.Get(ctx, it.ID)
	if err != nil || got.Version != 2 || got.UpdatedBy != "Bora" || !got.UpdatedAt.Equal(t0.Add(time.Minute)) ||
		!reflect.DeepEqual(got.Photos, []items.Photo{p}) {
		t.Fatalf("item after AddPhoto: %+v, %v", got, err)
	}
	if b, err := e.jpeg(t, p.ID, false); err != nil || !bytes.Equal(b, []byte("full")) {
		t.Fatalf("full JPEG %q, %v", b, err)
	}
	if b, err := e.jpeg(t, p.ID, true); err != nil || !bytes.Equal(b, []byte("thumb")) {
		t.Fatalf("thumbnail %q, %v", b, err)
	}
	var size int
	var by int64
	var at time.Time
	if err := e.st.Pool().QueryRow(ctx, `SELECT bytes, created_by, created_at FROM photos WHERE id = $1`, p.ID).Scan(&size, &by, &at); err != nil ||
		size != 4 || by != e.bora || !at.Equal(t0.Add(time.Minute)) {
		t.Fatalf("photos row: %d %d %v %v", size, by, at, err)
	}
	// The version from before the photo is old now.
	if _, err := e.svc.Update(ctx, e.ada, it.ID, 1, items.Patch{Contents: items.Set("b")}); !isConflict(err, 2) {
		t.Fatalf("Update with the version from before the photo = %v", err)
	}
}

func TestPhotoVersionsCoverAndCount(t *testing.T) {
	e := newEnv(t)
	it := e.create(t, box(1, "lamp"))
	bare := e.create(t, box(2, "lamp"))
	p1, v := e.addPhoto(t, it.ID, "1")
	p2, v2 := e.addPhoto(t, it.ID, "2")
	p3, v3 := e.addPhoto(t, it.ID, "3")
	if v != 2 || v2 != 3 || v3 != 4 {
		t.Fatalf("versions %d %d %d", v, v2, v3)
	}
	entry := func(id int64, q string) items.Entry {
		t.Helper()
		p, err := e.svc.List(ctx, items.ListRequest{Query: q})
		if err != nil {
			t.Fatal(err)
		}
		for _, en := range p.Entries {
			if en.ID == id {
				return en
			}
		}
		t.Fatalf("item %d not listed for %q", id, q)
		return items.Entry{}
	}
	for _, q := range []string{"", "lamp"} {
		if en := entry(it.ID, q); en.CoverPhoto == nil || *en.CoverPhoto != p1.ID || en.PhotoCount != 3 {
			t.Fatalf("%q: cover %v, count %d", q, en.CoverPhoto, en.PhotoCount)
		}
		if en := entry(bare.ID, q); en.CoverPhoto != nil || en.PhotoCount != 0 {
			t.Fatalf("%q: item without photos: cover %v, count %d", q, en.CoverPhoto, en.PhotoCount)
		}
	}
	// Deleting the first photo makes the next one the cover.
	if v, err := e.svc.DeletePhoto(ctx, e.ada, p1.ID); err != nil || v != 5 {
		t.Fatalf("DeletePhoto = %d, %v", v, err)
	}
	for _, q := range []string{"", "lamp"} {
		if en := entry(it.ID, q); en.CoverPhoto == nil || *en.CoverPhoto != p2.ID || en.PhotoCount != 2 {
			t.Fatalf("%q after delete: cover %v, count %d", q, en.CoverPhoto, en.PhotoCount)
		}
	}
	got, _ := e.svc.Get(ctx, it.ID)
	if !reflect.DeepEqual(got.Photos, []items.Photo{p2, p3}) || got.Version != 5 || got.UpdatedBy != "Ada" {
		t.Fatalf("item after delete: %+v", got)
	}
	if got, _ := e.svc.Get(ctx, bare.ID); got.Photos != nil {
		t.Fatalf("photos of an item without photos: %#v", got.Photos)
	}
}

func TestDeletePhoto(t *testing.T) {
	e := newEnv(t)
	it := e.create(t, box(1, "a"))
	p, _ := e.addPhoto(t, it.ID, "1")
	e.clock.Advance(time.Minute)
	if _, err := e.svc.DeletePhoto(ctx, e.ada, p.ID); err != nil {
		t.Fatal(err)
	}
	// The row and the bytes stay, marked, with the user who deleted it.
	var deletedAt time.Time
	var deletedBy int64
	err := e.st.Pool().QueryRow(ctx, `SELECT deleted_at, deleted_by FROM photos WHERE id = $1`, p.ID).Scan(&deletedAt, &deletedBy)
	if err != nil || !deletedAt.Equal(t0.Add(time.Minute)) || deletedBy != e.ada {
		t.Fatalf("deleted photo: %v %v %v", deletedAt, deletedBy, err)
	}
	if n := count(t, e, `SELECT count(*) FROM photo_data WHERE photo_id = $1`, p.ID); n != 1 {
		t.Fatalf("%d photo_data rows", n)
	}
	for _, thumb := range []bool{false, true} {
		if _, err := e.jpeg(t, p.ID, thumb); !errors.Is(err, items.ErrNotFound) {
			t.Errorf("JPEG of a deleted photo (thumb %v) = %v", thumb, err)
		}
	}
	if _, err := e.svc.DeletePhoto(ctx, e.ada, p.ID); !errors.Is(err, items.ErrNotFound) {
		t.Fatalf("second DeletePhoto = %v", err)
	}
	if _, err := e.svc.DeletePhoto(ctx, e.ada, 999); !errors.Is(err, items.ErrNotFound) {
		t.Fatalf("DeletePhoto of a missing photo = %v", err)
	}
	if _, err := e.jpeg(t, 999, false); !errors.Is(err, items.ErrNotFound) {
		t.Fatalf("JPEG of a missing photo = %v", err)
	}
	if got, _ := e.svc.Get(ctx, it.ID); got.Version != 3 || got.Photos != nil {
		t.Fatalf("item after the failed deletes: %+v", got)
	}
}

func TestPhotosOfADeletedItem(t *testing.T) {
	e := newEnv(t)
	it := e.create(t, box(1, "a"))
	p, v := e.addPhoto(t, it.ID, "1")
	if err := e.svc.Delete(ctx, e.ada, it.ID, v); err != nil {
		t.Fatal(err)
	}
	// Its photos are gone from every read, and stay unmarked.
	if _, err := e.jpeg(t, p.ID, false); !errors.Is(err, items.ErrNotFound) {
		t.Fatalf("JPEG of a deleted item's photo = %v", err)
	}
	if _, err := e.svc.DeletePhoto(ctx, e.ada, p.ID); !errors.Is(err, items.ErrNotFound) {
		t.Fatalf("DeletePhoto of a deleted item's photo = %v", err)
	}
	if n := count(t, e, `SELECT count(*) FROM photos WHERE id = $1 AND deleted_at IS NULL AND deleted_by IS NULL`, p.ID); n != 1 {
		t.Fatalf("the photo's mark was set")
	}
	// Adding a photo answers not found and stores nothing.
	if _, _, err := e.svc.AddPhoto(ctx, e.ada, it.ID, photo("2")); !errors.Is(err, items.ErrNotFound) {
		t.Fatalf("AddPhoto to a deleted item = %v", err)
	}
	if _, _, err := e.svc.AddPhoto(ctx, e.ada, 999, photo("3")); !errors.Is(err, items.ErrNotFound) {
		t.Fatalf("AddPhoto to a missing item = %v", err)
	}
	if n := count(t, e, `SELECT count(*) FROM photos`); n != 1 {
		t.Fatalf("%d photo rows", n)
	}
	if n := count(t, e, `SELECT count(*) FROM photo_data`); n != 1 {
		t.Fatalf("%d photo_data rows", n)
	}
	if n := count(t, e, `SELECT version FROM items WHERE id = $1`, it.ID); n != 3 {
		t.Fatalf("deleted item's version %d", n)
	}
}

// TestAddPhotoLosesToDelete starts adding a photo while a delete of the
// item holds its row: the upload waits, then answers not found and stores
// nothing.
func TestAddPhotoLosesToDelete(t *testing.T) {
	e := newEnv(t)
	it := e.create(t, box(1, "a"))
	commit := lockRow(t, e, `UPDATE live_items SET deleted_at = now(), version = version + 1 WHERE id = $1`, it.ID)
	done := make(chan error, 1)
	go func() {
		_, _, err := e.svc.AddPhoto(ctx, e.ada, it.ID, photo("1"))
		done <- err
	}()
	waitForLockWait(t, e, 1)
	commit()
	if err := <-done; !errors.Is(err, items.ErrNotFound) {
		t.Fatalf("AddPhoto = %v", err)
	}
	if n := count(t, e, `SELECT count(*) FROM photos`); n != 0 {
		t.Fatalf("%d photo rows", n)
	}
}

// TestDeletePhotoLosesToItemDelete starts deleting a photo while a delete
// of its item holds the item's row: the photo delete answers not found
// and leaves the photo unmarked.
func TestDeletePhotoLosesToItemDelete(t *testing.T) {
	e := newEnv(t)
	it := e.create(t, box(1, "a"))
	p, _ := e.addPhoto(t, it.ID, "1")
	commit := lockRow(t, e, `UPDATE live_items SET deleted_at = now(), version = version + 1 WHERE id = $1`, it.ID)
	done := make(chan error, 1)
	go func() {
		_, err := e.svc.DeletePhoto(ctx, e.ada, p.ID)
		done <- err
	}()
	waitForLockWait(t, e, 1)
	commit()
	if err := <-done; !errors.Is(err, items.ErrNotFound) {
		t.Fatalf("DeletePhoto = %v", err)
	}
	if n := count(t, e, `SELECT count(*) FROM photos WHERE deleted_at IS NULL`); n != 1 {
		t.Fatalf("the photo's mark was set")
	}
}

func TestPhotoBytesUseExternalStorage(t *testing.T) {
	e := newEnv(t)
	got := map[string]string{}
	rows, err := e.st.Pool().Query(ctx, `SELECT attname, attstorage::text FROM pg_attribute
		WHERE attrelid = 'photo_data'::regclass AND attname IN ('full_jpeg', 'thumb_jpeg')`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name, storage string
		if err := rows.Scan(&name, &storage); err != nil {
			t.Fatal(err)
		}
		got[name] = storage
	}
	if want := map[string]string{"full_jpeg": "e", "thumb_jpeg": "e"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("storage %v, want %v", got, want)
	}
}
