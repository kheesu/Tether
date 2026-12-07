package forward_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/kheesu/tether/desktop-go/internal/desktop"
	"github.com/kheesu/tether/desktop-go/internal/forward"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

func TestForwardTCPAndWebSocketRoundTrip(t *testing.T) {
	// Simulated remote dev server serving both plain HTTP and WebSocket echo.
	devMux := http.NewServeMux()
	devMux.HandleFunc("/ping", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "pong:%s", r.URL.Query().Get("v"))
	})
	devMux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		for {
			typ, data, err := ws.Read(r.Context())
			if err != nil {
				return
			}
			if err := ws.Write(r.Context(), typ, data); err != nil {
				return
			}
		}
	})
	devSrv := httptest.NewServer(devMux)
	t.Cleanup(devSrv.Close)
	devAddr := devSrv.Listener.Addr().String()

	// Fake hub WebSocket endpoint speaking PreviewService.Dial protobuf frames
	// and bridging raw TCP bytes to devSrv.
	var seenPort atomic.Uint32
	var seenAnnotate atomic.Bool
	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/tether.node.v1.PreviewService/Dial") {
			http.NotFound(w, r)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer ws.CloseNow()
		ws.SetReadLimit(-1)

		ctx := r.Context()
		_, first, err := ws.Read(ctx)
		if err != nil {
			return
		}
		req := new(nodev1.DialRequest)
		if err := proto.Unmarshal(first, req); err != nil {
			return
		}
		open := req.GetOpen()
		if open == nil {
			return
		}
		seenPort.Store(open.Port)
		seenAnnotate.Store(open.Annotate)

		rawConn, err := net.Dial("tcp", devAddr)
		if err != nil {
			_ = ws.Close(websocket.StatusCode(4404), err.Error())
			return
		}
		tcp := rawConn.(*net.TCPConn)
		defer tcp.Close()

		var wg sync.WaitGroup
		wg.Go(func() {
			buf := make([]byte, 32<<10)
			for {
				n, err := tcp.Read(buf)
				if n > 0 {
					frame, _ := proto.Marshal(&nodev1.DialResponse{
						Kind: &nodev1.DialResponse_Data{Data: buf[:n]},
					})
					if ws.Write(ctx, websocket.MessageBinary, frame) != nil {
						return
					}
				}
				if errors.Is(err, io.EOF) {
					frame, _ := proto.Marshal(&nodev1.DialResponse{
						Kind: &nodev1.DialResponse_CloseWrite{CloseWrite: &nodev1.DialClose{}},
					})
					_ = ws.Write(ctx, websocket.MessageBinary, frame)
					return
				}
				if err != nil {
					return
				}
			}
		})

		for {
			_, data, err := ws.Read(ctx)
			if err != nil {
				break
			}
			msg := new(nodev1.DialRequest)
			if err := proto.Unmarshal(data, msg); err != nil {
				break
			}
			switch k := msg.Kind.(type) {
			case *nodev1.DialRequest_Data:
				if _, err := tcp.Write(k.Data); err != nil {
					break
				}
			case *nodev1.DialRequest_CloseWrite:
				_ = tcp.CloseWrite()
			}
		}
		wg.Wait()
	}))
	t.Cleanup(hubSrv.Close)

	hubWSBase := "ws" + strings.TrimPrefix(hubSrv.URL, "http")
	dial := func(ctx context.Context, node string) (*websocket.Conn, error) {
		ws, _, err := websocket.Dial(ctx, fmt.Sprintf("%s/nodes/%s/tether.node.v1.PreviewService/Dial", hubWSBase, node), nil)
		return ws, err
	}

	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := uint16(probe.Addr().(*net.TCPAddr).Port)
	probe.Close()

	mgr := forward.New()
	t.Cleanup(mgr.StopAll)

	entry, err := mgr.Start("vps-1", port, dial)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	want := desktop.ForwardEntry{Node: "vps-1", Port: port}
	if entry != want {
		t.Fatalf("Start returned %+v, want %+v", entry, want)
	}
	if list := mgr.List(); len(list) != 1 || list[0] != want {
		t.Fatalf("List = %+v, want [%+v]", list, want)
	}

	// Second node claiming the same port is rejected.
	if _, err := mgr.Start("vps-2", port, dial); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("本机端口 %d 已被占用", port)) {
		t.Fatalf("expected conflict error, got %v", err)
	}

	// 1. Raw TCP half-close + HTTP response round-trip.
	raw, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 5*time.Second)
	if err != nil {
		t.Fatalf("dial local forward: %v", err)
	}
	tcp := raw.(*net.TCPConn)
	if _, err := io.WriteString(tcp, fmt.Sprintf("GET /ping?v=ok HTTP/1.1\r\nHost: 127.0.0.1:%d\r\nConnection: close\r\n\r\n", port)); err != nil {
		t.Fatal(err)
	}
	if err := tcp.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	respBytes, err := io.ReadAll(tcp)
	tcp.Close()
	if err != nil {
		t.Fatalf("read forwarded tcp: %v", err)
	}
	if !strings.Contains(string(respBytes), "pong:ok") {
		t.Fatalf("unexpected forwarded HTTP response: %q", string(respBytes))
	}
	if seenPort.Load() != uint32(port) || !seenAnnotate.Load() {
		t.Fatalf("DialOpen = (port=%d, annotate=%v), want (%d, true)", seenPort.Load(), seenAnnotate.Load(), port)
	}

	// 2. WebSocket echo round-trip through the forwarded local listener.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	echoWS, _, err := websocket.Dial(ctx, fmt.Sprintf("ws://127.0.0.1:%d/ws", port), nil)
	if err != nil {
		t.Fatalf("dial forwarded ws: %v", err)
	}
	for _, msg := range []string{"hmr-1", "hmr-2"} {
		if err := echoWS.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
			t.Fatalf("write ws %q: %v", msg, err)
		}
		typ, got, err := echoWS.Read(ctx)
		if err != nil {
			t.Fatalf("read ws %q: %v", msg, err)
		}
		if typ != websocket.MessageText || string(got) != msg {
			t.Fatalf("ws echo = (%v, %q), want (%v, %q)", typ, string(got), websocket.MessageText, msg)
		}
	}
	_ = echoWS.Close(websocket.StatusNormalClosure, "")

	mgr.Stop(port)
	if list := mgr.List(); len(list) != 0 {
		t.Fatalf("List after Stop = %+v, want empty", list)
	}
}
