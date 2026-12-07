package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cderici/depot/internal/fold"
	"github.com/cderici/depot/internal/items"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// searchThreshold is the word similarity a query word needs to match
// (see DESIGN.md, "Matching and ranking").
const searchThreshold = "0.4"

// searchText is the folded text that search compares for an item with
// the fields f.
func searchText(f items.Fields) string {
	var parts []string
	if f.Number != nil {
		parts = append(parts, strconv.Itoa(*f.Number))
	}
	parts = append(parts, f.Owners...)
	parts = append(parts, f.Category)
	parts = append(parts, f.Tags...)
	parts = append(parts, f.Location, f.Contents)
	return fold.Search(strings.Join(parts, " "))
}

// querier is what pgxpool.Pool and pgx.Tx have in common.
type querier interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// itemSelect reads an item with its photos in one statement, so the
// photos belong to the version it reads.
const itemSelect = `SELECT i.id, i.number, i.contents, coalesce(i.category, ''), coalesce(i.location, ''),
	i.owners, i.tags, i.version, i.created_at, coalesce(c.name, ''), i.updated_at, coalesce(u.name, ''),
	ph.ids, ph.widths, ph.heights
	FROM live_items i
	LEFT JOIN users c ON c.id = i.created_by
	LEFT JOIN users u ON u.id = i.updated_by
	LEFT JOIN LATERAL (SELECT array_agg(p.id ORDER BY p.id) AS ids, array_agg(p.width ORDER BY p.id) AS widths,
		array_agg(p.height ORDER BY p.id) AS heights FROM live_photos p WHERE p.item_id = i.id) ph ON true`

func getItem(ctx context.Context, q querier, id int64) (items.Item, error) {
	var it items.Item
	var ids []int64
	var widths, heights []int
	err := q.QueryRow(ctx, itemSelect+` WHERE i.id = $1`, id).Scan(
		&it.ID, &it.Number, &it.Contents, &it.Category, &it.Location,
		&it.Owners, &it.Tags, &it.Version, &it.CreatedAt, &it.CreatedBy, &it.UpdatedAt, &it.UpdatedBy,
		&ids, &widths, &heights)
	if errors.Is(err, pgx.ErrNoRows) {
		return items.Item{}, items.ErrNotFound
	}
	for k, id := range ids {
		it.Photos = append(it.Photos, items.Photo{ID: id, Width: widths[k], Height: heights[k]})
	}
	return it, err
}

// Item returns the item with the given id.
func (s *Store) Item(ctx context.Context, id int64) (items.Item, error) {
	return getItem(ctx, s.pool, id)
}

// CreateItem stores a new item.
func (s *Store) CreateItem(ctx context.Context, v items.Valid, by int64, at time.Time) (items.Item, error) {
	f := v.Fields()
	return s.retryNumber(ctx, f.Number, func() (items.Item, error) { return s.createItem(ctx, f, by, at) })
}

func (s *Store) createItem(ctx context.Context, f items.Fields, by int64, at time.Time) (items.Item, error) {
	var it items.Item
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var id int64
		err := tx.QueryRow(ctx, `INSERT INTO items
			(number, contents, category, location, owners, tags, search_text,
			 version, created_at, created_by, updated_at, updated_by)
			VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, ''), $5, $6, $7, 1, $8, $9, $8, $9)
			RETURNING id`,
			f.Number, f.Contents, f.Category, f.Location, f.Owners, f.Tags, searchText(f), at, by).Scan(&id)
		if err != nil {
			return err
		}
		it, err = getItem(ctx, tx, id)
		return err
	})
	return it, err
}

// ImportItems stores the items of an import file, in order, in one
// transaction, without authors. It first locks the items table against
// every other write, so the check that there are no items stays true
// until the transaction ends.
func (s *Store) ImportItems(ctx context.Context, vs []items.Valid, at time.Time) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// SHARE ROW EXCLUSIVE conflicts with the lock that every INSERT,
		// UPDATE and DELETE takes, and with itself; reads go on.
		if _, err := tx.Exec(ctx, `LOCK TABLE items IN SHARE ROW EXCLUSIVE MODE`); err != nil {
			return err
		}
		var found bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM live_items)`).Scan(&found); err != nil {
			return err
		}
		if found {
			return items.ErrNotEmpty
		}
		b := &pgx.Batch{}
		for _, v := range vs {
			f := v.Fields()
			b.Queue(`INSERT INTO items
				(number, contents, category, location, owners, tags, search_text,
				 version, created_at, created_by, updated_at, updated_by)
				VALUES ($1, $2, NULLIF($3, ''), NULLIF($4, ''), $5, $6, $7, 1, $8, NULL, $8, NULL)`,
				f.Number, f.Contents, f.Category, f.Location, f.Owners, f.Tags, searchText(f), at)
		}
		return tx.SendBatch(ctx, b).Close()
	})
}

// UpdateItem replaces the fields of the item that has the given version.
func (s *Store) UpdateItem(ctx context.Context, id int64, version int, v items.Valid, by int64, at time.Time) (items.Item, error) {
	f := v.Fields()
	return s.retryNumber(ctx, f.Number, func() (items.Item, error) { return s.updateItem(ctx, id, version, f, by, at) })
}

func (s *Store) updateItem(ctx context.Context, id int64, version int, f items.Fields, by int64, at time.Time) (items.Item, error) {
	var it items.Item
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE live_items SET
			number = $3, contents = $4, category = NULLIF($5, ''), location = NULLIF($6, ''),
			owners = $7, tags = $8, search_text = $9,
			version = version + 1, updated_at = $10, updated_by = $11
			WHERE id = $1 AND version = $2`,
			id, version, f.Number, f.Contents, f.Category, f.Location, f.Owners, f.Tags, searchText(f), at, by)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return missingOrConflict(ctx, tx, id)
		}
		it, err = getItem(ctx, tx, id)
		return err
	})
	return it, err
}

// DeleteItem marks the item that has the given version as deleted.
func (s *Store) DeleteItem(ctx context.Context, id int64, version int, by int64, at time.Time) error {
	tag, err := s.pool.Exec(ctx, `UPDATE live_items SET
		deleted_at = $3, deleted_by = $4, version = version + 1
		WHERE id = $1 AND version = $2`, id, version, at, by)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return missingOrConflict(ctx, s.pool, id)
	}
	return nil
}

// missingOrConflict explains why a change of item id matched no row:
// the item doesn't exist (or is deleted), or it has another version.
func missingOrConflict(ctx context.Context, q querier, id int64) error {
	cur, err := getItem(ctx, q, id)
	if err != nil {
		return err
	}
	return &items.ConflictError{Current: cur}
}

// numberAttempts bounds how often a write runs when its number keeps
// being taken by items that are deleted before the store can name them.
const numberAttempts = 3

// retryNumber runs write, which stores an item with number. When the
// number is taken, it returns a NumberTakenError naming the item that has
// it; when that item was deleted in the meantime, the number is free and
// write runs again.
func (s *Store) retryNumber(ctx context.Context, number *int, write func() (items.Item, error)) (items.Item, error) {
	for range numberAttempts {
		it, err := write()
		var pgErr *pgconn.PgError
		if number == nil || !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != "items_number_live" {
			return it, err
		}
		id, found, err := s.holder(ctx, *number)
		if err != nil {
			return items.Item{}, err
		}
		if found {
			return items.Item{}, &items.NumberTakenError{Number: *number, ID: id}
		}
	}
	return items.Item{}, fmt.Errorf("store: number %d was taken by %d items that were deleted during the write; try again", *number, numberAttempts)
}

// liveHolder returns the id of the item that is not deleted and has the
// number.
func (s *Store) liveHolder(ctx context.Context, number int) (id int64, found bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT id FROM live_items WHERE number = $1`, number).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

// summarySelect reads the cover photo and the photo count with subqueries
// in the select list. They are not sort keys, so Postgres runs them only
// for the rows that remain after ORDER BY and LIMIT.
const summarySelect = `SELECT i.id, i.number, i.contents, coalesce(i.category, ''), coalesce(i.location, ''),
	i.owners, i.tags, i.updated_at, coalesce(u.name, ''),
	(SELECT min(p.id) FROM live_photos p WHERE p.item_id = i.id),
	(SELECT count(*) FROM live_photos p WHERE p.item_id = i.id)
	FROM live_items i
	LEFT JOIN users u ON u.id = i.updated_by`

func scanSummaries(rows pgx.Rows) ([]items.Summary, error) {
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (items.Summary, error) {
		var s items.Summary
		err := r.Scan(&s.ID, &s.Number, &s.Contents, &s.Category, &s.Location,
			&s.Owners, &s.Tags, &s.UpdatedAt, &s.UpdatedBy, &s.CoverPhoto, &s.PhotoCount)
		return s, err
	})
}

// args collects the arguments of a statement and returns their
// placeholders.
type args []any

func (a *args) add(v any) string {
	*a = append(*a, v)
	return "$" + strconv.Itoa(len(*a))
}

// filterSQL returns the conditions of f, each starting with " AND ".
func filterSQL(f items.Filter, a *args) string {
	var b strings.Builder
	if f.Owner != "" {
		b.WriteString(" AND i.owners @> ARRAY[" + a.add(f.Owner) + "::text]")
	}
	if f.Category != "" {
		b.WriteString(" AND i.category = " + a.add(f.Category))
	}
	if f.Tag != "" {
		b.WriteString(" AND i.tags @> ARRAY[" + a.add(f.Tag) + "::text]")
	}
	if f.Location != "" {
		b.WriteString(" AND i.location = " + a.add(f.Location))
	}
	return b.String()
}

// Search returns at most limit items that match q and f: the item with
// q's number first, then by the sum of the words' similarities, then by
// number (items without one last), then by id. Every word must reach the
// similarity threshold.
func (s *Store) Search(ctx context.Context, q items.Query, f items.Filter, limit int) ([]items.Summary, error) {
	if len(q.Words) == 0 {
		return nil, errors.New("store: search without words")
	}
	var a args
	var match, score []string
	for _, w := range q.Words {
		p := a.add(w)
		match = append(match, p+" <% i.search_text")
		score = append(score, "word_similarity("+p+", i.search_text)")
	}
	where := strings.Join(match, " AND ")
	order := strings.Join(score, " + ") + " DESC, i.number ASC NULLS LAST, i.id ASC"
	if q.Number != nil {
		p := a.add(*q.Number)
		where = "(i.number = " + p + " OR (" + where + "))"
		order = "coalesce(i.number = " + p + ", false) DESC, " + order
	}
	sql := summarySelect + " WHERE " + where + filterSQL(f, &a) + " ORDER BY " + order + " LIMIT " + a.add(limit)

	var out []items.Summary
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('pg_trgm.word_similarity_threshold', '`+searchThreshold+`', true)`); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, sql, a...)
		if err != nil {
			return err
		}
		out, err = scanSummaries(rows)
		return err
	})
	return out, err
}

// Browse returns at most limit items that match f, by number, items
// without a number last and by id, starting after the cursor.
func (s *Store) Browse(ctx context.Context, f items.Filter, after *items.Cursor, limit int) ([]items.Summary, error) {
	var a args
	where := "true" + filterSQL(f, &a)
	if after != nil {
		if after.Number != nil {
			where += " AND (i.number > " + a.add(*after.Number) + " OR i.number IS NULL)"
		} else {
			where += " AND i.number IS NULL AND i.id > " + a.add(after.ID)
		}
	}
	rows, err := s.pool.Query(ctx, summarySelect+" WHERE "+where+
		" ORDER BY i.number ASC NULLS LAST, i.id ASC LIMIT "+a.add(limit), a...)
	if err != nil {
		return nil, err
	}
	return scanSummaries(rows)
}

// Values returns the list values in use with their counts, each list
// sorted by key and then by spelling.
func (s *Store) Values(ctx context.Context) (items.Values, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT 'o', v, count(*) FROM live_items, unnest(owners) v GROUP BY v
		UNION ALL SELECT 'c', category, count(*) FROM live_items WHERE category IS NOT NULL GROUP BY category
		UNION ALL SELECT 't', v, count(*) FROM live_items, unnest(tags) v GROUP BY v
		UNION ALL SELECT 'l', location, count(*) FROM live_items WHERE location IS NOT NULL GROUP BY location`)
	if err != nil {
		return items.Values{}, err
	}
	v := items.Values{
		Owners: []items.ValueCount{}, Categories: []items.ValueCount{},
		Tags: []items.ValueCount{}, Locations: []items.ValueCount{},
	}
	lists := map[string]*[]items.ValueCount{"o": &v.Owners, "c": &v.Categories, "t": &v.Tags, "l": &v.Locations}
	var kind string
	var vc items.ValueCount
	_, err = pgx.ForEachRow(rows, []any{&kind, &vc.Value, &vc.Count}, func() error {
		list, ok := lists[kind]
		if !ok {
			return fmt.Errorf("store: unknown value kind %q", kind)
		}
		*list = append(*list, vc)
		return nil
	})
	if err != nil {
		return items.Values{}, err
	}
	for _, list := range lists {
		slices.SortFunc(*list, func(a, b items.ValueCount) int {
			return cmp.Or(strings.Compare(fold.Key(a.Value), fold.Key(b.Value)), strings.Compare(a.Value, b.Value))
		})
	}
	return v, nil
}

// MaxNumber returns the largest number of an item, or nil when no item
// has a number.
func (s *Store) MaxNumber(ctx context.Context) (*int, error) {
	var n *int
	err := s.pool.QueryRow(ctx, `SELECT max(number) FROM live_items`).Scan(&n)
	return n, err
}
