package app_test

import (
	"testing"

	"github.com/stretchr/testify/suite"

	app "github.com/LiquidCats/hive/internal/modules/nodes/internal/core/app/usecase"
	"github.com/LiquidCats/hive/internal/modules/nodes/internal/core/domain/entities"
	domainerrors "github.com/LiquidCats/hive/internal/modules/nodes/internal/core/domain/errors"
	"github.com/LiquidCats/hive/internal/modules/nodes/tests/mocks"
)

type NodesSuite struct {
	suite.Suite

	swarm *mocks.MockSwarm
	nodes *app.Nodes
}

func TestNodesSuite(t *testing.T) {
	suite.Run(t, new(NodesSuite))
}

func (s *NodesSuite) SetupTest() {
	s.swarm = mocks.NewMockSwarm(s.T())
	s.nodes = app.NewNodes(s.swarm)
}

func (s *NodesSuite) TestInvalidInput() {
	ctx := s.T().Context()

	s.Require().ErrorIs(s.nodes.SetNodeRole(ctx, "n1", "owner"), domainerrors.ErrInvalidNodeRole)
	s.Require().ErrorIs(s.nodes.SetNodeAvailability(ctx, "n1", "off"), domainerrors.ErrInvalidNodeAvailability)
}

func (s *NodesSuite) TestPassesThrough() {
	ctx := s.T().Context()
	nodes := []entities.Node{{ID: "n1"}}

	s.swarm.EXPECT().ListNodes(ctx).Return(nodes, nil)
	s.swarm.EXPECT().SetNodeRole(ctx, "n1", entities.NodeRoleWorker).Return(domainerrors.ErrNodeNotFound)
	s.swarm.EXPECT().SetNodeAvailability(ctx, "n1", entities.NodeAvailabilityPause).Return(nil)
	s.swarm.EXPECT().RemoveNode(ctx, "n1", false).Return(nil)
	s.swarm.EXPECT().JoinInfo(ctx).Return(&entities.JoinInfo{WorkerToken: "w"}, nil)

	got, err := s.nodes.ListNodes(ctx)
	s.Require().NoError(err)
	s.Equal(nodes, got)

	s.Require().ErrorIs(s.nodes.SetNodeRole(ctx, "n1", entities.NodeRoleWorker), domainerrors.ErrNodeNotFound)
	s.NoError(s.nodes.SetNodeAvailability(ctx, "n1", entities.NodeAvailabilityPause))
	s.NoError(s.nodes.RemoveNode(ctx, "n1", false))

	info, err := s.nodes.JoinInfo(ctx)
	s.Require().NoError(err)
	s.Equal("w", info.WorkerToken)
}
