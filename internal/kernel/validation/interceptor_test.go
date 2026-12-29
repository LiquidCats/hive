package validation_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"buf.build/go/protovalidate"
	"github.com/LiquidCats/libraries/logger"
	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/LiquidCats/hive/internal/kernel/rpcerr"
	"github.com/LiquidCats/hive/internal/kernel/validation"
	hivev1 "github.com/LiquidCats/hive/pkg/grpc/hive/v1"
)

const id = "0199a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b"

func TestInterceptor(t *testing.T) {
	t.Parallel()

	repo := func(name, url string) proto.Message {
		return &hivev1.CreateRepositoryRequest{Repository: &hivev1.RepositoryInput{Name: name, Url: url}}
	}
	username := func(name string) proto.Message { return &hivev1.CreateChallengeRequest{Username: name} }
	cursor := func(cursor string) proto.Message { return &hivev1.ListUsersRequest{Cursor: &cursor} }

	const url = "https://git.example.com/repo"

	tests := []struct {
		name       string
		req        proto.Message
		wantReason string // "" passes
		wantMsg    string
	}{
		{name: "no rules", req: &hivev1.LogoutRequest{}},

		{name: "username", req: username("ann")},
		{name: "username the server normalizes", req: username(" Ann.B ")},
		{name: "longest username", req: username(strings.Repeat("a", 64))},
		{name: "username too long", req: username(strings.Repeat("a", 65)), wantReason: "invalid_username"},
		{name: "empty username", req: username(""), wantReason: "invalid_username"},
		{name: "lookalike username", req: username("аnn"), wantReason: "invalid_username"},
		{name: "username with a space inside", req: username("an n"), wantReason: "invalid_username"},

		{name: "credential", req: &hivev1.LoginChallengeOutRequest{Credential: &structpb.Struct{}}},
		{name: "no login credential", req: &hivev1.LoginChallengeOutRequest{}, wantReason: "bad_request",
			wantMsg: "credential: value is required"},
		{name: "no registration credential", req: &hivev1.CreateChallengeOutRequest{}, wantReason: "bad_request"},

		{name: "id", req: &hivev1.EnableUserRequest{Id: id}},
		{name: "empty id", req: &hivev1.EnableUserRequest{}, wantReason: "bad_request"},
		{name: "malformed id", req: &hivev1.DisableUserRequest{Id: "42"}, wantReason: "bad_request"},

		{name: "first page", req: &hivev1.ListUsersRequest{}},
		{name: "next page", req: cursor("after:" + id)},
		{name: "previous page", req: cursor("before:" + id)},
		{name: "empty cursor", req: cursor(""), wantReason: "bad_request", wantMsg: "Malformed cursor"},
		{name: "cursor without direction", req: cursor(id), wantReason: "bad_request"},

		{name: "role", req: &hivev1.SetUserRoleRequest{Id: id, Role: "admin"}},
		{name: "ownership cannot be granted", req: &hivev1.SetUserRoleRequest{Id: id, Role: "owner"},
			wantReason: "invalid_role", wantMsg: "Role must be admin or user"},

		{name: "node role", req: &hivev1.SetNodeRoleRequest{Id: "24ifsmvkjbyhk", Role: "worker"}},
		{name: "unknown node role", req: &hivev1.SetNodeRoleRequest{Id: "24ifsmvkjbyhk", Role: "leader"},
			wantReason: "invalid_node_role"},
		{name: "unknown availability", req: &hivev1.SetNodeAvailabilityRequest{Id: "24ifsmvkjbyhk"},
			wantReason: "invalid_node_availability"},
		{name: "node id leaves the Docker API path", req: &hivev1.RemoveNodeRequest{Id: "../containers/1"},
			wantReason: "bad_request"},

		{name: "repository", req: repo("", url)},
		{name: "no repository", req: &hivev1.CreateRepositoryRequest{}, wantReason: "bad_request"},
		{name: "no repository on update", req: &hivev1.UpdateRepositoryRequest{Id: id}, wantReason: "bad_request"},
		{name: "no url", req: repo("", ""), wantReason: "invalid_repo_url"},
		{name: "url too long", req: repo("", url+strings.Repeat("a", 2048)), wantReason: "invalid_repo_url"},
		{name: "control character in url", req: repo("", url+"\n"), wantReason: "invalid_repo_url"},
		{name: "longest name", req: repo(strings.Repeat("a", 255), url)},
		{name: "name too long", req: repo(strings.Repeat("a", 256), url), wantReason: "invalid_repo_name"},
		{name: "control character in name", req: repo("a\x00", url), wantReason: "invalid_repo_name"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var called bool

			_, err := validation.Interceptor(logger.NewSlogAdapter(t.Output()))(t.Context(), tt.req,
				&grpc.UnaryServerInfo{}, func(context.Context, any) (any, error) {
					called = true

					return tt.req, nil
				})

			assert.Equal(t, tt.wantReason, rpcerr.Reason(err), "%v", err)
			assert.Equal(t, tt.wantReason == "", called)

			if tt.wantReason != "" {
				assert.Equal(t, codes.InvalidArgument, status.Code(err))
			}

			if tt.wantMsg != "" {
				assert.Equal(t, tt.wantMsg, status.Convert(err).Message())
			}
		})
	}
}

// Rules compile on first use, so a broken rule would only fail in production, on every request of its method.
func TestEveryRuleCompiles(t *testing.T) {
	t.Parallel()

	var checked int

	protoregistry.GlobalFiles.RangeFilesByPackage("hive.v1", func(file protoreflect.FileDescriptor) bool {
		for i := range file.Messages().Len() {
			desc := file.Messages().Get(i)

			var invalid *protovalidate.ValidationError
			if err := protovalidate.Validate(dynamicpb.NewMessage(desc)); err != nil {
				assert.ErrorAs(t, err, &invalid, desc.FullName())
			}

			checked++
		}

		return true
	})

	assert.NotZero(t, checked)
}

func TestInterceptor_NotAMessage(t *testing.T) {
	t.Parallel()

	var log bytes.Buffer

	_, err := validation.Interceptor(logger.NewSlogAdapter(&log))(t.Context(), "text", &grpc.UnaryServerInfo{}, nil)

	assert.Equal(t, "internal_error", rpcerr.Reason(err))
	assert.Contains(t, log.String(), "not a protobuf message")
}
