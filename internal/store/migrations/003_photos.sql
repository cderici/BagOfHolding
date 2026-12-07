-- Photos of items. The rows that lists read are apart from the bytes.

CREATE TABLE photos (
    id         bigserial PRIMARY KEY,
    item_id    bigint NOT NULL REFERENCES items (id),
    width      integer NOT NULL CHECK (width BETWEEN 1 AND 2048),
    height     integer NOT NULL CHECK (height BETWEEN 1 AND 2048),
    bytes      integer NOT NULL CHECK (bytes > 0),
    created_at timestamptz NOT NULL,
    created_by bigint NOT NULL REFERENCES users (id),
    deleted_at timestamptz,
    deleted_by bigint REFERENCES users (id)
);
CREATE INDEX photos_item ON photos (item_id, id);

-- JPEG is already compressed, so Postgres doesn't try to compress the
-- bytes again (storage EXTERNAL).
CREATE TABLE photo_data (
    photo_id   bigint PRIMARY KEY REFERENCES photos (id),
    full_jpeg  bytea NOT NULL,
    thumb_jpeg bytea NOT NULL
);
ALTER TABLE photo_data
    ALTER COLUMN full_jpeg SET STORAGE EXTERNAL,
    ALTER COLUMN thumb_jpeg SET STORAGE EXTERNAL;

-- Depot reads and updates photos only through this view: a photo counts
-- as deleted when its own mark or its item's mark is set. It has no CHECK
-- OPTION: deleting a photo through the view moves it out of the view.
CREATE VIEW live_photos AS
    SELECT * FROM photos p
    WHERE p.deleted_at IS NULL
      AND EXISTS (SELECT 1 FROM live_items i WHERE i.id = p.item_id);
