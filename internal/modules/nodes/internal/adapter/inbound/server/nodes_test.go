package server_test

import (
	"context"
	"io"
	"net/http"
	"testing"

	"github.com/LiquidCats/libraries/logger"
	"github.com/rotisserie/eris"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/internal/modules/nodes"
	"github.com/LiquidCats/hive/internal/modules/nodes/internal/adapter/inbound/server"
	app "github.com/LiquidCats/hive/internal/modules/nodes/internal/core/app/usecase"
	"github.com/LiquidCats/hive/internal/modules/nodes/internal/core/domain/entities"
	domainerrors "github.com/LiquidCats/hive/internal/modules/nodes/internal/core/domain/errors"
	"github.com/LiquidCats/hive/internal/modules/nodes/tests/mocks"
	hivev1 "github.com/LiquidCats/hive/pkg/grpc/hive/v1"
	"github.com/LiquidCats/hive/tests/grpctest"
)

func serve(t *testing.T) (*grpctest.Server, hivev1.NodeServiceClient, *mocks.MockSwarm) {
	t.Helper()

	swarm := mocks.NewMockSwarm(t)
	srv := grpctest.Serve(t, nodes.Rules(), func(r grpc.ServiceRegistrar) {
		hivev1.RegisterNodeServiceServer(r, server.NewNodes(app.NewNodes(swarm), logger.NewSlogAdapter(io.Discard)))
	})

	return srv, hivev1.NewNodeServiceClient(srv.Conn), swarm
}

func TestNodes_Access(t *testing.T) {
	t.Parallel()

	type nodesClient = hivev1.NodeServiceClient

	list := func(ctx context.Context, c nodesClient) error {
		_, err := c.ListNodes(ctx, &hivev1.ListNodesRequest{})

		return err
	}
	join := func(ctx context.Context, c nodesClient) error {
		_, err := c.GetJoinInfo(ctx, &hivev1.GetJoinInfoRequest{})

		return err
	}
	setRole := func(role string) func(context.Context, nodesClient) error {
		return func(ctx context.Context, c nodesClient) error {
			_, err := c.SetNodeRole(ctx, &hivev1.SetNodeRoleRequest{Id: "n1", Role: role})

			return err
		}
	}
	setAvailability := func(availability string) func(context.Context, nodesClient) error {
		return func(ctx context.Context, c nodesClient) error {
			_, err := c.SetNodeAvailability(ctx, &hivev1.SetNodeAvailabilityRequest{Id: "n1", Availability: availability})

			return err
		}
	}
	remove := func(force bool) func(context.Context, nodesClient) error {
		return func(ctx context.Context, c nodesClient) error {
			_, err := c.RemoveNode(ctx, &hivev1.RemoveNodeRequest{Id: "n1", Force: force})

			return err
		}
	}

	tests := []struct {
		name       string
		as         values.Role
		call       func(context.Context, nodesClient) error
		expect     func(swarm *mocks.MockSwarm) // swarm calls the request makes; none means the mock fails on any
		wantStatus int
		wantCode   string
		wantMsg    string
	}{
		{name: "user lists", as: values.RoleUser, call: list,
			expect: func(swarm *mocks.MockSwarm) {
				swarm.EXPECT().ListNodes(mock.Anything).Return([]entities.Node{{ID: "n1"}}, nil).Once()
			}, wantStatus: http.StatusOK},
		{name: "user cannot read join tokens", as: values.RoleUser, call: join,
			wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "user cannot drain", as: values.RoleUser, call: setAvailability("drain"),
			wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "user cannot promote", as: values.RoleUser, call: setRole("manager"),
			wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "user cannot remove", as: values.RoleUser, call: remove(false),
			wantStatus: http.StatusForbidden, wantCode: "forbidden"},

		{name: "admin reads join tokens", as: values.RoleAdmin, call: join,
			expect: func(swarm *mocks.MockSwarm) {
				swarm.EXPECT().JoinInfo(mock.Anything).Return(&entities.JoinInfo{ManagerAddr: "10.0.0.1:2377"}, nil).Once()
			}, wantStatus: http.StatusOK},
		{name: "admin drains", as: values.RoleAdmin, call: setAvailability("drain"),
			expect: func(swarm *mocks.MockSwarm) {
				swarm.EXPECT().SetNodeAvailability(mock.Anything, "n1", entities.NodeAvailabilityDrain).Return(nil).Once()
			}, wantStatus: http.StatusOK},
		{name: "admin promotes", as: values.RoleAdmin, call: setRole("manager"),
			expect: func(swarm *mocks.MockSwarm) {
				swarm.EXPECT().SetNodeRole(mock.Anything, "n1", entities.NodeRoleManager).Return(nil).Once()
			}, wantStatus: http.StatusOK},
		{name: "admin force removes", as: values.RoleAdmin, call: remove(true),
			expect: func(swarm *mocks.MockSwarm) {
				swarm.EXPECT().RemoveNode(mock.Anything, "n1", true).Return(nil).Once()
			}, wantStatus: http.StatusOK},

		{name: "invalid role", as: values.RoleAdmin, call: setRole("owner"),
			wantStatus: http.StatusBadRequest, wantCode: "invalid_node_role"},
		{name: "invalid availability", as: values.RoleAdmin, call: setAvailability("off"),
			wantStatus: http.StatusBadRequest, wantCode: "invalid_node_availability"},
		{name: "unknown node", as: values.RoleAdmin, call: remove(false),
			expect: func(swarm *mocks.MockSwarm) {
				swarm.EXPECT().RemoveNode(mock.Anything, "n1", false).Return(domainerrors.ErrNodeNotFound).Once()
			}, wantStatus: http.StatusNotFound, wantCode: "node_not_found"},
		{name: "docker rejects with its reason", as: values.RoleAdmin, call: remove(false),
			expect: func(swarm *mocks.MockSwarm) {
				swarm.EXPECT().RemoveNode(mock.Anything, "n1", false).
					Return(eris.Wrap(domainerrors.NodeRejectedError{Reason: "node n1 is not down"}, "docker")).Once()
			}, wantStatus: http.StatusConflict, wantCode: "node_rejected", wantMsg: "node n1 is not down"},
		{name: "swarm unavailable", as: values.RoleUser, call: list,
			expect: func(swarm *mocks.MockSwarm) {
				swarm.EXPECT().ListNodes(mock.Anything).Return(nil, domainerrors.ErrSwarmUnavailable).Once()
			}, wantStatus: http.StatusServiceUnavailable, wantCode: "swarm_unavailable"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			srv, client, swarm := serve(t)
			if tt.expect != nil {
				tt.expect(swarm)
			}

			status, code, msg := grpctest.Result(tt.call(srv.AsRole(t, tt.as), client))

			assert.Equal(t, tt.wantStatus, status, msg)
			assert.Equal(t, tt.wantCode, code)

			if tt.wantMsg != "" {
				assert.Equal(t, tt.wantMsg, msg)
			}
		})
	}
}

func TestListNodes_Fields(t *testing.T) {
	t.Parallel()

	srv, client, swarm := serve(t)
	swarm.EXPECT().ListNodes(mock.Anything).Return([]entities.Node{{
		ID: "n1", Hostname: "h", Role: entities.NodeRoleManager, Leader: true, State: "ready",
		Availability: entities.NodeAvailabilityPause, Addr: "10.0.0.1", Engine: "29", OS: "linux", Arch: "arm64",
		NanoCPUs: 4_000_000_000, MemoryBytes: 8 << 30,
	}}, nil).Once()

	resp, err := client.ListNodes(srv.AsRole(t, values.RoleUser), &hivev1.ListNodesRequest{})

	require.NoError(t, err)
	require.Len(t, resp.GetNodes(), 1)

	got := resp.GetNodes()[0]
	assert.Equal(t, []any{"n1", "h", "manager", true, "ready", "pause", "10.0.0.1", "29", "linux", "arm64"},
		[]any{got.GetId(), got.GetHostname(), got.GetRole(), got.GetLeader(), got.GetState(), got.GetAvailability(),
			got.GetAddr(), got.GetEngine(), got.GetOs(), got.GetArch()})
	assert.InDelta(t, 4e9, got.GetNanoCpus(), 0)
	assert.InDelta(t, 8<<30, got.GetMemoryBytes(), 0)
}
