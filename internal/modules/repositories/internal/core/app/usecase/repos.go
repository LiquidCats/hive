package app

import (
	"context"
	"crypto/cipher"
	"database/sql"
	"slices"
	"uuid"

	"github.com/rotisserie/eris"

	"github.com/LiquidCats/hive/internal/kernel/paging"
	"github.com/LiquidCats/hive/internal/kernel/sqlerr"
	"github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/adapter/outbound/database"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/core/app/ports"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/core/domain/entities"
	domainerrors "github.com/LiquidCats/hive/internal/modules/repositories/internal/core/domain/errors"
)

var _ ports.Repos = (*Repos)(nil)

type Repos struct {
	queries database.Querier
	// aead seals repository secrets at rest.
	aead   cipher.AEAD
	remote ports.GitRemote
}

func NewRepos(queries database.Querier, aead cipher.AEAD, remote ports.GitRemote) *Repos {
	return &Repos{queries: queries, aead: aead, remote: remote}
}

// ListRepos implements [ports.Repos].
func (r *Repos) ListRepos(
	ctx context.Context,
	cursor values.Cursor,
) ([]entities.Repo, values.Cursors, error) {
	repos, cursors, err := paging.Load(
		ctx, cursor,
		func(repo entities.Repo) values.RepoID { return repo.ID },
		r.listAfter, r.listBefore,
	)

	return repos, cursors, eris.Wrap(err, "list repos")
}

// GetRepo implements [ports.Repos].
func (r *Repos) GetRepo(ctx context.Context, id values.RepoID) (*entities.Repo, error) {
	row, err := r.queries.GetRepoByID(ctx, id)
	if err != nil {
		if eris.Is(err, sql.ErrNoRows) {
			return nil, domainerrors.ErrRepoNotFound
		}

		return nil, eris.Wrap(err, "get repo")
	}

	return r.toRepo(row)
}

// CreateRepo implements [ports.Repos].
func (r *Repos) CreateRepo(ctx context.Context, in entities.RepoInput) (*entities.Repo, error) {
	repo, err := in.ApplyTo(entities.Repo{ID: uuid.NewV7()})
	if err != nil {
		return nil, err
	}

	if err = r.check(ctx, repo); err != nil {
		return nil, err
	}

	row, err := r.queries.CreateRepo(ctx, database.CreateRepoParams{
		ID:            repo.ID,
		Name:          repo.Name,
		Url:           repo.URL,
		Username:      repo.Username,
		Password:      r.seal(repo.ID, passwordColumn, repo.Password),
		SshPrivateKey: r.seal(repo.ID, sshPrivateKeyColumn, repo.SSHPrivateKey),
		Insecure:      repo.Insecure,
	})
	if err != nil {
		if sqlerr.IsUnique(err) {
			return nil, domainerrors.ErrRepoURLTaken
		}

		return nil, eris.Wrap(err, "create repo")
	}

	return r.toRepo(row)
}

// UpdateRepo implements [ports.Repos].
func (r *Repos) UpdateRepo(
	ctx context.Context,
	id values.RepoID,
	in entities.RepoInput,
) (*entities.Repo, error) {
	current, err := r.GetRepo(ctx, id)
	if err != nil {
		return nil, err
	}

	repo, err := in.ApplyTo(*current)
	if err != nil {
		return nil, err
	}

	if err = r.check(ctx, repo); err != nil {
		return nil, err
	}

	row, err := r.queries.UpdateRepo(ctx, database.UpdateRepoParams{
		Name:          repo.Name,
		Url:           repo.URL,
		Username:      repo.Username,
		Password:      r.seal(repo.ID, passwordColumn, repo.Password),
		SshPrivateKey: r.seal(repo.ID, sshPrivateKeyColumn, repo.SSHPrivateKey),
		Insecure:      repo.Insecure,
		ID:            repo.ID,
	})
	if err != nil {
		switch {
		case eris.Is(err, sql.ErrNoRows): // deleted during the check
			return nil, domainerrors.ErrRepoNotFound
		case sqlerr.IsUnique(err):
			return nil, domainerrors.ErrRepoURLTaken
		}

		return nil, eris.Wrap(err, "update repo")
	}

	return r.toRepo(row)
}

// DeleteRepo implements [ports.Repos].
func (r *Repos) DeleteRepo(ctx context.Context, id values.RepoID) error {
	n, err := r.queries.DeleteRepoByID(ctx, id)
	if err != nil {
		return eris.Wrap(err, "delete repo")
	}

	if n == 0 {
		return domainerrors.ErrRepoNotFound
	}

	return nil
}

// check validates the repository, then connects to it, so unreachable repositories are never stored.
func (r *Repos) check(ctx context.Context, repo entities.Repo) error {
	if err := repo.Validate(); err != nil {
		return err
	}

	return eris.Wrap(r.remote.Check(ctx, repo), "check repo")
}

func (r *Repos) listAfter(ctx context.Context, id values.RepoID, limit int) ([]entities.Repo, error) {
	rows, err := r.queries.ListRepos(ctx, database.ListReposParams{ID: id, Limit: int64(limit)})
	if err != nil {
		return nil, eris.Wrap(err, "after")
	}

	return r.toRepos(rows)
}

func (r *Repos) listBefore(ctx context.Context, id values.RepoID, limit int) ([]entities.Repo, error) {
	rows, err := r.queries.ListReposBefore(ctx, database.ListReposBeforeParams{ID: id, Limit: int64(limit)})
	if err != nil {
		return nil, eris.Wrap(err, "before")
	}

	slices.Reverse(rows) // the query returns nearest first

	return r.toRepos(rows)
}

func (r *Repos) toRepos(rows []database.Repository) ([]entities.Repo, error) {
	repos := make([]entities.Repo, len(rows))

	for i, row := range rows {
		repo, err := r.toRepo(row)
		if err != nil {
			return nil, err
		}

		repos[i] = *repo
	}

	return repos, nil
}

func (r *Repos) toRepo(row database.Repository) (*entities.Repo, error) {
	password, err := r.open(row.ID, passwordColumn, row.Password)
	if err != nil {
		return nil, err
	}

	key, err := r.open(row.ID, sshPrivateKeyColumn, row.SshPrivateKey)
	if err != nil {
		return nil, err
	}

	return &entities.Repo{
		ID:            row.ID,
		Name:          row.Name,
		URL:           row.Url,
		Username:      row.Username,
		Password:      password,
		SSHPrivateKey: key,
		Insecure:      row.Insecure,
		CreatedAt:     row.CreatedAt,
		UpdatedAt:     row.UpdatedAt,
	}, nil
}
