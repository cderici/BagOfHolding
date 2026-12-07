-- Items, their authors, and the search index.

CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE users (
    id         bigserial PRIMARY KEY,
    name       text NOT NULL CHECK (name <> ''),
    -- The value key of the name (see DESIGN.md, "Value rules"), computed
    -- by Depot, so names are unique without regard to case.
    name_key   text NOT NULL UNIQUE CHECK (name_key <> ''),
    created_at timestamptz NOT NULL
);

CREATE TABLE items (
    id          bigserial PRIMARY KEY,
    number      integer CHECK (number BETWEEN 0 AND 999999),
    contents    text NOT NULL,
    category    text,
    location    text,
    owners      text[] NOT NULL,
    tags        text[] NOT NULL,
    -- The folded text that search compares, written by Depot together
    -- with the fields it is computed from.
    search_text text NOT NULL,
    version     integer NOT NULL CHECK (version >= 1),
    created_at  timestamptz NOT NULL,
    created_by  bigint REFERENCES users (id),
    updated_at  timestamptz NOT NULL,
    updated_by  bigint REFERENCES users (id),
    deleted_at  timestamptz,
    deleted_by  bigint REFERENCES users (id),
    CHECK (number IS NOT NULL OR contents <> '')
);

-- A deleted item's number is free for a new item.
CREATE UNIQUE INDEX items_number_live ON items (number) WHERE deleted_at IS NULL;
CREATE INDEX items_search_text ON items USING gin (search_text gin_trgm_ops);
CREATE INDEX items_owners ON items USING gin (owners);
CREATE INDEX items_tags ON items USING gin (tags);
CREATE INDEX items_category ON items (category);
CREATE INDEX items_location ON items (location);

-- Depot reads and updates items only through this view, so deleted items
-- stay out of every statement. It has no CHECK OPTION: deleting an item
-- through the view moves it out of the view.
CREATE VIEW live_items AS
    SELECT * FROM items WHERE deleted_at IS NULL;
