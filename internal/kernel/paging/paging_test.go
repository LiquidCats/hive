package paging_test

import (
	"context"
	"testing"
	"uuid"

	"github.com/rotisserie/eris"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/LiquidCats/hive/internal/kernel/paging"
	"github.com/LiquidCats/hive/internal/kernel/values"
)

func self(id uuid.UUID) uuid.UUID { return id }

func TestLoad(t *testing.T) {
	t.Parallel()

	pivot := uuid.NewV7()
	tests := []struct {
		name     string
		cursor   values.Cursor
		stored   int // rows the store returns, oldest first
		wantLen  int
		wantNext bool
		wantPrev bool
	}{
		{name: "first page, empty", stored: 0},
		{name: "first page, partial", stored: 3, wantLen: 3},
		{name: "first page, exactly full", stored: paging.Size, wantLen: paging.Size},
		{name: "first page, more follow", stored: paging.Size + 1, wantLen: paging.Size, wantNext: true},
		{name: "after, last page", cursor: values.Cursor{ID: pivot}, stored: 3, wantLen: 3, wantPrev: true},
		{
			name: "after, in the middle", cursor: values.Cursor{ID: pivot}, stored: paging.Size + 1,
			wantLen: paging.Size, wantNext: true, wantPrev: true,
		},
		{name: "before, first page", cursor: values.Cursor{ID: pivot, Before: true}, stored: 3, wantLen: 3, wantNext: true},
		{
			name: "before, in the middle", cursor: values.Cursor{ID: pivot, Before: true}, stored: paging.Size + 1,
			wantLen: paging.Size, wantNext: true, wantPrev: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stored := make([]uuid.UUID, tt.stored)
			for i := range stored {
				stored[i] = uuid.NewV7()
			}

			list := func(before bool) paging.List[uuid.UUID] {
				return func(_ context.Context, id uuid.UUID, limit int) ([]uuid.UUID, error) {
					assert.Equal(t, tt.cursor.Before, before, "asks the right direction")
					assert.Equal(t, tt.cursor.ID, id)
					assert.Equal(t, paging.Size+1, limit, "asks for one extra row to learn whether the page beyond exists")

					return stored, nil
				}
			}

			got, cursors, err := paging.Load(t.Context(), tt.cursor, self, list(false), list(true))

			require.NoError(t, err)
			require.Len(t, got, tt.wantLen)

			if tt.wantNext {
				assert.Equal(t, &values.Cursor{ID: got[len(got)-1]}, cursors.Next)
			} else {
				assert.Nil(t, cursors.Next)
			}

			if tt.wantPrev {
				assert.Equal(t, &values.Cursor{ID: got[0], Before: true}, cursors.Prev)
			} else {
				assert.Nil(t, cursors.Prev)
			}
		})
	}
}

func TestLoad_Error(t *testing.T) {
	t.Parallel()

	boom := eris.New("boom")
	list := func(context.Context, uuid.UUID, int) ([]uuid.UUID, error) { return nil, boom }

	_, _, err := paging.Load(t.Context(), values.Cursor{}, self, list, list)

	assert.ErrorIs(t, err, boom)
}

func TestParseFormat(t *testing.T) {
	t.Parallel()

	first, err := paging.Parse(nil)
	require.NoError(t, err)
	assert.Equal(t, values.Cursor{}, first)
	assert.Nil(t, paging.Format(nil))

	want := values.Cursor{ID: uuid.NewV7(), Before: true}
	got, err := paging.Parse(paging.Format(&want))
	require.NoError(t, err)
	assert.Equal(t, want, got)

	_, err = paging.Parse(new(""))
	assert.ErrorIs(t, err, values.ErrInvalidCursor)
}
