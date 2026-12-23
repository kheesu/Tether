// Package forward manages loopback TCP listeners that forward 127.0.0.1:<port>
// through a Hub's PreviewService.Dial WebSocket tunnel with annotation enabled.
package forward

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/coder/websocket"
	"google.golang.org/protobuf/proto"

	"github.com/kheesu/tether/desktop-go/internal/desktop"
	"github.com/kheesu/tether/desktop-go/internal/l10n"
	nodev1 "github.com/kheesu/tether/server/gen/tether/node/v1"
)

var _ desktop.Forwards = (*Manager)(nil)

type activeForward struct {
	node   string
	ln     net.Listener
	cancel context.CancelFunc
}

// Manager holds active loopback preview port forwards keyed by local port.
type Manager struct {
	mu      sync.Mutex
	entries map[uint16]*activeForward
}

// New returns an empty preview port forward manager.
func New() *Manager {
	return &Manager{entries: make(map[uint16]*activeForward)}
}

// List returns active forwards ordered by port (always non-nil).
func (m *Manager) List() []desktop.ForwardEntry {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]desktop.ForwardEntry, 0, len(m.entries))
	for port, active := range m.entries {
		out = append(out, desktop.ForwardEntry{Node: active.node, Port: port})
	}
	slices.SortFunc(out, func(a, b desktop.ForwardEntry) int {
		return cmp.Compare(a.Port, b.Port)
	})
	return out
}

// Start opens a loopback TCP listener on 127.0.0.1:<port> forwarding to node's
// same loopback port. Fails if another process or another node holds port.
func (m *Manager) Start(node string, port uint16, dial desktop.TunnelDialFunc) (desktop.ForwardEntry, error) {
	if port == 0 {
		return desktop.ForwardEntry{}, errors.New(l10n.T("The port must be between 1 and 65535"))
	}
	if node == "" || strings.ContainsAny(node, "/\\") || strings.Contains(node, "..") || strings.IndexFunc(node, unicode.IsSpace) >= 0 {
		return desktop.ForwardEntry{}, errors.New(l10n.T("Invalid node ID"))
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if existing, ok := m.entries[port]; ok {
		if existing.node == node {
			return desktop.ForwardEntry{Node: node, Port: port}, nil
		}
		return desktop.ForwardEntry{}, fmt.Errorf(l10n.T("Port %d on this machine is already in use"), port)
	}

	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		if isAddrInUse(err) {
			return desktop.ForwardEntry{}, fmt.Errorf(l10n.T("Port %d on this machine is already in use"), port)
		}
		return desktop.ForwardEntry{}, fmt.Errorf(l10n.T("Couldn't listen on local port %d: %w"), port, err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	m.entries[port] = &activeForward{node: node, ln: ln, cancel: cancel}
	go acceptLoop(ctx, ln, node, port, dial)
	return desktop.ForwardEntry{Node: node, Port: port}, nil
}

// Stop closes the listener and cancels active connections for port.
func (m *Manager) Stop(port uint16) {
	m.mu.Lock()
	active, ok := m.entries[port]
	if ok {
		delete(m.entries, port)
	}
	m.mu.Unlock()
	if ok {
		active.cancel()
		_ = active.ln.Close()
	}
}

// StopAll closes every active forward listener and cancels its connections.
func (m *Manager) StopAll() {
	m.mu.Lock()
	entries := m.entries
	m.entries = make(map[uint16]*activeForward)
	m.mu.Unlock()
	for _, active := range entries {
		active.cancel()
		_ = active.ln.Close()
	}
}

func acceptLoop(ctx context.Context, ln net.Listener, node string, port uint16, dial desktop.TunnelDialFunc) {
	for {
		raw, err := ln.Accept()
		if err != nil {
			return
		}
		tcp := raw.(*net.TCPConn)
		_ = tcp.SetNoDelay(true)
		go relayConnection(ctx, tcp, node, port, dial)
	}
}

func relayConnection(parentCtx context.Context, tcp *net.TCPConn, node string, port uint16, dial desktop.TunnelDialFunc) {
	defer tcp.Close()
	if parentCtx.Err() != nil {
		return
	}

	ctx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	ws, err := dial(ctx, node)
	if err != nil {
		if parentCtx.Err() == nil {
			writeDialErrorHTTP(tcp, err.Error())
		}
		return
	}
	defer ws.CloseNow()
	ws.SetReadLimit(-1)

	openFrame, err := proto.Marshal(&nodev1.DialRequest{
		Kind: &nodev1.DialRequest_Open{Open: &nodev1.DialOpen{Port: uint32(port), Annotate: true}},
	})
	if err != nil {
		return
	}
	if err := ws.Write(ctx, websocket.MessageBinary, openFrame); err != nil {
		return
	}

	stopClose := context.AfterFunc(ctx, func() { _ = tcp.Close() })
	defer stopClose()

	var wg sync.WaitGroup
	wg.Go(func() {
		buf := make([]byte, 32<<10)
		for {
			n, err := tcp.Read(buf)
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
				_ = ws.Close(websocket.StatusNormalClosure, "")
				cancel()
				return
			}
		}
	})

readLoop:
	for {
		typ, data, err := ws.Read(ctx)
		if err != nil || typ != websocket.MessageBinary {
			_ = tcp.CloseWrite()
			cancel()
			break
		}
		res := new(nodev1.DialResponse)
		if err := proto.Unmarshal(data, res); err != nil {
			_ = ws.Close(websocket.StatusNormalClosure, "")
			cancel()
			break
		}
		switch kind := res.Kind.(type) {
		case *nodev1.DialResponse_Data:
			if _, err := tcp.Write(kind.Data); err != nil {
				_ = ws.Close(websocket.StatusNormalClosure, "")
				cancel()
				break readLoop
			}
		case *nodev1.DialResponse_CloseWrite:
			_ = tcp.CloseWrite()
		default:
			_ = ws.Close(websocket.StatusNormalClosure, "")
			cancel()
			break readLoop
		}
	}
	wg.Wait()
}

func writeDialErrorHTTP(tcp *net.TCPConn, msg string) {
	escaped := html.EscapeString(msg)
	body := fmt.Sprintf(
		`<!doctype html><meta charset="utf-8"><title>%s</title>`+
			`<body style="font-family:system-ui,sans-serif;padding:24px;color:#334155">`+
			`<h3 style="margin:0 0 8px;font-size:15px">%s</h3>`+
			`<p style="margin:0;font-size:13px">%s</p></body>`,
		html.EscapeString(l10n.T("Preview connection failed")), html.EscapeString(l10n.T("Couldn't connect to the preview")), escaped,
	)
	resp := fmt.Sprintf(
		"HTTP/1.1 502 Bad Gateway\r\nContent-Type: text/html; charset=utf-8\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s",
		len(body), body,
	)
	_, _ = io.WriteString(tcp, resp)
	_ = tcp.CloseWrite()
}
