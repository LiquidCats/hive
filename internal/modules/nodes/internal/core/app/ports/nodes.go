package ports

import (
	"context"

	"github.com/LiquidCats/hive/internal/modules/nodes/internal/core/domain/entities"
)

// Nodes is the inbound port: docker swarm nodes. Every signed-in user may list; join tokens and writes
// need an admin. The identity interceptor checks that. Errors as [Swarm].
//
//nolint:iface // equal to Swarm for now, but one faces the callers and the other faces Docker
type Nodes interface {
	ListNodes(ctx context.Context) ([]entities.Node, error)
	JoinInfo(ctx context.Context) (*entities.JoinInfo, error)
	// SetNodeRole returns [errors.ErrInvalidNodeRole] unless role is worker or manager.
	SetNodeRole(ctx context.Context, id string, role entities.NodeRole) error
	// SetNodeAvailability returns [errors.ErrInvalidNodeAvailability] unless it is active, pause or drain.
	SetNodeAvailability(ctx context.Context, id string, availability entities.NodeAvailability) error
	RemoveNode(ctx context.Context, id string, force bool) error
}
