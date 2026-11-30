package omni

import (
	"context"

	"google.golang.org/grpc/stats"
)

// connLost receives a value whenever a connection of the Omni client closes.
var connLost = make(chan struct{}, 1)

// ConnectionLost receives a value whenever the gRPC connection to Omni
// closes: Omni went away, keepalive found the connection dead, or Omni closed
// it (e.g. during a restart). gRPC reconnects on the next call, so the
// receiver should check whether Omni is still reachable.
//
// Watches cannot be used for this: the COSI client retries a broken watch
// internally for up to 15 minutes without reporting it.
func ConnectionLost() <-chan struct{} { return connLost }

// connStatsHandler reports closed connections on connLost. gRPC calls it for
// every connection and RPC, so it must be cheap.
type connStatsHandler struct{}

func (connStatsHandler) TagRPC(ctx context.Context, _ *stats.RPCTagInfo) context.Context { return ctx }
func (connStatsHandler) HandleRPC(context.Context, stats.RPCStats)                       {}
func (connStatsHandler) TagConn(ctx context.Context, _ *stats.ConnTagInfo) context.Context {
	return ctx
}

func (connStatsHandler) HandleConn(_ context.Context, s stats.ConnStats) {
	if _, ok := s.(*stats.ConnEnd); ok {
		select {
		case connLost <- struct{}{}:
		default:
		}
	}
}
