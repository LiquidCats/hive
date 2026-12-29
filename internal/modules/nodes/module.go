package nodes

import (
	"github.com/LiquidCats/libraries/logger"
	"github.com/moby/moby/client"
	"google.golang.org/grpc"

	"github.com/LiquidCats/hive/internal/kernel/identity"
	"github.com/LiquidCats/hive/internal/kernel/values"
	"github.com/LiquidCats/hive/internal/modules/nodes/internal/adapter/inbound/server"
	"github.com/LiquidCats/hive/internal/modules/nodes/internal/adapter/outbound/docker"
	app "github.com/LiquidCats/hive/internal/modules/nodes/internal/core/app/usecase"
	hivev1 "github.com/LiquidCats/hive/pkg/grpc/hive/v1"
)

const ModuleName = "nodes"

// Rules says who may call the services of this module.
func Rules() identity.Rules {
	return identity.Rules{
		hivev1.NodeService_ListNodes_FullMethodName: identity.AtLeast(values.RoleUser),
		// Admin only although it reads: a join token lets any host join the swarm.
		hivev1.NodeService_GetJoinInfo_FullMethodName:         identity.AtLeast(values.RoleAdmin),
		hivev1.NodeService_SetNodeRole_FullMethodName:         identity.AtLeast(values.RoleAdmin),
		hivev1.NodeService_SetNodeAvailability_FullMethodName: identity.AtLeast(values.RoleAdmin),
		hivev1.NodeService_RemoveNode_FullMethodName:          identity.AtLeast(values.RoleAdmin),
	}
}

// Module is the nodes module, hosted by another process.
type Module struct {
	server *server.Nodes
}

func New(l logger.Logger, dockerClient *client.Client) *Module {
	nodes := app.NewNodes(docker.NewSwarm(dockerClient))

	return &Module{server: server.NewNodes(nodes, l.With(logger.Str("module", ModuleName)))}
}

// AttachToGRPC implements [graceful.GRPCAttacher].
func (m *Module) AttachToGRPC(registrar grpc.ServiceRegistrar) {
	hivev1.RegisterNodeServiceServer(registrar, m.server)
}
