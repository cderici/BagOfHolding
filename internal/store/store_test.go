package store_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cderici/depot/internal/clock"
	"github.com/cderici/depot/internal/items"
	"github.com/cderici/depot/internal/store"
	"github.com/cderici/depot/internal/store/storetest"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"pgregory.net/rapid"
)

var (
	ctx = context.Background()
	t0  = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
)

func num(n int) *int { return &n }

type env struct {
	st    *store.Store
	svc   *items.Service
	clock *clock.Fake
	ada   int64 // a user
	bora  int64 // another user
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{st: storetest.Open(t), clock: clock.NewFake(t0)}
	e.svc = items.NewService(e.st, e.clock)
	e.ada = e.user(t, "Ada")
	e.bora = e.user(t, "Bora")
	return e
}

func (e *env) user(t *testing.T, name string) int64 {
	t.Helper()
	var id int64
	err := e.st.Pool().QueryRow(ctx, `INSERT INTO users (name, name_key, webauthn_handle, created_at)
		VALUES ($1, lower($1), uuid_send(gen_random_uuid()), $2) RETURNING id`, name, t0).Scan(&id)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (e *env) create(t *testing.T, f items.Fields) items.Item {
	t.Helper()
	it, err := e.svc.Create(ctx, e.ada, f)
	if err != nil {
		t.Fatalf("create %+v: %v", f, err)
	}
	return it
}

// valid normalizes f for calls to the store, failing the test when f
// breaks a rule.
func valid(t *testing.T, f items.Fields) items.Valid {
	t.Helper()
	v, err := items.Normalize(f)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func box(n int, contents string) items.Fields {
	return items.Fields{Number: num(n), Contents: contents}
}

func TestUserNamesAreNotEmpty(t *testing.T) {
	e := newEnv(t)
	for _, c := range []struct{ name, key string }{{"", "x"}, {"X", ""}} {
		_, err := e.st.Pool().Exec(ctx, `INSERT INTO users (name, name_key, webauthn_handle, created_at)
			VALUES ($1, $2, uuid_send(gen_random_uuid()), $3)`, c.name, c.key, t0)
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != "23514" { // check_violation
			t.Errorf("user %q with key %q: %v", c.name, c.key, err)
		}
	}
}

func TestCreateAndGet(t *testing.T) {
	e := newEnv(t)
	it := e.create(t, items.Fields{
		Number: num(42), Contents: "Lantern\r\nsanta hat ", Category: "Seasonal",
		Location: "Garage", Owners: []string{"home", "Ada"}, Tags: []string{"xmas"},
	})
	want := items.Item{
		ID: it.ID,
		Fields: items.Fields{
			Number: num(42), Contents: "Lantern\nsanta hat", Category: "Seasonal",
			Location: "Garage", Owners: []string{"Ada", "home"}, Tags: []string{"xmas"},
		},
		Version: 1, CreatedAt: t0, CreatedBy: "Ada", UpdatedAt: t0, UpdatedBy: "Ada",
	}
	if !equalItems(it, want) {
		t.Fatalf("Create = %+v\nwant %+v", it, want)
	}
	got, err := e.svc.Get(ctx, it.ID)
	if err != nil || !equalItems(got, want) {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	var st string
	if err := e.st.Pool().QueryRow(ctx, `SELECT search_text FROM items WHERE id = $1`, it.ID).Scan(&st); err != nil {
		t.Fatal(err)
	}
	if st != "42 ada home seasonal xmas garage lantern santa hat" {
		t.Fatalf("search_text = %q", st)
	}
}

func equalItems(a, b items.Item) bool {
	return a.CreatedAt.Equal(b.CreatedAt) && a.UpdatedAt.Equal(b.UpdatedAt) &&
		reflect.DeepEqual(withoutTimes(a), withoutTimes(b))
}

func withoutTimes(it items.Item) items.Item {
	it.CreatedAt, it.UpdatedAt = time.Time{}, time.Time{}
	return it
}

func TestCreateWithoutNumberAndEmptyValues(t *testing.T) {
	e := newEnv(t)
	it := e.create(t, items.Fields{Contents: "winter tires"})
	if it.Number != nil || it.Category != "" || it.Location != "" || len(it.Owners) != 0 || len(it.Tags) != 0 {
		t.Fatalf("Create = %+v", it)
	}
	var category, location *string
	err := e.st.Pool().QueryRow(ctx, `SELECT category, location FROM items WHERE id = $1`, it.ID).Scan(&category, &location)
	if err != nil || category != nil || location != nil {
		t.Fatalf("empty values must be stored as NULL: %v %v %v", category, location, err)
	}
}

func TestGetMissing(t *testing.T) {
	e := newEnv(t)
	if _, err := e.svc.Get(ctx, 12345); !errors.Is(err, items.ErrNotFound) {
		t.Fatalf("Get = %v", err)
	}
}

func TestInvalidFieldsAreNotStored(t *testing.T) {
	e := newEnv(t)
	_, err := e.svc.Create(ctx, e.ada, items.Fields{Contents: "  "})
	var inv *items.InvalidError
	if !errors.As(err, &inv) || inv.Field != "contents" {
		t.Fatalf("Create = %v", err)
	}
	if n := count(t, e, `SELECT count(*) FROM items`); n != 0 {
		t.Fatalf("%d rows", n)
	}
}

func count(t *testing.T, e *env, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := e.st.Pool().QueryRow(ctx, sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestNumberTaken(t *testing.T) {
	e := newEnv(t)
	first := e.create(t, box(7, "a"))
	_, err := e.svc.Create(ctx, e.ada, box(7, "b"))
	var taken *items.NumberTakenError
	if !errors.As(err, &taken) || taken.Number != 7 || taken.ID != first.ID {
		t.Fatalf("Create = %v", err)
	}
	other := e.create(t, box(8, "c"))
	_, err = e.svc.Update(ctx, e.ada, other.ID, other.Version, items.Patch{Number: items.Set(num(7))})
	if !errors.As(err, &taken) || taken.ID != first.ID {
		t.Fatalf("Update = %v", err)
	}
	if got, _ := e.svc.Get(ctx, other.ID); *got.Number != 8 || got.Version != 1 {
		t.Fatalf("failed update changed the item: %+v", got)
	}
	// A deleted box that had the number isn't named.
	gone := e.create(t, box(9, "gone"))
	if err := e.svc.Delete(ctx, e.ada, gone.ID, 1); err != nil {
		t.Fatal(err)
	}
	holder := e.create(t, box(9, "holder"))
	if _, err = e.svc.Create(ctx, e.ada, box(9, "d")); !errors.As(err, &taken) || taken.ID != holder.ID {
		t.Fatalf("Create after a deleted holder = %v", err)
	}
}

// TestNumberFreedDuringWrite deletes the item that has a number between a
// write's failure and the lookup of that item: the write runs again and
// takes the number.
func TestNumberFreedDuringWrite(t *testing.T) {
	for _, update := range []bool{false, true} {
		e := newEnv(t)
		holder := e.create(t, box(7, "holder"))
		other := e.create(t, box(8, "other"))
		lookups := 0
		store.WrapHolder(e.st, func(lookup store.HolderLookup) store.HolderLookup {
			return func(ctx context.Context, n int) (int64, bool, error) {
				if lookups++; lookups == 1 {
					if err := e.svc.Delete(ctx, e.bora, holder.ID, 1); err != nil {
						return 0, false, err
					}
				}
				return lookup(ctx, n)
			}
		})
		var got items.Item
		var err error
		if update {
			got, err = e.svc.Update(ctx, e.ada, other.ID, 1, items.Patch{Number: items.Set(num(7))})
		} else {
			got, err = e.svc.Create(ctx, e.ada, box(7, "new"))
		}
		if err != nil || got.Number == nil || *got.Number != 7 || lookups != 1 {
			t.Fatalf("update %v: %+v, %v after %d lookups", update, got, err, lookups)
		}
	}
}

// TestNumberFreedTooOften makes every lookup miss the item that has the
// number: the write gives up after three attempts with an error that
// names no item.
func TestNumberFreedTooOften(t *testing.T) {
	e := newEnv(t)
	e.create(t, box(7, "holder"))
	lookups := 0
	store.WrapHolder(e.st, func(store.HolderLookup) store.HolderLookup {
		return func(context.Context, int) (int64, bool, error) { lookups++; return 0, false, nil }
	})
	_, err := e.svc.Create(ctx, e.ada, box(7, "new"))
	want := "store: number 7 was taken by 3 items that were deleted during the write; try again"
	var taken *items.NumberTakenError
	if err == nil || err.Error() != want || errors.As(err, &taken) || lookups != 3 {
		t.Fatalf("Create = %v after %d lookups", err, lookups)
	}
	if n := count(t, e, `SELECT count(*) FROM items WHERE number = 7`); n != 1 {
		t.Fatalf("%d items with number 7", n)
	}
}

func TestUpdate(t *testing.T) {
	e := newEnv(t)
	it := e.create(t, items.Fields{Number: num(1), Contents: "old", Category: "Books", Location: "Attic", Owners: []string{"Ada"}, Tags: []string{"t"}})
	e.clock.Advance(time.Hour)
	got, err := e.svc.Update(ctx, e.bora, it.ID, 1, items.Patch{
		Contents: items.Set("new  "), Location: items.Set(""), Tags: items.Set([]string{"b", "a", "A"}),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := items.Item{
		ID:      it.ID,
		Fields:  items.Fields{Number: num(1), Contents: "new", Category: "Books", Owners: []string{"Ada"}, Tags: []string{"a", "b"}},
		Version: 2, CreatedAt: t0, CreatedBy: "Ada", UpdatedAt: t0.Add(time.Hour), UpdatedBy: "Bora",
	}
	if !equalItems(got, want) {
		t.Fatalf("Update = %+v\nwant %+v", got, want)
	}
	got, err = e.svc.Update(ctx, e.bora, it.ID, 2, items.Patch{Number: items.Set[*int](nil)})
	if err != nil || got.Number != nil || got.Version != 3 {
		t.Fatalf("clearing the number: %+v, %v", got, err)
	}
	var inv *items.InvalidError
	if _, err := e.svc.Update(ctx, e.bora, it.ID, 3, items.Patch{Contents: items.Set("")}); !errors.As(err, &inv) || inv.Field != "contents" {
		t.Fatalf("an item without a number and contents: %v", err)
	}
}

func TestUpdateConflictAndMissing(t *testing.T) {
	e := newEnv(t)
	it := e.create(t, box(1, "a"))
	cur, err := e.svc.Update(ctx, e.ada, it.ID, 1, items.Patch{Contents: items.Set("b")})
	if err != nil {
		t.Fatal(err)
	}
	_, err = e.svc.Update(ctx, e.bora, it.ID, 1, items.Patch{Contents: items.Set("c")})
	var conflict *items.ConflictError
	if !errors.As(err, &conflict) || !equalItems(conflict.Current, cur) {
		t.Fatalf("Update with an old version = %v", err)
	}
	// A delete with the version from before the update fails the same way.
	if err := e.svc.Delete(ctx, e.bora, it.ID, 1); !errors.As(err, &conflict) || !equalItems(conflict.Current, cur) {
		t.Fatalf("Delete with an old version = %v", err)
	}
	if _, err := e.svc.Update(ctx, e.bora, 999, 1, items.Patch{}); !errors.Is(err, items.ErrNotFound) {
		t.Fatalf("Update of a missing item = %v", err)
	}
	// The store checks the version itself, for a change that passed the
	// service's check just before another one.
	_, err = e.st.UpdateItem(ctx, it.ID, 1, valid(t, items.Fields{Number: num(1), Contents: "d"}), e.bora, t0)
	if !errors.As(err, &conflict) || conflict.Current.Version != 2 {
		t.Fatalf("store UpdateItem with an old version = %v", err)
	}
}

// race runs a and b at the same time and returns their errors.
func race(a, b func() error) (errA, errB error) {
	var wg sync.WaitGroup
	start := make(chan struct{})
	wg.Add(2)
	go func() { defer wg.Done(); <-start; errA = a() }()
	go func() { defer wg.Done(); <-start; errB = b() }()
	close(start)
	wg.Wait()
	return errA, errB
}

func TestConcurrentUpdatesOneWins(t *testing.T) {
	e := newEnv(t)
	for range 20 {
		it := e.create(t, items.Fields{Contents: "x"})
		update := func(text string) func() error {
			v := valid(t, items.Fields{Contents: text})
			return func() error {
				_, err := e.st.UpdateItem(ctx, it.ID, 1, v, e.ada, t0)
				return err
			}
		}
		errA, errB := race(update("a"), update("b"))
		var conflict *items.ConflictError
		if (errA == nil) == (errB == nil) {
			t.Fatalf("errors %v, %v: exactly one update must win", errA, errB)
		}
		loser := errA
		if loser == nil {
			loser = errB
		}
		if !errors.As(loser, &conflict) || conflict.Current.Version != 2 {
			t.Fatalf("loser got %v", loser)
		}
	}
}

// lockRow runs change on the item in a transaction of its own and leaves
// that transaction open, so the row stays locked until commit is called.
// A test that fails before commit rolls the transaction back, so closing
// the store doesn't wait for its connection.
func lockRow(t *testing.T, e *env, change string, id int64) (commit func()) {
	t.Helper()
	tx, err := e.st.Pool().Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { tx.Rollback(ctx) }) // does nothing after a commit
	if _, err := tx.Exec(ctx, change, id); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// waitForLockWait waits, at most 10 seconds, until at least n statements
// of the test database wait for a lock.
func waitForLockWait(t *testing.T, e *env, n int) {
	t.Helper()
	for range 1000 {
		if count(t, e, `SELECT count(*) FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'`) >= n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("fewer than %d statements wait for a lock after 10 seconds", n)
}

// TestDeleteLosesToUpdate starts a delete while an update of the same
// version holds the row: the delete waits, and then gets a conflict with
// the updated item.
func TestDeleteLosesToUpdate(t *testing.T) {
	e := newEnv(t)
	it := e.create(t, items.Fields{Contents: "x"})
	commit := lockRow(t, e, `UPDATE live_items SET contents = 'y', search_text = 'y', version = version + 1
		WHERE id = $1 AND version = 1`, it.ID)
	done := make(chan error, 1)
	go func() { done <- e.st.DeleteItem(ctx, it.ID, 1, e.bora, t0) }()
	waitForLockWait(t, e, 1)
	commit()
	err := <-done
	var conflict *items.ConflictError
	if !errors.As(err, &conflict) || conflict.Current.Version != 2 || conflict.Current.Contents != "y" {
		t.Fatalf("losing delete got %v", err)
	}
}

// TestUpdateLosesToDelete starts an update while a delete of the same
// version holds the row: the update waits, and then finds no item.
func TestUpdateLosesToDelete(t *testing.T) {
	e := newEnv(t)
	it := e.create(t, items.Fields{Contents: "x"})
	commit := lockRow(t, e, `UPDATE live_items SET deleted_at = now(), version = version + 1
		WHERE id = $1 AND version = 1`, it.ID)
	v := valid(t, items.Fields{Contents: "y"})
	done := make(chan error, 1)
	go func() {
		_, err := e.st.UpdateItem(ctx, it.ID, 1, v, e.ada, t0)
		done <- err
	}()
	waitForLockWait(t, e, 1)
	commit()
	if err := <-done; !errors.Is(err, items.ErrNotFound) {
		t.Fatalf("losing update got %v", err)
	}
}

func TestDelete(t *testing.T) {
	e := newEnv(t)
	it := e.create(t, items.Fields{Number: num(42), Contents: "santa hat", Category: "Seasonal", Owners: []string{"Ada"}})
	keep := e.create(t, box(3, "kept"))
	if err := e.svc.Delete(ctx, e.bora, it.ID, 2); !isConflict(err, 1) {
		t.Fatalf("Delete with a wrong version = %v", err)
	}

	e.clock.Advance(time.Minute)
	if err := e.svc.Delete(ctx, e.bora, it.ID, 1); err != nil {
		t.Fatal(err)
	}

	// The row stays, marked, with the user who deleted it.
	var deletedAt time.Time
	var deletedBy int64
	var version int
	err := e.st.Pool().QueryRow(ctx, `SELECT deleted_at, deleted_by, version FROM items WHERE id = $1`, it.ID).
		Scan(&deletedAt, &deletedBy, &version)
	if err != nil || !deletedAt.Equal(t0.Add(time.Minute)) || deletedBy != e.bora || version != 2 {
		t.Fatalf("deleted row: %v %v %v %v", deletedAt, deletedBy, version, err)
	}

	// Every read leaves it out.
	if _, err := e.svc.Get(ctx, it.ID); !errors.Is(err, items.ErrNotFound) {
		t.Errorf("Get = %v", err)
	}
	if ids := listIDs(t, e, items.ListRequest{}); !reflect.DeepEqual(ids, []int64{keep.ID}) {
		t.Errorf("browse = %v", ids)
	}
	if ids := listIDs(t, e, items.ListRequest{Query: "santa"}); len(ids) != 0 {
		t.Errorf("search = %v", ids)
	}
	if ids := listIDs(t, e, items.ListRequest{Query: "42"}); len(ids) != 0 {
		t.Errorf("number search = %v", ids)
	}
	v, err := e.svc.Values(ctx)
	if err != nil || len(v.Owners) != 0 || len(v.Categories) != 0 {
		t.Errorf("Values = %+v, %v", v, err)
	}
	if n, ok, err := e.svc.NextNumber(ctx); n != 4 || !ok || err != nil {
		t.Errorf("NextNumber = %d, %v, %v", n, ok, err)
	}

	// Changes see it as missing.
	if err := e.svc.Delete(ctx, e.bora, it.ID, 2); !errors.Is(err, items.ErrNotFound) {
		t.Errorf("second Delete = %v", err)
	}
	if _, err := e.svc.Update(ctx, e.ada, it.ID, 1, items.Patch{Contents: items.Set("x")}); !errors.Is(err, items.ErrNotFound) {
		t.Errorf("Update with the version from before the delete = %v", err)
	}
	if _, err := e.st.UpdateItem(ctx, it.ID, 2, valid(t, items.Fields{Number: num(42), Contents: "x"}), e.ada, t0); !errors.Is(err, items.ErrNotFound) {
		t.Errorf("store UpdateItem = %v", err)
	}

	// Its number is free for a new box.
	again := e.create(t, box(42, "new box 42"))
	if ids := listIDs(t, e, items.ListRequest{Query: "42"}); len(ids) != 1 || ids[0] != again.ID {
		t.Errorf("number search after reuse = %v", ids)
	}
}

func isConflict(err error, version int) bool {
	var c *items.ConflictError
	return errors.As(err, &c) && c.Current.Version == version
}

func listIDs(t *testing.T, e *env, r items.ListRequest) []int64 {
	t.Helper()
	p, err := e.svc.List(ctx, r)
	if err != nil {
		t.Fatalf("List(%+v): %v", r, err)
	}
	ids := []int64{}
	for _, en := range p.Entries {
		ids = append(ids, en.ID)
	}
	return ids
}

func TestNextNumber(t *testing.T) {
	e := newEnv(t)
	if n, ok, err := e.svc.NextNumber(ctx); n != 0 || !ok || err != nil {
		t.Fatalf("empty: %d, %v, %v", n, ok, err)
	}
	e.create(t, items.Fields{Contents: "no number"})
	if n, ok, _ := e.svc.NextNumber(ctx); n != 0 || !ok {
		t.Fatalf("only unnumbered items: %d, %v", n, ok)
	}
	e.create(t, box(5, "a"))
	e.create(t, box(2, "b"))
	if n, ok, _ := e.svc.NextNumber(ctx); n != 6 || !ok {
		t.Fatalf("got %d, %v, want 6", n, ok)
	}
	e.create(t, box(items.MaxNumber, "last"))
	if n, ok, _ := e.svc.NextNumber(ctx); ok {
		t.Fatalf("after the largest number: %d, %v", n, ok)
	}
}

// TestSearchTable checks the table of DESIGN.md, "Matching and ranking".
func TestSearchTable(t *testing.T) {
	e := newEnv(t)
	santa := e.create(t, box(1, "lantern santa hat wreath lights"))
	cocuk := e.create(t, box(2, "Çocuk kıyafetleri"))
	kazak := e.create(t, box(3, "kazaklar ve atkılar"))
	xmas := e.create(t, box(4, "christmas decorations"))
	e.create(t, box(5, "quilts blankets"))
	b42 := e.create(t, box(42, "tools"))
	e.create(t, box(142, "paint"))
	b7 := e.create(t, box(7, "cables"))

	cases := []struct {
		q    string
		want []int64
	}{
		{"santa", []int64{santa.ID}},
		{"cocuk", []int64{cocuk.ID}},
		{"ÇOCUK", []int64{cocuk.ID}},
		{"kazak", []int64{kazak.ID}},
		{"christms", []int64{xmas.ID}},
		{"chrismas", []int64{xmas.ID}},
		{"decroations", []int64{xmas.ID}},
		{"chirstmas", []int64{xmas.ID}},
		{"blnaket", []int64{}},
		{"42", []int64{b42.ID}},
		{"box 42", []int64{b42.ID}},
		{"007", []int64{b7.ID}},
		{"lamp", []int64{santa.ID}},
		{"santa hat", []int64{santa.ID}},
		{"santa cables", []int64{}},
	}
	for _, c := range cases {
		if got := listIDs(t, e, items.ListRequest{Query: c.q}); !reflect.DeepEqual(got, c.want) {
			t.Errorf("search %q = %v, want %v", c.q, got, c.want)
		}
	}
}

func TestSearchRanking(t *testing.T) {
	e := newEnv(t)
	// Exact word matches score 1; "lamps" matches "lamp" less well.
	weak := e.create(t, box(9, "lamps"))
	strong2 := e.create(t, box(8, "lamp"))
	strong1 := e.create(t, box(3, "lamp"))
	unnumbered := e.create(t, items.Fields{Contents: "lamp"})
	numbered := e.create(t, box(11, "shelf"))
	got := listIDs(t, e, items.ListRequest{Query: "lamp"})
	want := []int64{strong1.ID, strong2.ID, unnumbered.ID, weak.ID}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("lamp: %v, want %v", got, want)
	}
	// The number lookup comes first, even without a fuzzy match.
	got = listIDs(t, e, items.ListRequest{Query: "#11"})
	if !reflect.DeepEqual(got, []int64{numbered.ID}) {
		t.Fatalf("#11: %v", got)
	}
	// "8" matches box 8 by number and nothing else.
	got = listIDs(t, e, items.ListRequest{Query: "8"})
	if !reflect.DeepEqual(got, []int64{strong2.ID}) {
		t.Fatalf("8: %v", got)
	}
}

// TestSearchOrderRules pins each ordering rule with a case that only that
// rule decides.
func TestSearchOrderRules(t *testing.T) {
	e := newEnv(t)
	// Every word counts: both items match "santa" exactly, and only box 2
	// matches "wreath" exactly.
	wreathx := e.create(t, box(1, "santa wreathx"))
	wreath := e.create(t, box(2, "santa wreath"))
	// The looked-up number comes first even when another item's text
	// matches the digits better: "042 screws" matches "042" exactly, box
	// 42's text doesn't.
	screws := e.create(t, items.Fields{Contents: "042 screws"})
	b42 := e.create(t, box(42, "b"))
	// Equal scores and no numbers: by id.
	lamp1 := e.create(t, items.Fields{Contents: "lamp"})
	lamp2 := e.create(t, items.Fields{Contents: "lamp"})
	cases := []struct {
		q    string
		want []int64
	}{
		{"santa wreath", []int64{wreath.ID, wreathx.ID}},
		{"042", []int64{b42.ID, screws.ID}},
		{"lamp", []int64{lamp1.ID, lamp2.ID}},
	}
	for _, c := range cases {
		if got := listIDs(t, e, items.ListRequest{Query: c.q}); !reflect.DeepEqual(got, c.want) {
			t.Errorf("search %q = %v, want %v", c.q, got, c.want)
		}
	}
}

func TestSearchNumberFirstThenDigits(t *testing.T) {
	e := newEnv(t)
	b420 := e.create(t, box(420, "a"))
	text := e.create(t, items.Fields{Contents: "42 screws"})
	b42 := e.create(t, box(42, "b"))
	got := listIDs(t, e, items.ListRequest{Query: "42"})
	want := []int64{b42.ID, text.ID, b420.ID}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("42: %v, want %v", got, want)
	}
}

func TestSearchLimitAndExcerpts(t *testing.T) {
	e := newEnv(t)
	for i := range 101 {
		e.create(t, box(i, "one two three four five six santa hat"))
	}
	p, err := e.svc.List(ctx, items.ListRequest{Query: "santa"})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Entries) != 100 || !p.More || p.Next != nil {
		t.Fatalf("%d entries, More %v, Next %v", len(p.Entries), p.More, p.Next)
	}
	if p.Entries[0].Excerpt != "…four five six santa hat" || *p.Entries[0].Number != 0 {
		t.Fatalf("first entry %+v", p.Entries[0])
	}
	p, err = e.svc.List(ctx, items.ListRequest{Query: "santa", Filter: items.Filter{Location: "nowhere"}})
	if err != nil || len(p.Entries) != 0 || p.More {
		t.Fatalf("filtered: %+v, %v", p, err)
	}
}

func TestSearchErrors(t *testing.T) {
	e := newEnv(t)
	var inv *items.InvalidError
	for _, q := range []string{"!!!", "a b c d e f g h i"} {
		if _, err := e.svc.List(ctx, items.ListRequest{Query: q}); !errors.As(err, &inv) || inv.Field != "q" {
			t.Errorf("List(%q) = %v", q, err)
		}
	}
	if _, err := e.svc.List(ctx, items.ListRequest{Query: "x", After: &items.Cursor{ID: 1}}); !errors.As(err, &inv) || inv.Field != "after" {
		t.Errorf("search with a cursor = %v", err)
	}
	for _, limit := range []int{-1, 10} {
		if _, err := e.svc.List(ctx, items.ListRequest{Query: "x", Limit: limit}); !errors.As(err, &inv) || inv.Field != "limit" {
			t.Errorf("search with limit %d = %v", limit, err)
		}
	}
	for _, limit := range []int{-1, 101} {
		if _, err := e.svc.List(ctx, items.ListRequest{Limit: limit}); !errors.As(err, &inv) || inv.Field != "limit" {
			t.Errorf("limit %d = %v", limit, err)
		}
	}
}

func TestFilters(t *testing.T) {
	e := newEnv(t)
	a := e.create(t, items.Fields{Number: num(1), Contents: "a", Category: "Books", Location: "Attic", Owners: []string{"Ada", "home"}, Tags: []string{"old"}})
	b := e.create(t, items.Fields{Number: num(2), Contents: "b", Category: "Books", Location: "Garage", Owners: []string{"Bora"}, Tags: []string{"old", "heavy"}})
	c := e.create(t, items.Fields{Number: num(3), Contents: "c", Category: "Tools", Location: "Garage", Owners: []string{"home"}})
	cases := []struct {
		f    items.Filter
		want []int64
	}{
		{items.Filter{}, []int64{a.ID, b.ID, c.ID}},
		{items.Filter{Owner: "home"}, []int64{a.ID, c.ID}},
		{items.Filter{Owner: "Home"}, []int64{}}, // exact stored values
		{items.Filter{Category: "Books"}, []int64{a.ID, b.ID}},
		{items.Filter{Tag: "old"}, []int64{a.ID, b.ID}},
		{items.Filter{Location: "Garage"}, []int64{b.ID, c.ID}},
		{items.Filter{Category: "Books", Location: "Garage"}, []int64{b.ID}},
		{items.Filter{Owner: "home", Tag: "heavy"}, []int64{}},
	}
	for _, c := range cases {
		if got := listIDs(t, e, items.ListRequest{Filter: c.f}); !reflect.DeepEqual(got, c.want) {
			t.Errorf("browse %+v = %v, want %v", c.f, got, c.want)
		}
	}
	// "old" matches a and b by their tag; the filters narrow the search
	// the same way they narrow browsing.
	search := []struct {
		f    items.Filter
		want []int64
	}{
		{items.Filter{}, []int64{a.ID, b.ID}},
		{items.Filter{Location: "Garage"}, []int64{b.ID}},
		{items.Filter{Owner: "home"}, []int64{a.ID}},
		{items.Filter{Tag: "heavy"}, []int64{b.ID}},
		{items.Filter{Category: "Tools"}, []int64{}},
	}
	for _, c := range search {
		if got := listIDs(t, e, items.ListRequest{Query: "old", Filter: c.f}); !reflect.DeepEqual(got, c.want) {
			t.Errorf("search old %+v = %v, want %v", c.f, got, c.want)
		}
	}
	if got := listIDs(t, e, items.ListRequest{Query: "garage", Filter: items.Filter{Owner: "home"}}); !reflect.DeepEqual(got, []int64{c.ID}) {
		t.Errorf("search garage, owner home = %v", got)
	}
}

func TestBrowsePages(t *testing.T) {
	e := newEnv(t)
	b1 := e.create(t, box(1, "a"))
	u1 := e.create(t, items.Fields{Contents: "unnumbered 1"})
	b5 := e.create(t, box(5, "b"))
	u2 := e.create(t, items.Fields{Contents: "unnumbered 2"})
	b3 := e.create(t, box(3, "c"))
	want := []int64{b1.ID, b3.ID, b5.ID, u1.ID, u2.ID}

	var got []int64
	var after *items.Cursor
	pages := 0
	for {
		p, err := e.svc.List(ctx, items.ListRequest{After: after, Limit: 2})
		if err != nil {
			t.Fatal(err)
		}
		pages++
		for _, en := range p.Entries {
			got = append(got, en.ID)
		}
		if p.Next == nil {
			break
		}
		after = p.Next
	}
	if !reflect.DeepEqual(got, want) || pages != 3 {
		t.Fatalf("pages %d, ids %v, want %v", pages, got, want)
	}
	p, err := e.svc.List(ctx, items.ListRequest{Limit: 5})
	if err != nil || len(p.Entries) != 5 || p.Next != nil {
		t.Fatalf("exactly one full page: %d entries, next %v, %v", len(p.Entries), p.Next, err)
	}
	p, err = e.svc.List(ctx, items.ListRequest{})
	if err != nil || len(p.Entries) != 5 || p.Entries[3].Excerpt != "unnumbered 1" {
		t.Fatalf("default page: %+v, %v", p, err)
	}
}

func TestValues(t *testing.T) {
	e := newEnv(t)
	e.create(t, items.Fields{Number: num(1), Contents: "a", Category: "Books", Location: "Attic", Owners: []string{"Ada", "home"}, Tags: []string{"zeta", "Çocuk"}})
	e.create(t, items.Fields{Number: num(2), Contents: "b", Category: "books", Location: "Attic", Owners: []string{"home"}, Tags: []string{"alpha"}})
	e.create(t, items.Fields{Number: num(3), Contents: "c"})
	v, err := e.svc.Values(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := items.Values{
		Owners:     []items.ValueCount{{Value: "Ada", Count: 1}, {Value: "home", Count: 2}},
		Categories: []items.ValueCount{{Value: "Books", Count: 1}, {Value: "books", Count: 1}},
		Tags:       []items.ValueCount{{Value: "alpha", Count: 1}, {Value: "zeta", Count: 1}, {Value: "Çocuk", Count: 1}},
		Locations:  []items.ValueCount{{Value: "Attic", Count: 2}},
	}
	if !reflect.DeepEqual(v, want) {
		t.Fatalf("Values = %+v\nwant %+v", v, want)
	}
}

// TestSearchTextProperty runs random creates, updates and deletes and
// checks that every row's search_text, deleted rows too, equals the
// folding of its fields.
func TestSearchTextProperty(t *testing.T) {
	e := newEnv(t)
	word := rapid.SampledFrom([]string{"Çocuk", "kazak", "İzmir", "box", "lamp", "Ø", ""})
	fields := rapid.Custom(func(t *rapid.T) items.Fields {
		f := items.Fields{
			Contents: strings.Join(rapid.SliceOfN(word, 1, 4).Draw(t, "contents"), " ") + "x",
			Category: word.Draw(t, "category"),
			Location: word.Draw(t, "location"),
			Owners:   rapid.SliceOfN(word, 0, 3).Draw(t, "owners"),
			Tags:     rapid.SliceOfN(word, 0, 3).Draw(t, "tags"),
		}
		if rapid.Bool().Draw(t, "numbered") {
			f.Number = num(rapid.IntRange(0, 30).Draw(t, "number"))
		}
		return f
	})
	rapid.Check(t, func(rt *rapid.T) {
		if _, err := e.st.Pool().Exec(ctx, `TRUNCATE items CASCADE`); err != nil {
			rt.Fatal(err)
		}
		var ids []int64
		for i := range rapid.IntRange(1, 12).Draw(rt, "ops") {
			op := rapid.IntRange(0, 2).Draw(rt, "op")
			var taken *items.NumberTakenError
			if op == 0 || len(ids) == 0 {
				it, err := e.svc.Create(ctx, e.ada, fields.Draw(rt, "create"))
				if err == nil {
					ids = append(ids, it.ID)
				} else if !errors.As(err, &taken) {
					rt.Fatalf("op %d: create: %v", i, err)
				}
				continue
			}
			id := ids[rapid.IntRange(0, len(ids)-1).Draw(rt, "target")]
			cur, err := e.svc.Get(ctx, id)
			if err != nil {
				continue // deleted
			}
			if op == 1 {
				f := fields.Draw(rt, "update")
				_, err := e.svc.Update(ctx, e.bora, id, cur.Version, items.Patch{
					Number: items.Set(f.Number), Contents: items.Set(f.Contents), Category: items.Set(f.Category),
					Location: items.Set(f.Location), Owners: items.Set(f.Owners), Tags: items.Set(f.Tags),
				})
				if err != nil && !errors.As(err, &taken) {
					rt.Fatalf("op %d: update: %v", i, err)
				}
			} else if err := e.svc.Delete(ctx, e.bora, id, cur.Version); err != nil {
				rt.Fatalf("op %d: delete: %v", i, err)
			}
		}
		rows, err := e.st.Pool().Query(ctx, `SELECT number, contents, coalesce(category, ''), coalesce(location, ''), owners, tags, search_text FROM items`)
		if err != nil {
			rt.Fatal(err)
		}
		var f items.Fields
		var st string
		_, err = pgx.ForEachRow(rows, []any{&f.Number, &f.Contents, &f.Category, &f.Location, &f.Owners, &f.Tags, &st}, func() error {
			if want := store.SearchText(f); st != want {
				rt.Fatalf("search_text %q, want %q for %+v", st, want, f)
			}
			return nil
		})
		if err != nil {
			rt.Fatal(err)
		}
	})
}

func TestPing(t *testing.T) {
	st, err := store.Open(ctx, storetest.MigratedURL(t))
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Ping(ctx); err != nil {
		t.Fatalf("ping an open store: %v", err)
	}
	st.Close()
	if err := st.Ping(ctx); err == nil {
		t.Fatal("ping a closed store succeeded")
	}
}
