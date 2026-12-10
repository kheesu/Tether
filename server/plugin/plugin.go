// Package plugin is for the services of Tether plugins: processes the node
// starts while a plugin is enabled (see "service" in plugin.json). Connect
// returns a client of the node API (tether.node.v1) limited to the
// procedures the plugin declared in "permissions".
//
//	client, err := plugin.Connect()
//	sessions := nodev1connect.NewSessionServiceClient(client)
package plugin

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"os"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"golang.org/x/net/http2"
)

// Environment a plugin service starts with, beside its settings' variables.
const (
	// SocketEnv is the socket of the node API for plugins.
	SocketEnv = "TETHER_PLUGIN_SOCKET"
	// TokenEnv authenticates the service on that socket, sent in the
	// TokenHeader header of every request.
	TokenEnv = "TETHER_PLUGIN_TOKEN"
	// IDEnv is the plugin's id.
	IDEnv = "TETHER_PLUGIN_ID"
	// DataEnv is a directory the plugin keeps its state in; also the
	// service's working directory.
	DataEnv = "TETHER_PLUGIN_DATA"

	TokenHeader = "X-Tether-Plugin-Token"
)

// ID is the plugin's id, DataDir the directory it keeps its state in, both
// as the node gave them.
func ID() string      { return os.Getenv(IDEnv) }
func DataDir() string { return os.Getenv(DataEnv) }

// Connect returns a client of the node API on the socket the node gave the
// service. It fails outside a plugin service.
func Connect() (*connect.Client, error) {
	sock, token := os.Getenv(SocketEnv), os.Getenv(TokenEnv)
	if sock == "" || token == "" {
		return nil, errors.New(SocketEnv + " and " + TokenEnv + " aren't set: run this as a plugin service of tether-node")
	}
	rt := &http2.Transport{
		AllowHTTP: true,
		DialTLSContext: func(ctx context.Context, _, _ string, _ *tls.Config) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		},
	}
	hc := &http.Client{Transport: tokenTransport{rt: rt, token: token}}
	return connect.NewClient(connecthttp.NewTransport(hc, "http://node")), nil
}

type tokenTransport struct {
	rt    http.RoundTripper
	token string
}

func (t tokenTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set(TokenHeader, t.token)
	return t.rt.RoundTrip(r)
}
