package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	routev1 "approvalrouter/api/route/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"
)

type drainingRoute struct {
	routev1.UnimplementedRouteServiceServer
	entered chan struct{}
	exited  chan struct{}
}

func (s drainingRoute) CalculateRoute(ctx context.Context, _ *routev1.AccessRequest) (*routev1.RouteCalculation, error) {
	close(s.entered)
	<-ctx.Done()
	close(s.exited)
	return nil, ctx.Err()
}

func TestShutdownForceStopsBothTransportsWithinBudget(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	rpc := grpc.NewServer()
	route := drainingRoute{entered: make(chan struct{}), exited: make(chan struct{})}
	routev1.RegisterRouteServiceServer(rpc, route)
	go rpc.Serve(listener)
	defer rpc.Stop()
	conn, err := grpc.NewClient("passthrough:///buffer", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	go routev1.NewRouteServiceClient(conn).CalculateRoute(context.Background(), &routev1.AccessRequest{})
	<-route.entered
	httpEntered := make(chan struct{})
	httpExited := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(httpEntered)
		<-r.Context().Done()
		close(httpExited)
	}))
	defer s.Close()
	go func() {
		response, err := http.Get(s.URL)
		if err == nil {
			response.Body.Close()
		}
	}()
	<-httpEntered
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel()
	started := time.Now()
	shutdown(ctx, rpc, s.Config)
	if time.Since(started) > time.Second {
		t.Fatal("shutdown exceeded drain budget")
	}
	for _, exited := range []chan struct{}{route.exited, httpExited} {
		select {
		case <-exited:
		case <-time.After(time.Second):
			t.Fatal("request continued after forced stop")
		}
	}
}

func TestInvalidRuntimeConfigurationFailsAtStartup(t *testing.T) {
	for name, value := range map[string]string{"ROUTE_TIMEOUT": "0s", "ADMIN_CONCURRENCY": "0", "OPENFGA_CONCURRENCY": "bad", "SHUTDOWN_TIMEOUT": "-1s"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(name, value)
			if _, err := loadRuntimeConfig(); err == nil {
				t.Fatal("invalid limit accepted")
			}
		})
	}
}
