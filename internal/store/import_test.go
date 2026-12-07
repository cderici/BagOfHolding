package store_test

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/cderici/depot/internal/items"
	"github.com/cderici/depot/internal/store"
)

func TestImportItems(t *testing.T) {
	e := newEnv(t)
	if err := e.st.ImportItems(ctx, nil, t0); err != nil {
		t.Fatalf("an empty import: %v", err)
	}
	fs := []items.Fields{
		{Number: num(7), Contents: "kazaklar ve atkılar", Category: "Clothes", Owners: []string{"Ada", "Bora"}, Tags: []string{"winter"}, Location: "Attic"},
		{Contents: "a free-standing lamp"},
		{Number: num(0), Contents: ""},
	}
	vs := make([]items.Valid, len(fs))
	for i, f := range fs {
		vs[i] = valid(t, f)
	}
	at := t0.Add(time.Hour)
	if err := e.st.ImportItems(ctx, vs, at); err != nil {
		t.Fatal(err)
	}
	rows, err := e.st.Pool().Query(ctx, `SELECT id, search_text, created_by IS NULL AND updated_by IS NULL,
		version, created_at, updated_at FROM items ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for i := 0; rows.Next(); i++ {
		var id int64
		var text string
		var noAuthors bool
		var version int
		var created, updated time.Time
		if err := rows.Scan(&id, &text, &noAuthors, &version, &created, &updated); err != nil {
			t.Fatal(err)
		}
		if text != store.SearchText(vs[i].Fields()) || !noAuthors || version != 1 || !created.Equal(at) || !updated.Equal(at) {
			t.Errorf("row %d: %q %v %d %v %v", i, text, noAuthors, version, created, updated)
		}
		ids = append(ids, id)
	}
	if rows.Err() != nil || len(ids) != 3 {
		t.Fatalf("%d rows, %v", len(ids), rows.Err())
	}
	for i, id := range ids {
		it, err := e.svc.Get(ctx, id)
		if err != nil || !reflect.DeepEqual(it.Fields, vs[i].Fields()) || it.CreatedBy != "" || it.UpdatedBy != "" {
			t.Errorf("item %d: %+v, %v", i, it, err)
		}
	}
	if got := listIDs(t, e, items.ListRequest{Query: "kazak"}); !reflect.DeepEqual(got, ids[:1]) {
		t.Errorf("search: %v", got)
	}
}

func TestImportNeedsNoLiveItems(t *testing.T) {
	e := newEnv(t)
	a := e.create(t, box(42, "old"))
	b := e.create(t, items.Fields{Contents: "old lamp"})
	if err := e.st.ImportItems(ctx, []items.Valid{valid(t, box(1, "new"))}, t0); !errors.Is(err, items.ErrNotEmpty) {
		t.Fatalf("an import with live items: %v", err)
	}
	if err := e.svc.Delete(ctx, e.ada, a.ID, 1); err != nil {
		t.Fatal(err)
	}
	if err := e.st.ImportItems(ctx, []items.Valid{valid(t, box(1, "new"))}, t0); !errors.Is(err, items.ErrNotEmpty) {
		t.Fatalf("an import with one live item: %v", err)
	}
	if n := count(t, e, `SELECT count(*) FROM items`); n != 2 {
		t.Fatalf("a refused import wrote rows: %d", n)
	}
	if err := e.svc.Delete(ctx, e.ada, b.ID, 1); err != nil {
		t.Fatal(err)
	}
	// Every item is deleted; a deleted item's number is free.
	if err := e.st.ImportItems(ctx, []items.Valid{valid(t, box(42, "new"))}, t0); err != nil {
		t.Fatalf("an import after every item is deleted: %v", err)
	}
	if got := listIDs(t, e, items.ListRequest{Query: "42"}); len(got) != 1 || got[0] == a.ID {
		t.Fatalf("the imported box 42: %v", got)
	}
}

// TestImportWaitsForAnInsert starts an import while another transaction
// has inserted an item without committing: the import waits for that
// transaction, then sees the item and stores nothing.
func TestImportWaitsForAnInsert(t *testing.T) {
	e := newEnv(t)
	tx, err := e.st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `INSERT INTO items (number, contents, owners, tags, search_text, version, created_at, updated_at)
		VALUES (1, 'x', '{}', '{}', '1 x', 1, $1, $1)`, t0); err != nil {
		t.Fatal(err)
	}
	v := valid(t, box(5, "imported"))
	done := make(chan error, 1)
	go func() { done <- e.st.ImportItems(ctx, []items.Valid{v}, t0) }()
	waitForLockWait(t, e, 1)
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, items.ErrNotEmpty) {
			t.Fatalf("the import after the insert: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the import didn't finish")
	}
	if n := count(t, e, `SELECT count(*) FROM items`); n != 1 {
		t.Fatalf("%d items, want only the other transaction's", n)
	}
}

// TestTwoImportsAtOnce starts two imports while a test transaction holds
// the import's lock: when it ends, exactly one import stores its items and
// the other finds them, rather than both failing with a deadlock.
func TestTwoImportsAtOnce(t *testing.T) {
	e := newEnv(t)
	tx, err := e.st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `LOCK TABLE items IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	vs := []items.Valid{valid(t, box(5, "imported"))}
	done := make(chan error, 2)
	for range 2 {
		go func() { done <- e.st.ImportItems(ctx, vs, t0) }()
	}
	waitForLockWait(t, e, 2)
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	var ok, empty int
	for range 2 {
		select {
		case err := <-done:
			switch {
			case err == nil:
				ok++
			case errors.Is(err, items.ErrNotEmpty):
				empty++
			default:
				t.Errorf("an import failed: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("an import didn't finish")
		}
	}
	if ok != 1 || empty != 1 || count(t, e, `SELECT count(*) FROM items`) != 1 {
		t.Fatalf("%d imports succeeded, %d found items, %d items", ok, empty, count(t, e, `SELECT count(*) FROM items`))
	}
}
