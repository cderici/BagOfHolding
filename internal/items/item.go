package items

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/cderici/depot/internal/clock"
	"github.com/cderici/depot/internal/fold"
)

// Item is an item as stored, with its fields and history.
type Item struct {
	ID int64
	Fields
	Version   int
	CreatedAt time.Time
	CreatedBy string // the user's name; "" for an imported item
	UpdatedAt time.Time
	UpdatedBy string  // the user's name; "" for an imported item
	Photos    []Photo // oldest first; nil when there are none
}

// Summary is what a list of items needs from the store.
type Summary struct {
	ID int64
	Fields
	UpdatedAt  time.Time
	UpdatedBy  string
	CoverPhoto *int64 // the oldest photo; nil when there are none
	PhotoCount int
}

// Entry is one item in a list, with an excerpt instead of the contents.
type Entry struct {
	ID         int64
	Number     *int
	Excerpt    string
	Category   string
	Location   string
	Owners     []string
	Tags       []string
	UpdatedAt  time.Time
	UpdatedBy  string
	CoverPhoto *int64 // the oldest photo; nil when there are none
	PhotoCount int
}

// Filter narrows a list to items with exact stored values. An empty
// field doesn't filter.
type Filter struct {
	Owner, Category, Tag, Location string
}

// Cursor is the position after the last entry of a browsing page.
type Cursor struct {
	Number *int // the entry's number; nil for an item without a number
	ID     int64
}

// ValueCount is a list value in use and the number of items that have it.
type ValueCount struct {
	Value string
	Count int
}

// Values are the list values in use, each list sorted by key.
type Values struct {
	Owners, Categories, Tags, Locations []ValueCount
}

var ErrNotFound = errors.New("not found")

// ErrNotEmpty reports an import into a database that has items.
var ErrNotEmpty = errors.New("the database already has items")

// ConflictError reports a change that named an older version of an item.
type ConflictError struct {
	Current Item
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("item %d has version %d", e.Current.ID, e.Current.Version)
}

// NumberTakenError reports a number that another item already has.
type NumberTakenError struct {
	Number int
	ID     int64 // the item that has the number
}

func (e *NumberTakenError) Error() string {
	return fmt.Sprintf("number %d is taken by item %d", e.Number, e.ID)
}

// Store keeps items. It sees only items that are not deleted. Its
// methods report ErrNotFound, *ConflictError, *NumberTakenError and
// ErrNotEmpty; any other error is a failure of the store.
type Store interface {
	// CreateItem stores a new item.
	CreateItem(ctx context.Context, f Valid, by int64, at time.Time) (Item, error)
	// Item returns one item.
	Item(ctx context.Context, id int64) (Item, error)
	// UpdateItem replaces the fields of the item that has the given
	// version, and raises its version.
	UpdateItem(ctx context.Context, id int64, version int, f Valid, by int64, at time.Time) (Item, error)
	// DeleteItem marks the item that has the given version as deleted.
	DeleteItem(ctx context.Context, id int64, version int, by int64, at time.Time) error
	// Search returns at most limit items that match q and f, best first.
	Search(ctx context.Context, q Query, f Filter, limit int) ([]Summary, error)
	// Browse returns at most limit items that match f, by number, items
	// without a number last, starting after the cursor (nil: from the
	// start).
	Browse(ctx context.Context, f Filter, after *Cursor, limit int) ([]Summary, error)
	// Values returns the list values in use.
	Values(ctx context.Context) (Values, error)
	// MaxNumber returns the largest number of an item, or nil when no
	// item has a number.
	MaxNumber(ctx context.Context) (*int, error)
	// AddPhoto stores a photo of the item and raises the item's version;
	// it returns the photo and the new version.
	AddPhoto(ctx context.Context, itemID int64, p NewPhoto, by int64, at time.Time) (Photo, int, error)
	// DeletePhoto marks a photo as deleted and raises its item's version,
	// which it returns.
	DeletePhoto(ctx context.Context, photoID int64, by int64, at time.Time) (int, error)
	// PhotoJPEG returns the JPEG of a photo, or of its thumbnail.
	PhotoJPEG(ctx context.Context, photoID int64, thumb bool) ([]byte, error)
	// ImportItems stores new items without authors, in order, in one
	// transaction. It returns ErrNotEmpty, and stores nothing, when there
	// are items already.
	ImportItems(ctx context.Context, vs []Valid, at time.Time) error
}

const (
	SearchLimit = 100 // the most items a search returns
	PageSize    = 50  // the default size of a browsing page
	MaxPageSize = 100
)

// Service applies the item rules on top of a Store.
type Service struct {
	store Store
	clock clock.Clock
}

func NewService(s Store, c clock.Clock) *Service { return &Service{store: s, clock: c} }

// now returns the time in the precision Postgres stores.
func (s *Service) now() time.Time { return s.clock.Now().Truncate(time.Microsecond) }

// Create checks f and stores it as a new item made by the user by.
func (s *Service) Create(ctx context.Context, by int64, f Fields) (Item, error) {
	v, err := Normalize(f)
	if err != nil {
		return Item{}, err
	}
	return s.store.CreateItem(ctx, v, by, s.now())
}

// Get returns one item.
func (s *Service) Get(ctx context.Context, id int64) (Item, error) {
	return s.store.Item(ctx, id)
}

// Update applies p to the item that has the given version.
func (s *Service) Update(ctx context.Context, by, id int64, version int, p Patch) (Item, error) {
	cur, err := s.store.Item(ctx, id)
	if err != nil {
		return Item{}, err
	}
	if cur.Version != version {
		return Item{}, &ConflictError{Current: cur}
	}
	v, err := Normalize(p.Apply(cur.Fields))
	if err != nil {
		return Item{}, err
	}
	return s.store.UpdateItem(ctx, id, version, v, by, s.now())
}

// Delete marks the item that has the given version as deleted.
func (s *Service) Delete(ctx context.Context, by, id int64, version int) error {
	return s.store.DeleteItem(ctx, id, version, by, s.now())
}

// ListRequest asks for a page of items.
type ListRequest struct {
	Query  string // the text of the search box; "" browses
	Filter Filter
	After  *Cursor // browsing only
	Limit  int     // browsing only; 0 means PageSize
}

// Page is one answer to a ListRequest.
type Page struct {
	Entries []Entry
	// More is true when a search matched more than SearchLimit items.
	More bool
	// Next is where the next browsing page starts; nil on the last page.
	Next *Cursor
}

// List browses or searches, depending on the query. The query text
// follows the rules for every text input, and the filter values are
// cleaned like stored list values, so they match the stored spellings.
func (s *Service) List(ctx context.Context, r ListRequest) (Page, error) {
	text, err := fold.Input(r.Query)
	if err != nil {
		return Page{}, &InvalidError{Field: "q", Reason: err.Error()}
	}
	q, err := ParseQuery(text)
	if err != nil {
		return Page{}, &InvalidError{Field: "q", Reason: err.Error()}
	}
	if r.Filter, err = cleanFilter(r.Filter); err != nil {
		return Page{}, err
	}
	if q.Browse() {
		limit := r.Limit
		if limit == 0 {
			limit = PageSize
		}
		if limit < 1 || limit > MaxPageSize {
			return Page{}, invalid("limit", "must be from 1 to %d", MaxPageSize)
		}
		rows, err := s.store.Browse(ctx, r.Filter, r.After, limit+1)
		if err != nil {
			return Page{}, err
		}
		var p Page
		if len(rows) > limit {
			rows = rows[:limit]
			last := rows[limit-1]
			p.Next = &Cursor{Number: last.Number, ID: last.ID}
		}
		p.Entries = entries(rows, nil)
		return p, nil
	}
	if r.After != nil {
		return Page{}, invalid("after", "applies only to browsing")
	}
	if r.Limit != 0 {
		return Page{}, invalid("limit", "applies only to browsing")
	}
	rows, err := s.store.Search(ctx, q, r.Filter, SearchLimit+1)
	if err != nil {
		return Page{}, err
	}
	var p Page
	if len(rows) > SearchLimit {
		rows, p.More = rows[:SearchLimit], true
	}
	p.Entries = entries(rows, q.Words)
	return p, nil
}

// cleanFilter applies fold.Value to each filter value.
func cleanFilter(f Filter) (Filter, error) {
	for _, v := range []struct {
		field string
		value *string
	}{{"owner", &f.Owner}, {"category", &f.Category}, {"tag", &f.Tag}, {"location", &f.Location}} {
		clean, err := fold.Value(*v.value)
		if err != nil {
			return Filter{}, &InvalidError{Field: v.field, Reason: err.Error()}
		}
		*v.value = clean
	}
	return f, nil
}

func entries(rows []Summary, words []string) []Entry {
	out := make([]Entry, len(rows))
	for i, r := range rows {
		out[i] = Entry{
			ID:         r.ID,
			Number:     r.Number,
			Excerpt:    Excerpt(r.Contents, words),
			Category:   r.Category,
			Location:   r.Location,
			Owners:     r.Owners,
			Tags:       r.Tags,
			UpdatedAt:  r.UpdatedAt,
			UpdatedBy:  r.UpdatedBy,
			CoverPhoto: r.CoverPhoto,
			PhotoCount: r.PhotoCount,
		}
	}
	return out
}

// Values returns the list values in use.
func (s *Service) Values(ctx context.Context) (Values, error) {
	return s.store.Values(ctx)
}

// NextNumber suggests a number for a new box (see NextNumber); ok is
// false when there is none.
func (s *Service) NextNumber(ctx context.Context) (n int, ok bool, err error) {
	largest, err := s.store.MaxNumber(ctx)
	if err != nil {
		return 0, false, err
	}
	n, ok = NextNumber(largest)
	return n, ok, nil
}
