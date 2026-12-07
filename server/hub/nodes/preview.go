package nodes

import (
	"context"
	"errors"
	"io"
	"net/http"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/gen/tether/node/v1/nodev1connect"
)

// previewDialProcedure is where clients open a preview TCP tunnel WebSocket,
// under the node's prefix: the path of the RPC it stands in for.
const previewDialProcedure = nodev1connect.PreviewServiceDialProcedure

// dialPreview bridges a WebSocket to the node's PreviewService.Dial bidi
// stream: each binary message is one protobuf-encoded DialRequest or
// DialResponse.
func (n *Node) dialPreview(w http.ResponseWriter, r *http.Request, originPatterns []string) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: originPatterns})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(-1)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	client := connect.NewClient(connecthttp.NewTransport(&http.Client{Transport: n}, "http://node"))
	stream, err := nodev1connect.NewPreviewServiceClient(client).Dial(ctx)
	if err != nil {
		ws.Close(closeCode(err), closeReason(err))
		return
	}
	defer stream.Close()

	go func() {
		for {
			_, data, err := ws.Read(ctx)
			if err != nil {
				cancel()
				return
			}
			req := new(nodev1.DialRequest)
			if err := proto.Unmarshal(data, req); err != nil {
				ws.Close(websocket.StatusUnsupportedData, "not a DialRequest")
				cancel()
				return
			}
			// The node half-closes toward the port; keep reading so a closed
			// WebSocket still cancels the stream.
			if req.GetCloseWrite() != nil {
				stream.CloseSend()
				continue
			}
			// Do not cancel ctx when stream.Send fails: let stream.Receive read
			// the node's Connect error (e.g. 4400 port not listening) first.
			if err := stream.Send(req); err != nil {
				return
			}
		}
	}()
	for {
		res, err := stream.Receive()
		if errors.Is(err, io.EOF) {
			ws.Close(websocket.StatusNormalClosure, "")
			return
		}
		if err != nil {
			ws.Close(closeCode(err), closeReason(err))
			return
		}
		data, err := proto.Marshal(res)
		if err != nil {
			ws.Close(websocket.StatusInternalError, closeReason(err))
			return
		}
		if err := ws.Write(ctx, websocket.MessageBinary, data); err != nil {
			return
		}
	}
}
