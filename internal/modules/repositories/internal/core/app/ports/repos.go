package ports

import (
	"context"

	"github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/core/domain/entities"
)

// Repos is the inbound port: git repositories the system deploys from. Every signed-in user may read;
// writes need an admin. The identity interceptor checks that.
type Repos interface {
	// ListRepos returns the page at the cursor (zero for the first page), oldest first,
	// and the cursors of the neighbouring pages.
	ListRepos(ctx context.Context, cursor values.Cursor) ([]entities.Repo, values.Cursors, error)
	// GetRepo returns the repository; [errors.ErrRepoNotFound] if missing.
	GetRepo(ctx context.Context, id values.RepoID) (*entities.Repo, error)
	// CreateRepo validates the input, checks the remote is reachable with the credentials and stores it.
	// Errors: validation ([errors.ErrInvalidRepoURL], [errors.ErrInvalidRepoName], [errors.ErrInvalidRepoCredentials]),
	// [GitRemote] check errors, [errors.ErrRepoURLTaken].
	CreateRepo(ctx context.Context, in entities.RepoInput) (*entities.Repo, error)
	// UpdateRepo replaces the repository, keeping secrets the input omits; same errors as CreateRepo plus
	// [errors.ErrRepoNotFound] and [errors.ErrRepoCredentialsRequired].
	UpdateRepo(ctx context.Context, id values.RepoID, in entities.RepoInput) (*entities.Repo, error)
	// DeleteRepo deletes the repository; [errors.ErrRepoNotFound] if missing.
	DeleteRepo(ctx context.Context, id values.RepoID) error
}
