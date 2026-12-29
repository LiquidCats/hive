// Package paging loads keyset pages for lists ordered by ID.
package paging

import (
	"context"
	"uuid"

	"github.com/LiquidCats/hive/internal/kernel/values"
)

// Size is the most items a list returns at once.
const Size = 10

// List returns up to limit items next to the ID, oldest first.
type List[T any] func(ctx context.Context, id uuid.UUID, limit int) ([]T, error)

// Load returns the page at the cursor, fetching one row more than [Size] to learn whether the page
// beyond it exists, and the cursors of the neighbouring pages.
// Both cursors point next to an item of this page, so they stay valid if other rows come and go.
func Load[T any](
	ctx context.Context,
	cursor values.Cursor,
	id func(T) uuid.UUID,
	after, before List[T],
) ([]T, values.Cursors, error) {
	list := after
	if cursor.Before {
		list = before
	}

	items, err := list(ctx, cursor.ID, Size+1)
	if err != nil {
		return nil, values.Cursors{}, err // the caller adds the context
	}

	more := len(items) > Size
	if more && cursor.Before {
		items = items[1:] // oldest first: the extra row is the oldest
	} else if more {
		items = items[:Size]
	}

	if len(items) == 0 {
		return items, values.Cursors{}, nil
	}

	// Going back, the pivot row is still ahead; going forward, it is still behind (unless this is page one).
	hasPrev, hasNext := cursor.ID != (uuid.UUID{}), more
	if cursor.Before {
		hasPrev, hasNext = more, true
	}

	var cursors values.Cursors

	if hasPrev {
		cursors.Prev = &values.Cursor{ID: id(items[0]), Before: true}
	}

	if hasNext {
		cursors.Next = &values.Cursor{ID: id(items[len(items)-1])}
	}

	return items, cursors, nil
}

// Parse reads the optional cursor of a request; absent is the first page.
func Parse(cursor *string) (values.Cursor, error) {
	if cursor == nil {
		return values.Cursor{}, nil
	}

	return values.ParseCursor(*cursor)
}

// Format is the inverse of [Parse]; nil where there is no page.
func Format(cursor *values.Cursor) *string {
	if cursor == nil {
		return nil
	}

	return new(cursor.String())
}
