package node

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"sync"
	"syscall"

	"connectrpc.com/connect/v2"

	nodev1 "github.com/1molchuan/trizano/server/gen/trizano/node/v1"
	"github.com/1molchuan/trizano/server/gen/trizano/node/v1/nodev1connect"
	"github.com/1molchuan/trizano/server/node/browser"

	"github.com/1molchuan/trizano/server/internal/l10n"
)

// wsaeconnrefused is Winsock's "connection refused"; on Windows
// syscall.ECONNREFUSED is an invented value that real dial errors never carry.
const wsaeconnrefused = syscall.Errno(10061)

const (
	annotateScriptPath = "/__trizano/annotate.js"
	annotateScriptTag  = `<script src="/__trizano/annotate.js"></script>`
)

//go:embed preview_bridge.js
var previewBridgeScript string

var (
	forwardedAnnotateJS = []byte(browser.AnnotateScript() + "\n" + previewBridgeScript)
	headTagRe           = regexp.MustCompile(`(?i)<head(\s[^>]*)?>`)
)

// previewService implements trizano.node.v1.PreviewService: a byte tunnel to
// a loopback port on this node, optionally running an HTTP/1.1 reverse proxy
// that injects the in-page annotation script.
type previewService struct{}

func (previewService) Dial(ctx context.Context, stream nodev1connect.PreviewServiceDialServerStream) error {
	first, err := stream.Receive()
	if err != nil {
		return err
	}
	open := first.GetOpen()
	port := open.GetPort()
	if port == 0 || port > 65535 {
		return connect.NewError(connect.CodeInvalidArgument, l10n.T("The first message must give a port from 1 to 65535"))
	}
	if open.GetAnnotate() {
		return serveAnnotatedPreview(ctx, stream, port)
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))))
	if errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, wsaeconnrefused) {
		return connect.Errorf(connect.CodeFailedPrecondition, l10n.T("Nothing is listening on port %d"), port)
	}
	if err != nil {
		return connect.Errorf(connect.CodeUnavailable, l10n.T("Couldn't connect to port %d: %v"), port, err)
	}
	if err := stream.SendHeaders(); err != nil {
		conn.Close()
		return err
	}
	return relayPreviewStream(ctx, stream, conn, port)
}

func relayPreviewStream(ctx context.Context, stream nodev1connect.PreviewServiceDialServerStream, conn net.Conn, port uint32) error {
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()

	// Client to port, until close_write or the end of the request stream.
	// TCPConn supports half-close via CloseWrite; net.Pipe closes directly.
	toPort := make(chan error, 1)
	go func() {
		for {
			req, err := stream.Receive()
			if errors.Is(err, io.EOF) || req.GetCloseWrite() != nil {
				if cw, ok := conn.(interface{ CloseWrite() error }); ok {
					toPort <- cw.CloseWrite()
				} else {
					toPort <- conn.Close()
				}
				return
			}
			if err != nil {
				conn.Close()
				toPort <- err
				return
			}
			if _, err := conn.Write(req.GetData()); err != nil {
				toPort <- connect.Errorf(connect.CodeUnavailable, l10n.T("Couldn't write to port %d: %v"), port, err)
				return
			}
		}
	}()

	// Port to client, then close_write once the port has finished writing.
	buf := make([]byte, 32<<10)
	for {
		n, err := conn.Read(buf)
		if n > 0 {
			if err := stream.Send(&nodev1.DialResponse{Kind: &nodev1.DialResponse_Data{Data: buf[:n]}}); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) || errors.Is(err, io.ErrClosedPipe) {
			break
		}
		if err != nil {
			return connect.Errorf(connect.CodeUnavailable, l10n.T("Couldn't read from port %d: %v"), port, err)
		}
	}
	if err := stream.Send(&nodev1.DialResponse{Kind: &nodev1.DialResponse_CloseWrite{CloseWrite: &nodev1.DialClose{}}}); err != nil {
		return err
	}
	return <-toPort
}

func serveAnnotatedPreview(ctx context.Context, stream nodev1connect.PreviewServiceDialServerStream, port uint32) error {
	if err := stream.SendHeaders(); err != nil {
		return err
	}

	serverConn, relayConn := net.Pipe()
	target := &url.URL{
		Scheme: "http",
		Host:   net.JoinHostPort("127.0.0.1", strconv.Itoa(int(port))),
	}
	// DisableCompression keeps compressed non-HTML assets untouched and stops
	// http.Transport from re-adding Accept-Encoding: gzip after Rewrite deletes it.
	transport := &http.Transport{DisableCompression: true}
	defer transport.CloseIdleConnections()

	proxy := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			dest := pr.In.Header.Get("Sec-Fetch-Dest")
			if dest == "document" || dest == "iframe" || dest == "" {
				pr.Out.Header.Del("Accept-Encoding")
			}
		},
		ModifyResponse: injectAnnotateHTML,
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == annotateScriptPath {
			w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write(forwardedAnnotateJS)
			return
		}
		proxy.ServeHTTP(w, r)
	})

	ln := &singleConnListener{conn: serverConn, done: make(chan struct{})}
	srv := &http.Server{
		Handler:     handler,
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		_ = srv.Serve(ln)
	}()

	err := relayPreviewStream(ctx, stream, relayConn, port)
	ln.Close()
	<-srvDone
	return err
}

func injectAnnotateHTML(resp *http.Response) error {
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mediaType != "text/html" || resp.Header.Get("Content-Encoding") != "" {
		return nil
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return err
	}
	resp.Body = io.NopCloser(bytes.NewReader(insertAnnotateScript(body)))
	resp.ContentLength = -1
	resp.Header.Del("Content-Length")
	resp.Header.Del("Content-Security-Policy")
	return nil
}

func insertAnnotateScript(html []byte) []byte {
	loc := headTagRe.FindIndex(html)
	if loc == nil {
		return append([]byte(annotateScriptTag), html...)
	}
	out := make([]byte, 0, len(html)+len(annotateScriptTag))
	out = append(out, html[:loc[1]]...)
	out = append(out, annotateScriptTag...)
	out = append(out, html[loc[1]:]...)
	return out
}

type singleConnListener struct {
	conn      net.Conn
	done      chan struct{}
	closeOnce sync.Once
	accepted  bool
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	if !l.accepted {
		l.accepted = true
		return l.conn, nil
	}
	<-l.done
	return nil, net.ErrClosed
}

func (l *singleConnListener) Close() error {
	l.closeOnce.Do(func() { close(l.done) })
	return nil
}

func (l *singleConnListener) Addr() net.Addr { return l.conn.LocalAddr() }
