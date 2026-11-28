package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata"

	routev1 "approvalrouter/api/route/v1"
	"approvalrouter/internal/adminhttp"
	"approvalrouter/internal/availability"
	"approvalrouter/internal/cabinet"
	"approvalrouter/internal/catalogpg"
	"approvalrouter/internal/integration"
	"approvalrouter/internal/operation"
	"approvalrouter/internal/pbac"
	"approvalrouter/internal/publication"
	"approvalrouter/internal/rebac/openfga"
	"approvalrouter/internal/review"
	"approvalrouter/internal/route"
	"approvalrouter/internal/transport/grpcroute"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"
)

func requiredEnv(name string) string {
	value := os.Getenv(name)
	if value == "" {
		log.Fatalf("%s is required", name)
	}
	return value
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	config, err := loadRuntimeConfig()
	if err != nil {
		return err
	}
	zone, err := time.LoadLocation(requiredEnv("BUSINESS_TZ"))
	if err != nil {
		return fmt.Errorf("business timezone: %w", err)
	}
	checks, err := os.ReadFile(requiredEnv("CHECK_SUITE_FILE"))
	if err != nil {
		return fmt.Errorf("read route checks: %w", err)
	}
	suite, err := review.ParseSuite(checks)
	if err != nil {
		return err
	}
	pool, err := pgxpool.New(ctx, requiredEnv("CATALOG_DSN"))
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("catalog database: %w", err)
	}
	catalogStore := catalogpg.New(pool)
	if err := catalogStore.Migrate(ctx); err != nil {
		return err
	}
	availabilityStore := availability.NewPGStore(pool)
	if err := availabilityStore.Migrate(ctx); err != nil {
		return err
	}
	evaluator, err := pbac.NewEvaluator(ctx)
	if err != nil {
		return err
	}
	routeLimit := operation.NewLimit(config.RouteConcurrency)
	adminLimit := operation.NewLimit(config.AdminConcurrency)
	adminReadLimit := operation.NewLimit(8)
	fgaLimit := operation.NewLimit(config.OpenFGAConcurrency)
	readinessLimit := operation.NewLimit(1)
	lifecycle := &operation.Lifecycle{}
	metrics := operation.NewMetrics(pool, map[string]*operation.Limit{"grpc_route": routeLimit, "admin": adminLimit, "admin_read": adminReadLimit, "openfga": fgaLimit, "readiness": readinessLimit})
	fga := openfga.Client{BaseURL: requiredEnv("OPENFGA_URL"), HTTP: &http.Client{Timeout: 5 * time.Second}, Limit: fgaLimit, Metrics: metrics}
	relations := openfga.NewVersionedRelations(fga)
	graphs := openfga.NewGraphCache()
	calculator := route.Calculator{PBAC: evaluator, Relations: relations, Graphs: graphs}
	warmVersion := func(ctx context.Context, version catalogpg.Version) error {
		pinned, err := graphs.Pin(ctx, version)
		if err != nil {
			return err
		}
		if err := evaluator.WarmGraph(ctx, pinned.Catalog()); err != nil {
			return err
		}
		report, err := relations.Warm(ctx, pinned)
		log.Printf("version %s warm: queries=%d check_budget=%d truncated=%t error=%v", version.ID, report.Queries, report.CandidateChecks, report.Truncated, err)
		return err
	}
	routeService := route.Service{Catalog: catalogStore, Availability: availabilityStore, Calculator: calculator, BusinessZone: zone}
	preparation := publication.Service{Catalog: catalogStore, OpenFGA: fga, Projector: publication.GraphProjector}
	reviews := review.Service{WarmVersion: warmVersion, Catalog: catalogStore, Availability: availabilityStore, Calculator: calculator,
		OpenFGA: fga, Suite: suite, BusinessZone: zone}
	accounts, err := cabinet.LoadAccounts(os.Getenv("ADMIN_ACCOUNTS_FILE"))
	if err != nil {
		return fmt.Errorf("load cabinet accounts: %w", err)
	}
	access, err := adminhttp.NewAccess(accounts)
	if err != nil {
		return err
	}
	if len(accounts) == 0 {
		log.Print("cabinet locked: configure ADMIN_ACCOUNTS_FILE to sign in")
	}
	admin := adminhttp.Server{Catalog: catalogStore, Availability: availabilityStore, Preparation: preparation, Review: reviews, Access: access}
	integrationConfig, err := integration.LoadConfig(os.Getenv("INTEGRATION_SOURCES_FILE"))
	if err != nil {
		return fmt.Errorf("load integration sources: %w", err)
	}
	integrationService := &integration.Service{Config: integrationConfig, Store: integration.Store{Pool: pool, Catalog: catalogStore}, Preparation: preparation, Review: reviews, Wake: make(chan struct{}, 1)}
	admin.Metrics = metrics.Handler()
	admin.Ready = func(ctx context.Context) error {
		if err := lifecycle.Check(); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		release, err := readinessLimit.TryAcquire(ctx)
		if err != nil {
			return err
		}
		defer release()
		projection, err := catalogStore.ActiveProjection(ctx)
		if err != nil {
			return err
		}
		if err := fga.Ready(ctx, projection); err != nil {
			return err
		}
		return lifecycle.Check()
	}
	grpcAddress := os.Getenv("GRPC_ADDR")
	if grpcAddress == "" {
		grpcAddress = ":50051"
	}
	adminAddress := os.Getenv("ADMIN_ADDR")
	if adminAddress == "" {
		adminAddress = ":8081"
	}
	grpcListener, err := net.Listen("tcp", grpcAddress)
	if err != nil {
		return err
	}
	control := grpcroute.Control{Timeout: config.RouteTimeout, Limit: routeLimit, Lifecycle: lifecycle, Metrics: metrics}
	grpcServer := grpc.NewServer(grpc.UnaryInterceptor(control.Interceptor))
	routev1.RegisterRouteServiceServer(grpcServer, grpcroute.Server{Calculator: routeService})
	adminControl := adminhttp.Control{Timeout: config.AdminTimeout, Limit: adminLimit, ReadLimit: adminReadLimit, Lifecycle: lifecycle, Metrics: metrics}
	httpMux := http.NewServeMux()
	if len(integrationConfig.Sources) > 0 {
		httpMux.Handle("/api/v1/", integration.HTTP{Service: integrationService}.Handler())
	}
	httpMux.Handle("/", admin.Handler())
	adminServer := &http.Server{Addr: adminAddress, Handler: adminControl.Wrap(httpMux), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, IdleTimeout: 60 * time.Second}
	workerCtx, cancelWorker := context.WithCancel(ctx)
	workerDone := make(chan struct{})
	if len(integrationConfig.Sources) > 0 {
		go func() { defer close(workerDone); integrationService.Run(workerCtx) }()
		log.Printf("integration HTTP enabled: sources=%d, catalog_only=%t", len(integrationConfig.Sources), integrationConfig.CatalogOnly)
	} else {
		close(workerDone)
	}
	defer func() { cancelWorker(); <-workerDone }()
	serverErrors := make(chan error, 2)
	go func() { serverErrors <- grpcServer.Serve(grpcListener) }()
	go func() { serverErrors <- adminServer.ListenAndServe() }()
	log.Printf("route gRPC listening on %s; local admin HTTP on %s", grpcAddress, adminAddress)
	select {
	case serveErr := <-serverErrors:
		if serveErr != nil && serveErr != http.ErrServerClosed && serveErr != grpc.ErrServerStopped {
			err = serveErr
		}
	case <-ctx.Done():
	}
	lifecycle.Stop()
	cancelWorker()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), config.ShutdownTimeout)
	defer cancel()
	return errors.Join(err, shutdown(shutdownCtx, grpcServer, adminServer))
}
