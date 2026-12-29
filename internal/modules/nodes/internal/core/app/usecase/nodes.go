package app

import (
	"context"

	"github.com/rotisserie/eris"

	"github.com/LiquidCats/hive/internal/modules/nodes/internal/core/app/ports"
	"github.com/LiquidCats/hive/internal/modules/nodes/internal/core/domain/entities"
)

var _ ports.Nodes = (*Nodes)(nil)

type Nodes struct {
	swarm ports.Swarm
}

func NewNodes(swarm ports.Swarm) *Nodes {
	return &Nodes{swarm: swarm}
}

// ListNodes implements [ports.Nodes].
func (n *Nodes) ListNodes(ctx context.Context) ([]entities.Node, error) {
	nodes, err := n.swarm.ListNodes(ctx)

	return nodes, eris.Wrap(err, "list nodes")
}

// JoinInfo implements [ports.Nodes].
func (n *Nodes) JoinInfo(ctx context.Context) (*entities.JoinInfo, error) {
	info, err := n.swarm.JoinInfo(ctx)

	return info, eris.Wrap(err, "join info")
}

// SetNodeRole implements [ports.Nodes].
func (n *Nodes) SetNodeRole(ctx context.Context, id string, role entities.NodeRole) error {
	if err := role.Validate(); err != nil {
		return err
	}

	return eris.Wrap(n.swarm.SetNodeRole(ctx, id, role), "set node role")
}

// SetNodeAvailability implements [ports.Nodes].
func (n *Nodes) SetNodeAvailability(
	ctx context.Context,
	id string,
	availability entities.NodeAvailability,
) error {
	if err := availability.Validate(); err != nil {
		return err
	}

	return eris.Wrap(n.swarm.SetNodeAvailability(ctx, id, availability), "set node availability")
}

// RemoveNode implements [ports.Nodes].
func (n *Nodes) RemoveNode(ctx context.Context, id string, force bool) error {
	return eris.Wrap(n.swarm.RemoveNode(ctx, id, force), "remove node")
}
