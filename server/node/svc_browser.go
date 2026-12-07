package node

import (
	"context"
	"errors"
	"io"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/gen/trizano/node/v1/nodev1connect"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

type browserService struct{ n *Node }

func (s browserService) ListTabs(_ context.Context, _ *nodev1.ListTabsRequest) (*nodev1.ListTabsResponse, error) {
	return &nodev1.ListTabsResponse{Tabs: s.n.browser.List()}, nil
}

func (s browserService) CreateTab(ctx context.Context, req *nodev1.CreateTabRequest) (*nodev1.CreateTabResponse, error) {
	tab, err := s.n.browser.CreateTab(ctx, req)
	if err != nil {
		return nil, err
	}
	return &nodev1.CreateTabResponse{Tab: tab}, nil
}

func (s browserService) CloseTab(ctx context.Context, req *nodev1.CloseTabRequest) (*nodev1.CloseTabResponse, error) {
	return &nodev1.CloseTabResponse{}, s.n.browser.CloseTab(ctx, req.Name)
}

func (s browserService) CaptureAnnotation(ctx context.Context, req *nodev1.CaptureAnnotationRequest) (*nodev1.CaptureAnnotationResponse, error) {
	return s.n.browser.CaptureAnnotation(ctx, req)
}

func (s browserService) AttachTab(ctx context.Context, stream nodev1connect.BrowserServiceAttachTabServerStream) error {
	first, err := stream.Receive()
	if err != nil {
		return err
	}
	startTab := first.GetStartTab()
	if startTab == "" {
		return connect.NewError(connect.CodeInvalidArgument, l10n.T("The first message must give a tab name"))
	}
	viewer, err := s.n.browser.Attach(ctx, startTab)
	if err != nil {
		return err
	}
	defer viewer.Close()

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	incoming := make(chan *nodev1.AttachTabRequest, 16)
	recvErr := make(chan error, 1)
	go func() {
		defer close(incoming)
		for {
			req, err := stream.Receive()
			if err != nil {
				if !errors.Is(err, io.EOF) {
					recvErr <- err
				}
				return
			}
			select {
			case incoming <- req:
			case <-runCtx.Done():
				return
			}
		}
	}()

	inputErr := make(chan error, 1)
	go func() {
		err := viewer.RunInput(runCtx, incoming)
		inputErr <- err
		cancel()
	}()

	for {
		res, ok := viewer.Next(runCtx)
		if !ok {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			select {
			case err := <-recvErr:
				return err
			case err := <-inputErr:
				return err
			default:
				return nil
			}
		}
		if err := stream.Send(res); err != nil {
			return err
		}
	}
}
