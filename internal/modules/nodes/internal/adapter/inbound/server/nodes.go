// Package server is the gRPC adapter of the nodes module.
package server

import (
	"context"

	"github.com/LiquidCats/libraries/logger"
	"github.com/rotisserie/eris"
	"google.golang.org/grpc/codes"

	"github.com/LiquidCats/hive/internal/kernel/rpcerr"
	"github.com/LiquidCats/hive/internal/modules/nodes/internal/core/app/ports"
	"github.com/LiquidCats/hive/internal/modules/nodes/internal/core/domain/entities"
	domainerrors "github.com/LiquidCats/hive/internal/modules/nodes/internal/core/domain/errors"
	hivev1 "github.com/LiquidCats/hive/pkg/grpc/hive/v1"
)

var _ hivev1.NodeServiceServer = (*Nodes)(nil)

//nolint:exhaustruct // Log is set only where the details matter
var rules = []rpcerr.Rule{
	{Err: domainerrors.ErrNodeNotFound, Code: codes.NotFound, Reason: "node_not_found", Message: "Node not found"},
	{Err: domainerrors.ErrInvalidNodeRole, Code: codes.InvalidArgument, Reason: "invalid_node_role",
		Message: "Role must be manager or worker"},
	{Err: domainerrors.ErrInvalidNodeAvailability, Code: codes.InvalidArgument, Reason: "invalid_node_availability",
		Message: "Availability must be active, pause or drain"},
	{Err: domainerrors.ErrSwarmUnavailable, Code: codes.Unavailable, Reason: "swarm_unavailable",
		Message: "Docker is unreachable or this host is not a swarm manager", Log: true},
}

// Nodes serves the swarm nodes.
type Nodes struct {
	hivev1.UnimplementedNodeServiceServer

	nodes ports.Nodes
	log   logger.Logger
}

func NewNodes(nodes ports.Nodes, log logger.Logger) *Nodes {
	return &Nodes{
		UnimplementedNodeServiceServer: hivev1.UnimplementedNodeServiceServer{},

		nodes: nodes,
		log:   log,
	}
}

// ListNodes implements [hivev1.NodeServiceServer].
func (s *Nodes) ListNodes(ctx context.Context, _ *hivev1.ListNodesRequest) (*hivev1.ListNodesResponse, error) {
	nodes, err := s.nodes.ListNodes(ctx)
	if err != nil {
		return nil, s.fail(err)
	}

	resp := &hivev1.ListNodesResponse{Nodes: make([]*hivev1.Node, len(nodes))}
	for i, n := range nodes {
		resp.Nodes[i] = &hivev1.Node{
			Id:           n.ID,
			Hostname:     n.Hostname,
			Role:         string(n.Role),
			Leader:       n.Leader,
			State:        n.State,
			Availability: string(n.Availability),
			Addr:         n.Addr,
			Engine:       n.Engine,
			Os:           n.OS,
			Arch:         n.Arch,
			NanoCpus:     float64(n.NanoCPUs),
			MemoryBytes:  float64(n.MemoryBytes),
		}
	}

	return resp, nil
}

// GetJoinInfo implements [hivev1.NodeServiceServer].
func (s *Nodes) GetJoinInfo(ctx context.Context, _ *hivev1.GetJoinInfoRequest) (*hivev1.GetJoinInfoResponse, error) {
	info, err := s.nodes.JoinInfo(ctx)
	if err != nil {
		return nil, s.fail(err)
	}

	return &hivev1.GetJoinInfoResponse{
		WorkerToken:  info.WorkerToken,
		ManagerToken: info.ManagerToken,
		ManagerAddr:  info.ManagerAddr,
	}, nil
}

// SetNodeRole implements [hivev1.NodeServiceServer].
func (s *Nodes) SetNodeRole(ctx context.Context, req *hivev1.SetNodeRoleRequest) (*hivev1.SetNodeRoleResponse, error) {
	if err := s.nodes.SetNodeRole(ctx, req.GetId(), entities.NodeRole(req.GetRole())); err != nil {
		return nil, s.fail(err)
	}

	return &hivev1.SetNodeRoleResponse{}, nil
}

// SetNodeAvailability implements [hivev1.NodeServiceServer].
func (s *Nodes) SetNodeAvailability(
	ctx context.Context,
	req *hivev1.SetNodeAvailabilityRequest,
) (*hivev1.SetNodeAvailabilityResponse, error) {
	err := s.nodes.SetNodeAvailability(ctx, req.GetId(), entities.NodeAvailability(req.GetAvailability()))
	if err != nil {
		return nil, s.fail(err)
	}

	return &hivev1.SetNodeAvailabilityResponse{}, nil
}

// RemoveNode implements [hivev1.NodeServiceServer].
func (s *Nodes) RemoveNode(ctx context.Context, req *hivev1.RemoveNodeRequest) (*hivev1.RemoveNodeResponse, error) {
	if err := s.nodes.RemoveNode(ctx, req.GetId(), req.GetForce()); err != nil {
		return nil, s.fail(err)
	}

	return &hivev1.RemoveNodeResponse{}, nil
}

func (s *Nodes) fail(err error) error {
	var rejected domainerrors.NodeRejectedError
	if eris.As(err, &rejected) {
		// Docker's own explanation ("node is not down", "demote it first"): only admins can trigger it.
		return rpcerr.New(codes.Aborted, "node_rejected", rejected.Reason)
	}

	return rpcerr.Map(s.log, rules, err)
}
