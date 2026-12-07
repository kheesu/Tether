package node

import (
	"context"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
)

// The Connect handler of EventService. It only streams the node's event log.

type eventService struct{ n *Node }

func (s eventService) Watch(ctx context.Context, req *nodev1.WatchRequest, stream nodev1connect.EventServiceWatchServerStream) error {
	sub := s.n.events.Subscribe(req.Since, req.Boot)
	defer sub.Close()
	helloSeq := sub.Head
	if sub.Resumed {
		helloSeq = req.Since
	}
	hello := &nodev1.Event{Seq: helloSeq, Kind: &nodev1.Event_Hello{Hello: &nodev1.Hello{Resumed: sub.Resumed, Boot: s.n.events.Boot()}}}
	if err := stream.Send(&nodev1.WatchResponse{Event: hello}); err != nil {
		return err
	}
	for _, ev := range sub.Backlog {
		if err := stream.Send(&nodev1.WatchResponse{Event: ev}); err != nil {
			return err
		}
	}
	for {
		select {
		case ev := <-sub.C():
			if err := stream.Send(&nodev1.WatchResponse{Event: ev}); err != nil {
				return err
			}
		case <-sub.Done():
			return connect.NewError(connect.CodeUnavailable, sub.Err().Error())
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
