package agent

import (
	"context"
	"fmt"
	"net"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

// Dial opens an mTLS connection to the hub at hubAddr (host:port) with the
// stored CA and the current client certificate. The server name is the host
// part of hubAddr. Extra options are appended after the defaults.
func Dial(_ context.Context, hubAddr string, id *Identity, opts ...grpc.DialOption) (*grpc.ClientConn, error) {
	host, _, err := net.SplitHostPort(hubAddr)
	if err != nil {
		return nil, fmt.Errorf("parse hub address: %w", err)
	}
	conn, err := grpc.NewClient("passthrough:///"+hubAddr, append([]grpc.DialOption{
		grpc.WithTransportCredentials(credentials.NewTLS(id.TLSConfig(host))),
	}, opts...)...)
	if err != nil {
		return nil, fmt.Errorf("dial hub: %w", err)
	}
	return conn, nil
}
