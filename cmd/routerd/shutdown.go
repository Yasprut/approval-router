package main

import (
	"context"
	"errors"
	"net/http"

	"google.golang.org/grpc"
)

// Both transports drain concurrently under one budget. GracefulStop has no
// context argument, so Stop is its explicit fallback when that budget expires.
func shutdown(ctx context.Context, rpc *grpc.Server, httpServer *http.Server) error {
	rpcDone := make(chan struct{})
	go func() { rpc.GracefulStop(); close(rpcDone) }()
	httpDone := make(chan error, 1)
	go func() { httpDone <- httpServer.Shutdown(ctx) }()
	select {
	case <-rpcDone:
	case <-ctx.Done():
		rpc.Stop()
		<-rpcDone
	}
	err := <-httpDone
	if err != nil {
		err = errors.Join(err, httpServer.Close())
	}
	return err
}
