package hub_test

import (
	"compress/gzip"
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

	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
	"github.com/kheesu/tether/server/hub"
)

// TestPreviewTunnelThroughHub exercises PreviewService.Dial end to end through
// the hub's WebSocket bridge with a local TCP listener acting like the desktop port
// forwarder: HTTP keep-alive reuse, WebSocket HMR echo, and 44xx close on a
// closed port.
func TestPreviewTunnelThroughHub(t *testing.T) {
	th := startHub(t, tools(t), hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))

	// Simulated dev server on the node: serves both plain HTTP and a WebSocket
	// echo endpoint (like Vite HMR).
	mux := http.NewServeMux()
	mux.HandleFunc("/hello", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "%s|%s", r.RemoteAddr, r.URL.Query().Get("n"))
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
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
	devSrv := httptest.NewServer(mux)
	t.Cleanup(devSrv.Close)
	targetPort := uint32(devSrv.Listener.Addr().(*net.TCPAddr).Port)

	wsURL := "ws" + strings.TrimPrefix(th.url, "http") + "/nodes/" + th.local + "/tether.node.v1.PreviewService/Dial"
	bearer := http.Header{"Authorization": {"Bearer " + th.token}}

	// Local TCP listener playing the role of the desktop port forwarder: one hub
	// WebSocket tunnel per accepted local TCP connection.
	localLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fwdCtx, cancelFwd := context.WithCancel(th.ctx)
	var accepted atomic.Int32
	var wg sync.WaitGroup
	t.Cleanup(func() {
		cancelFwd()
		localLn.Close()
		wg.Wait()
	})
	wg.Go(func() {
		for {
			raw, err := localLn.Accept()
			if err != nil {
				return
			}
			accepted.Add(1)
			tcpConn := raw.(*net.TCPConn)
			wg.Go(func() {
				forwardTCPViaPreviewWS(fwdCtx, tcpConn, wsURL, bearer, targetPort, false)
			})
		}
	})
	localAddr := localLn.Addr().String()

	// 1. Two sequential HTTP requests reuse the same keep-alive TCP connection
	//    and the same hub WebSocket tunnel.
	httpClient := &http.Client{Transport: &http.Transport{}}
	defer httpClient.CloseIdleConnections()
	get := func(n string) (remoteAddr, gotN string) {
		t.Helper()
		resp, err := httpClient.Get("http://" + localAddr + "/hello?n=" + n)
		if err != nil {
			t.Fatalf("GET /hello?n=%s: %v", n, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /hello?n=%s status %d", n, resp.StatusCode)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		addr, val, ok := strings.Cut(string(body), "|")
		if !ok {
			t.Fatalf("unexpected body %q", string(body))
		}
		return addr, val
	}
	addr1, val1 := get("1")
	addr2, val2 := get("2")
	if val1 != "1" || val2 != "2" {
		t.Fatalf("got values %q, %q; want 1, 2", val1, val2)
	}
	if addr1 != addr2 {
		t.Fatalf("keep-alive did not reuse backend connection: %q vs %q", addr1, addr2)
	}
	if got := accepted.Load(); got != 1 {
		t.Fatalf("keep-alive opened %d local connections, want 1", got)
	}
	httpClient.CloseIdleConnections()

	// 2. WebSocket echo through the local listener works end to end (HMR).
	wsCtx, cancelWS := context.WithTimeout(th.ctx, 10*time.Second)
	defer cancelWS()
	echoConn, _, err := websocket.Dial(wsCtx, "ws://"+localAddr+"/ws", nil)
	if err != nil {
		t.Fatalf("dial echo ws: %v", err)
	}
	for _, msg := range []string{"hmr-update-1", "hmr-update-2"} {
		if err := echoConn.Write(wsCtx, websocket.MessageText, []byte(msg)); err != nil {
			t.Fatalf("write echo %q: %v", msg, err)
		}
		typ, got, err := echoConn.Read(wsCtx)
		if err != nil {
			t.Fatalf("read echo %q: %v", msg, err)
		}
		if typ != websocket.MessageText || string(got) != msg {
			t.Fatalf("echo got (%v, %q), want (%v, %q)", typ, string(got), websocket.MessageText, msg)
		}
	}
	if err := echoConn.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatalf("close echo ws: %v", err)
	}

	// 3. Dialing a port that is not listening closes the tunnel WS with 44xx.
	unusedLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	unusedPort := uint32(unusedLn.Addr().(*net.TCPAddr).Port)
	unusedLn.Close()

	closedConn, _, err := websocket.Dial(wsCtx, wsURL, &websocket.DialOptions{HTTPHeader: bearer})
	if err != nil {
		t.Fatalf("dial preview ws for unused port: %v", err)
	}
	defer closedConn.CloseNow()
	openBytes, err := proto.Marshal(&nodev1.DialRequest{
		Kind: &nodev1.DialRequest_Open{Open: &nodev1.DialOpen{Port: unusedPort}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := closedConn.Write(wsCtx, websocket.MessageBinary, openBytes); err != nil {
		t.Fatalf("send open for unused port: %v", err)
	}
	_, _, err = closedConn.Read(wsCtx)
	status := websocket.CloseStatus(err)
	if status < 4400 || status >= 4500 {
		t.Fatalf("unused port close status = %d (%v), want 44xx", status, err)
	}
	if !strings.Contains(err.Error(), "没有在监听") {
		t.Fatalf("unused port close reason %q does not explain port is not listening", err.Error())
	}
}

// TestPreviewAnnotateThroughHub exercises PreviewService.Dial with
// annotate=true through the hub's WebSocket bridge: gzip HTML injection,
// /__tether/annotate.js serving, and WebSocket echo passthrough.
func TestPreviewAnnotateThroughHub(t *testing.T) {
	th := startHub(t, tools(t), hub.Config{})
	waitFor(t, th.events, "local node online", nodeOnline("nodes/"+th.local))

	const htmlDoc = `<!doctype html><html><head><title>Dev App</title></head><body><button id="go">Go</button></body></html>`
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'self'")
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			_, _ = io.WriteString(gz, htmlDoc)
			_ = gz.Close()
			return
		}
		_, _ = io.WriteString(w, htmlDoc)
	})
	mux.HandleFunc("/ws", func(w http.ResponseWriter, r *http.Request) {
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
	devSrv := httptest.NewServer(mux)
	t.Cleanup(devSrv.Close)
	targetPort := uint32(devSrv.Listener.Addr().(*net.TCPAddr).Port)

	wsURL := "ws" + strings.TrimPrefix(th.url, "http") + "/nodes/" + th.local + "/tether.node.v1.PreviewService/Dial"
	bearer := http.Header{"Authorization": {"Bearer " + th.token}}

	localLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	fwdCtx, cancelFwd := context.WithCancel(th.ctx)
	var wg sync.WaitGroup
	t.Cleanup(func() {
		cancelFwd()
		localLn.Close()
		wg.Wait()
	})
	wg.Go(func() {
		for {
			raw, err := localLn.Accept()
			if err != nil {
				return
			}
			tcpConn := raw.(*net.TCPConn)
			wg.Go(func() {
				forwardTCPViaPreviewWS(fwdCtx, tcpConn, wsURL, bearer, targetPort, true)
			})
		}
	})
	localAddr := localLn.Addr().String()

	// 1. HTML document request advertising gzip still gets uncompressed HTML
	//    with the annotation script injected right after <head> and CSP stripped.
	httpClient := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	defer httpClient.CloseIdleConnections()
	req, err := http.NewRequest(http.MethodGet, "http://"+localAddr+"/", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Sec-Fetch-Dest", "iframe")
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := httpClient.Do(req)
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	bodyBytes, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Content-Encoding"); got != "" {
		t.Fatalf("Content-Encoding = %q, want empty", got)
	}
	if got := resp.Header.Get("Content-Security-Policy"); got != "" {
		t.Fatalf("Content-Security-Policy = %q, want stripped", got)
	}
	const wantSnippet = `<head><script src="/__tether/annotate.js"></script><title>Dev App</title>`
	if !strings.Contains(string(bodyBytes), wantSnippet) {
		t.Fatalf("HTML body %q does not contain %q", string(bodyBytes), wantSnippet)
	}

	// 2. /__tether/annotate.js is served by the node and contains __tetherAnnotate.
	scriptResp, err := httpClient.Get("http://" + localAddr + "/__tether/annotate.js")
	if err != nil {
		t.Fatalf("GET /__tether/annotate.js: %v", err)
	}
	scriptBytes, err := io.ReadAll(scriptResp.Body)
	scriptResp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if scriptResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /__tether/annotate.js status %d", scriptResp.StatusCode)
	}
	if !strings.Contains(string(scriptBytes), "__tetherAnnotate") {
		t.Fatalf("annotate.js missing __tetherAnnotate")
	}
	httpClient.CloseIdleConnections()

	// 3. WebSocket echo still works through the annotate HTTP reverse proxy.
	wsCtx, cancelWS := context.WithTimeout(th.ctx, 10*time.Second)
	defer cancelWS()
	echoConn, _, err := websocket.Dial(wsCtx, "ws://"+localAddr+"/ws", nil)
	if err != nil {
		t.Fatalf("dial echo ws: %v", err)
	}
	for _, msg := range []string{"annotate-ws-1", "annotate-ws-2"} {
		if err := echoConn.Write(wsCtx, websocket.MessageText, []byte(msg)); err != nil {
			t.Fatalf("write echo %q: %v", msg, err)
		}
		typ, got, err := echoConn.Read(wsCtx)
		if err != nil {
			t.Fatalf("read echo %q: %v", msg, err)
		}
		if typ != websocket.MessageText || string(got) != msg {
			t.Fatalf("echo got (%v, %q), want (%v, %q)", typ, string(got), websocket.MessageText, msg)
		}
	}
	if err := echoConn.Close(websocket.StatusNormalClosure, ""); err != nil {
		t.Fatalf("close echo ws: %v", err)
	}
}

func forwardTCPViaPreviewWS(parentCtx context.Context, tcpConn *net.TCPConn, wsURL string, headers http.Header, port uint32, annotate bool) {
	defer tcpConn.Close()
	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	ws, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: headers})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(-1)

	openFrame, err := proto.Marshal(&nodev1.DialRequest{
		Kind: &nodev1.DialRequest_Open{Open: &nodev1.DialOpen{Port: port, Annotate: annotate}},
	})
	if err != nil {
		return
	}
	if err := ws.Write(ctx, websocket.MessageBinary, openFrame); err != nil {
		return
	}

	stopClose := context.AfterFunc(ctx, func() { tcpConn.Close() })
	defer stopClose()

	var wg sync.WaitGroup
	wg.Go(func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := tcpConn.Read(buf)
			if n > 0 {
				frame, mErr := proto.Marshal(&nodev1.DialRequest{
					Kind: &nodev1.DialRequest_Data{Data: buf[:n]},
				})
				if mErr != nil || ws.Write(ctx, websocket.MessageBinary, frame) != nil {
					cancel()
					return
				}
			}
			if errors.Is(err, io.EOF) {
				frame, mErr := proto.Marshal(&nodev1.DialRequest{
					Kind: &nodev1.DialRequest_CloseWrite{CloseWrite: &nodev1.DialClose{}},
				})
				if mErr == nil {
					_ = ws.Write(ctx, websocket.MessageBinary, frame)
				}
				return
			}
			if err != nil {
				cancel()
				return
			}
		}
	})

readLoop:
	for {
		_, data, err := ws.Read(ctx)
		if err != nil {
			cancel()
			break
		}
		res := new(nodev1.DialResponse)
		if err := proto.Unmarshal(data, res); err != nil {
			cancel()
			break
		}
		switch kind := res.Kind.(type) {
		case *nodev1.DialResponse_Data:
			if _, err := tcpConn.Write(kind.Data); err != nil {
				cancel()
				break readLoop
			}
		case *nodev1.DialResponse_CloseWrite:
			_ = tcpConn.CloseWrite()
		}
	}
	wg.Wait()
}
