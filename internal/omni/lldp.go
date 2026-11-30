package omni

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	cosiapi "github.com/cosi-project/runtime/api/v1alpha1"
	"github.com/cosi-project/runtime/pkg/safe"
	cosistate "github.com/cosi-project/runtime/pkg/state"
	cosiclient "github.com/cosi-project/runtime/pkg/state/protobuf/client"
	talosnet "github.com/siderolabs/talos/pkg/machinery/resources/network"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

// LLDPNeighbor is a switch port seen over LLDP on one of a machine's links
// (Talos 1.15+).
type LLDPNeighbor struct {
	// Link is the machine's interface the neighbor was seen on.
	Link              string `json:"link"`
	ChassisID         string `json:"chassisId,omitempty"`
	SystemName        string `json:"systemName,omitempty"`
	SystemDescription string `json:"systemDescription,omitempty"`
	PortID            string `json:"portId,omitempty"`
	PortDescription   string `json:"portDescription,omitempty"`
}

// ErrLLDPUnavailable is returned when the machine cannot report LLDP
// neighbors (Talos before 1.15).
var ErrLLDPUnavailable = errors.New("LLDP is not available on this machine")

// GetLLDPNeighbors reads the LLDP neighbors of a machine through Omni's Talos
// API proxy. Omni routes a request with a single "node" header straight to
// the machine, including machines in maintenance mode.
func GetLLDPNeighbors(ctx context.Context, machineID string) ([]LLDPNeighbor, error) {
	if omniClient == nil {
		return nil, errors.New("Omni client not initialised")
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	// Talos() adds the Talos runtime header; nodeConn adds the single node.
	st := cosistate.WrapCore(cosiclient.NewAdapter(cosiapi.NewStateClient(nodeConn{conn: omniClient.Talos(), node: machineID})))
	list, err := safe.StateListAll[*talosnet.LLDPNeighborStatus](ctx, st)
	if err != nil {
		if cosistate.IsNotFoundError(err) || isUnknownResourceType(err) {
			return nil, ErrLLDPUnavailable
		}
		return nil, err
	}

	var out []LLDPNeighbor
	for r := range list.All() {
		for _, n := range r.TypedSpec().Neighbors {
			out = append(out, LLDPNeighbor{
				Link:              r.Metadata().ID(),
				ChassisID:         n.ChassisID,
				SystemName:        n.SystemName,
				SystemDescription: n.SystemDescription,
				PortID:            n.PortID,
				PortDescription:   n.PortDescription,
			})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Link != out[j].Link {
			return out[i].Link < out[j].Link
		}
		return out[i].ChassisID < out[j].ChassisID
	})
	return out, nil
}

// isUnknownResourceType reports a Talos version without the LLDP resource.
func isUnknownResourceType(err error) bool {
	msg := err.Error()
	return strings.Contains(msg, "unsupported resource type") || strings.Contains(msg, "not registered")
}

// nodeConn adds a single target node to every call.
type nodeConn struct {
	conn grpc.ClientConnInterface
	node string
}

func (c nodeConn) ctx(ctx context.Context) context.Context {
	return metadata.AppendToOutgoingContext(ctx, "node", c.node)
}

func (c nodeConn) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	return c.conn.Invoke(c.ctx(ctx), method, args, reply, opts...)
}

func (c nodeConn) NewStream(ctx context.Context, desc *grpc.StreamDesc, method string, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	return c.conn.NewStream(c.ctx(ctx), desc, method, opts...)
}
