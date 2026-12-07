package deploy

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/cderici/depot/internal/clock"
	"github.com/cderici/depot/internal/items"
	"github.com/cderici/depot/internal/store"
	"github.com/cderici/depot/internal/store/storetest"
)

// sqlBlock returns the one fenced sql block that follows the line intro in
// the guide.
func sqlBlock(t *testing.T, guide, intro string) string {
	t.Helper()
	re := regexp.MustCompile("(?m)^" + regexp.QuoteMeta(intro) + "\n\n```sql\n((?s:.*?))```")
	ms := re.FindAllStringSubmatch(guide, -1)
	if len(ms) != 1 {
		t.Fatalf("README.md has %d sql blocks after %q, want 1", len(ms), intro)
	}
	return ms[0][1]
}

// TestRestoreStatement runs the guide's statements for finding and
// restoring a deleted item on a real database, the way an operator would
// with psql.
func TestRestoreStatement(t *testing.T) {
	guide := read(t, "README.md")
	lookup := sqlBlock(t, guide, "Find deleted items:")
	restore := sqlBlock(t, guide, "Restore a deleted item:")
	if n := strings.Count(restore, "id = 42"); n != 1 {
		t.Fatalf("the restore statement holds the example id %d times, want once:\n%s", n, restore)
	}

	ctx := context.Background()
	url := storetest.MigratedURL(t)
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close(ctx) })

	t0 := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	svc := items.NewService(st, clock.NewFake(t0))
	var ada int64
	if err := conn.QueryRow(ctx, `INSERT INTO users (name, name_key, webauthn_handle, created_at)
		VALUES ('Ada', 'ada', uuid_send(gen_random_uuid()), $1) RETURNING id`, t0).Scan(&ada); err != nil {
		t.Fatal(err)
	}
	create := func(n int, contents string) items.Item {
		t.Helper()
		it, err := svc.Create(ctx, ada, items.Fields{Number: &n, Contents: contents, Category: "Books", Location: "Attic", Owners: []string{"Ada"}, Tags: []string{"kids"}})
		if err != nil {
			t.Fatal(err)
		}
		return it
	}
	photo := func(itemID int64) items.Photo {
		t.Helper()
		p, _, err := svc.AddPhoto(ctx, ada, itemID, items.NewPhoto{Full: []byte("full"), Thumb: []byte("thumb"), Width: 640, Height: 480})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	searchText := func(id int64) string {
		t.Helper()
		var s string
		if err := conn.QueryRow(ctx, `SELECT search_text FROM items WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	run := func(id int64) (pgconn.CommandTag, error) {
		return conn.Exec(ctx, strings.Replace(restore, "id = 42", fmt.Sprintf("id = %d", id), 1))
	}

	// Item A: two photos, one of them deleted, then A itself deleted.
	a := create(7, "Çocuk kitapları")
	kept, gone := photo(a.ID), photo(a.ID)
	if _, err := svc.DeletePhoto(ctx, ada, gone.ID); err != nil {
		t.Fatal(err)
	}
	text := searchText(a.ID)
	if err := svc.Delete(ctx, ada, a.ID, 4); err != nil {
		t.Fatal(err)
	}
	b := create(8, "Board games")

	// The lookup lists the deleted item only.
	rows, err := conn.Query(ctx, lookup)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (int64, error) {
		v, err := r.Values()
		if err != nil {
			return 0, err
		}
		id, ok := v[0].(int64)
		if !ok {
			return 0, fmt.Errorf("the first column is %T, want the item id", v[0])
		}
		return id, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ids, []int64{a.ID}) {
		t.Fatalf("the lookup lists %v, want [%d]", ids, a.ID)
	}

	// The restore brings A back as it was when it was deleted.
	if tag, err := run(a.ID); err != nil || tag.String() != "UPDATE 1" {
		t.Fatalf("restore: %v, %v; want UPDATE 1", tag, err)
	}
	got, err := svc.Get(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Number == nil || *got.Number != 7 || got.Contents != "Çocuk kitapları" || got.Version != 6 ||
		!slices.Equal(got.Photos, []items.Photo{kept}) {
		number := "none"
		if got.Number != nil {
			number = strconv.Itoa(*got.Number)
		}
		t.Errorf("restored item: number %s, contents %q, version %d, photos %v; want 7, %q, 6, [%v]",
			number, got.Contents, got.Version, got.Photos, "Çocuk kitapları", kept)
	}
	var cleared bool
	if err := conn.QueryRow(ctx, `SELECT deleted_at IS NULL AND deleted_by IS NULL FROM items WHERE id = $1`, a.ID).Scan(&cleared); err != nil || !cleared {
		t.Errorf("after the restore, deleted_at and deleted_by are not both empty (%v)", err)
	}
	if after := searchText(a.ID); after != text {
		t.Errorf("search_text changed from %q to %q", text, after)
	}
	page, err := svc.List(ctx, items.ListRequest{Query: "cocuk"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Entries) != 1 || page.Entries[0].ID != a.ID {
		t.Errorf("search for cocuk finds %v, want only item %d", page.Entries, a.ID)
	}

	// A second run, and a run on a live item, change nothing.
	if tag, err := run(a.ID); err != nil || tag.String() != "UPDATE 0" {
		t.Errorf("second restore: %v, %v; want UPDATE 0", tag, err)
	}
	if tag, err := run(b.ID); err != nil || tag.String() != "UPDATE 0" {
		t.Errorf("restore of a live item: %v, %v; want UPDATE 0", tag, err)
	}
	if live, err := svc.Get(ctx, b.ID); err != nil || live.Version != 1 {
		t.Errorf("live item after the restore: version %d, %v; want 1", live.Version, err)
	}

	// When a new box took the number, the statement fails.
	if err := svc.Delete(ctx, ada, a.ID, 6); err != nil {
		t.Fatal(err)
	}
	create(7, "New box seven")
	var pe *pgconn.PgError
	if _, err := run(a.ID); !errors.As(err, &pe) || pe.Code != "23505" {
		t.Errorf("restore over a taken number: %v; want a unique violation (23505)", err)
	}
}
