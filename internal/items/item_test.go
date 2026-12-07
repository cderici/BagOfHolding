package items

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/cderici/depot/internal/fold"
)

// listStore records the filter and query that List passes on. Its other
// methods are those of a nil Store and are never called here.
type listStore struct {
	Store
	filter Filter
	query  Query
}

func (s *listStore) Search(_ context.Context, q Query, f Filter, _ int) ([]Summary, error) {
	s.query, s.filter = q, f
	return nil, nil
}

func (s *listStore) Browse(_ context.Context, f Filter, _ *Cursor, _ int) ([]Summary, error) {
	s.filter = f
	return nil, nil
}

func TestListCleansFilterValues(t *testing.T) {
	for _, q := range []string{"", "lamp"} {
		st := &listStore{}
		svc := NewService(st, nil)
		_, err := svc.List(context.Background(), ListRequest{Query: q, Filter: Filter{
			Owner: "  Ada  Lovelace ", Category: "Cafe\u0301", Tag: "x\u00a0 y", Location: "Garage",
		}})
		if err != nil {
			t.Fatal(err)
		}
		want := Filter{Owner: "Ada Lovelace", Category: "Caf\u00e9", Tag: "x y", Location: "Garage"}
		if st.filter != want {
			t.Errorf("query %q: the store got %+v, want %+v", q, st.filter, want)
		}
	}
}

func TestListRefusesBadText(t *testing.T) {
	long := strings.Repeat("a", fold.MaxValueLen+1)
	cases := []struct {
		r     ListRequest
		field string
	}{
		{ListRequest{Query: "lamp\x00"}, "q"},
		{ListRequest{Query: "lamp\x1b"}, "q"},
		{ListRequest{Query: "lamp\xff"}, "q"},
		{ListRequest{Filter: Filter{Owner: "a\tb"}}, "owner"},
		{ListRequest{Filter: Filter{Category: "a;b"}}, "category"},
		{ListRequest{Filter: Filter{Tag: "\xff"}}, "tag"},
		{ListRequest{Filter: Filter{Location: long}}, "location"},
		{ListRequest{Query: "lamp", Filter: Filter{Owner: "a\x00"}}, "owner"},
	}
	for _, c := range cases {
		st := &listStore{}
		_, err := NewService(st, nil).List(context.Background(), c.r)
		var inv *InvalidError
		if !errors.As(err, &inv) || inv.Field != c.field {
			t.Errorf("List(%+v) = %v, want invalid %s", c.r, err, c.field)
		}
	}
}

func TestListKeepsTabsAndLineBreaksInTheQuery(t *testing.T) {
	st := &listStore{}
	if _, err := NewService(st, nil).List(context.Background(), ListRequest{Query: "red\tlamp\r\n"}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(st.query.Words, " "); got != "red lamp" {
		t.Fatalf("words %q", got)
	}
}
