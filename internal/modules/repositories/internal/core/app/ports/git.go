package ports

import (
	"context"

	"github.com/LiquidCats/hive/internal/modules/repositories/internal/core/domain/entities"
)

type GitRemote interface {
	// Check lists the remote's refs with the repository's credentials; an empty repository is reachable.
	// [errors.ErrRepoAccessDenied] if it is missing or the credentials are rejected,
	// [errors.ErrInvalidRepoCredentials] if the SSH key does not parse, [errors.ErrRepoUnreachable] otherwise.
	Check(ctx context.Context, repo entities.Repo) error
}
