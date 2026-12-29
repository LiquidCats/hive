// Package server is the gRPC adapter of the repositories module.
package server

import (
	"context"
	"uuid"

	"github.com/LiquidCats/libraries/logger"
	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/LiquidCats/hive/internal/kernel/paging"
	"github.com/LiquidCats/hive/internal/kernel/rpcerr"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/core/app/ports"
	"github.com/LiquidCats/hive/internal/modules/repositories/internal/core/domain/entities"
	domainerrors "github.com/LiquidCats/hive/internal/modules/repositories/internal/core/domain/errors"
	hivev1 "github.com/LiquidCats/hive/pkg/grpc/hive/v1"
)

var _ hivev1.RepositoryServiceServer = (*Repositories)(nil)

//nolint:exhaustruct // Log is set only where the details matter
var rules = []rpcerr.Rule{
	{Err: domainerrors.ErrInvalidRepoName, Code: codes.InvalidArgument, Reason: "invalid_repo_name",
		Message: "Name must be at most 255 characters"},
	{Err: domainerrors.ErrInvalidRepoURL, Code: codes.InvalidArgument, Reason: "invalid_repo_url",
		Message: "URL must be https://host/path, ssh://[user@]host[:port]/path or user@host:path, without a password"},
	{Err: domainerrors.ErrInvalidRepoCredentials, Code: codes.InvalidArgument, Reason: "invalid_repo_credentials",
		Message: "https URLs take a username and password, ssh URLs take a valid unencrypted SSH private key"},
	{Err: domainerrors.ErrRepoCredentialsRequired, Code: codes.FailedPrecondition, Reason: "repo_credentials_required",
		Message: "Enter the credentials again when changing the URL"},
	// Details stay in logs: they would turn the check into a probe of the server's network.
	{Err: domainerrors.ErrRepoAccessDenied, Code: codes.FailedPrecondition, Reason: "repo_access_denied",
		Message: "Repository not found or credentials rejected", Log: true},
	{Err: domainerrors.ErrRepoUnreachable, Code: codes.FailedPrecondition, Reason: "repo_unreachable",
		Message: "Could not connect to the repository", Log: true},
	{Err: domainerrors.ErrRepoURLTaken, Code: codes.AlreadyExists, Reason: "repo_url_taken",
		Message: "A repository with this URL already exists"},
	{Err: domainerrors.ErrRepoNotFound, Code: codes.NotFound, Reason: "repo_not_found",
		Message: "Repository not found"},
}

// Repositories serves the git repositories.
type Repositories struct {
	hivev1.UnimplementedRepositoryServiceServer

	repos ports.Repos
	log   logger.Logger
}

func NewRepositories(repos ports.Repos, log logger.Logger) *Repositories {
	return &Repositories{
		UnimplementedRepositoryServiceServer: hivev1.UnimplementedRepositoryServiceServer{},

		repos: repos,
		log:   log,
	}
}

// ListRepositories implements [hivev1.RepositoryServiceServer].
func (s *Repositories) ListRepositories(
	ctx context.Context,
	req *hivev1.ListRepositoriesRequest,
) (*hivev1.ListRepositoriesResponse, error) {
	cursor, err := paging.Parse(req.Cursor) //nolint:protogetter // absent and "" differ
	if err != nil {
		return nil, rpcerr.ErrBadRequest
	}

	repos, cursors, err := s.repos.ListRepos(ctx, cursor)
	if err != nil {
		return nil, s.fail(err)
	}

	resp := &hivev1.ListRepositoriesResponse{
		Repositories:   make([]*hivev1.Repository, len(repos)),
		NextCursor:     paging.Format(cursors.Next),
		PreviousCursor: paging.Format(cursors.Prev),
	}

	for i := range repos {
		resp.Repositories[i] = toRepository(&repos[i])
	}

	return resp, nil
}

// GetRepository implements [hivev1.RepositoryServiceServer].
func (s *Repositories) GetRepository(
	ctx context.Context,
	req *hivev1.GetRepositoryRequest,
) (*hivev1.GetRepositoryResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, rpcerr.ErrBadRequest
	}

	repo, err := s.repos.GetRepo(ctx, id)
	if err != nil {
		return nil, s.fail(err)
	}

	return &hivev1.GetRepositoryResponse{Repository: toRepository(repo)}, nil
}

// CreateRepository implements [hivev1.RepositoryServiceServer].
func (s *Repositories) CreateRepository(
	ctx context.Context,
	req *hivev1.CreateRepositoryRequest,
) (*hivev1.CreateRepositoryResponse, error) {
	repo, err := s.repos.CreateRepo(ctx, toInput(req.GetRepository()))
	if err != nil {
		return nil, s.fail(err)
	}

	return &hivev1.CreateRepositoryResponse{Repository: toRepository(repo)}, nil
}

// UpdateRepository implements [hivev1.RepositoryServiceServer].
func (s *Repositories) UpdateRepository(
	ctx context.Context,
	req *hivev1.UpdateRepositoryRequest,
) (*hivev1.UpdateRepositoryResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, rpcerr.ErrBadRequest
	}

	repo, err := s.repos.UpdateRepo(ctx, id, toInput(req.GetRepository()))
	if err != nil {
		return nil, s.fail(err)
	}

	return &hivev1.UpdateRepositoryResponse{Repository: toRepository(repo)}, nil
}

// DeleteRepository implements [hivev1.RepositoryServiceServer].
func (s *Repositories) DeleteRepository(
	ctx context.Context,
	req *hivev1.DeleteRepositoryRequest,
) (*hivev1.DeleteRepositoryResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, rpcerr.ErrBadRequest
	}

	if err = s.repos.DeleteRepo(ctx, id); err != nil {
		return nil, s.fail(err)
	}

	return &hivev1.DeleteRepositoryResponse{}, nil
}

func (s *Repositories) fail(err error) error {
	return rpcerr.Map(s.log, rules, err)
}

//nolint:protogetter // an absent secret and "" differ: keep the stored one, or clear it
func toInput(in *hivev1.RepositoryInput) entities.RepoInput {
	if in == nil {
		in = new(hivev1.RepositoryInput)
	}

	return entities.RepoInput{
		Name:          in.GetName(),
		URL:           in.GetUrl(),
		Username:      in.GetUsername(),
		Password:      in.Password,
		SSHPrivateKey: in.SshPrivateKey,
		Insecure:      in.GetInsecure(),
	}
}

// toRepository maps the repository without its secrets.
func toRepository(repo *entities.Repo) *hivev1.Repository {
	return &hivev1.Repository{
		Id:               repo.ID.String(),
		Name:             repo.Name,
		Url:              repo.URL,
		Username:         repo.Username,
		Insecure:         repo.Insecure,
		HasPassword:      repo.Password != "",
		HasSshPrivateKey: repo.SSHPrivateKey != "",
		CreatedAt:        timestamppb.New(repo.CreatedAt),
		UpdatedAt:        timestamppb.New(repo.UpdatedAt),
	}
}
