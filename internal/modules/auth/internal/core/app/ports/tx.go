package ports

import (
	"context"

	"github.com/LiquidCats/libraries/db/v3/sqlite"

	"github.com/LiquidCats/hive/internal/modules/auth/internal/adapter/outbound/database"
)

// TxManager runs queries atomically: an error from fn rolls all of them back.
// SQLite has a single connection, so fn must only use the querier it gets; any other one waits forever.
type TxManager interface {
	Transactional(
		ctx context.Context,
		fn func(ctx context.Context, queries database.Querier) error,
		opts ...sqlite.TxOption,
	) error
}
