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

// browserAttachProcedure is where browsers open a tab's WebSocket under the
// node's prefix: the path of the RPC it stands in for.
const browserAttachProcedure = "/" + nodev1connect.BrowserServiceName + "/AttachTab"

// attachBrowser bridges a WebSocket to the node's AttachTab stream: each binary
// message is one AttachTabRequest or AttachTabResponse in protobuf encoding.
func (n *Node) attachBrowser(w http.ResponseWriter, r *http.Request, originPatterns []string) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: originPatterns})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(-1)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	client := connect.NewClient(connecthttp.NewTransport(&http.Client{Transport: n}, "http://node"))
	stream, err := nodev1connect.NewBrowserServiceClient(client).AttachTab(ctx)
	if err != nil {
		ws.Close(closeCode(err), closeReason(err))
		return
	}
	defer stream.Close()

	go func() {
		defer cancel()
		for {
			_, data, err := ws.Read(ctx)
			if err != nil {
				return
			}
			req := new(nodev1.AttachTabRequest)
			if err := proto.Unmarshal(data, req); err != nil {
				ws.Close(websocket.StatusUnsupportedData, "not an AttachTabRequest")
				return
			}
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
