package main

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type runtimeConfig struct {
	RouteTimeout, AdminTimeout, ShutdownTimeout            time.Duration
	RouteConcurrency, AdminConcurrency, OpenFGAConcurrency int
}

// Conservative prototype defaults, not a capacity or latency guarantee.
func loadRuntimeConfig() (runtimeConfig, error) {
	c := runtimeConfig{RouteTimeout: 15 * time.Second, AdminTimeout: 60 * time.Second, ShutdownTimeout: 5 * time.Second, RouteConcurrency: 8, AdminConcurrency: 1, OpenFGAConcurrency: 8}
	for name, target := range map[string]*time.Duration{"ROUTE_TIMEOUT": &c.RouteTimeout, "ADMIN_TIMEOUT": &c.AdminTimeout, "SHUTDOWN_TIMEOUT": &c.ShutdownTimeout} {
		if raw := os.Getenv(name); raw != "" {
			value, err := time.ParseDuration(raw)
			if err != nil || value <= 0 {
				return c, fmt.Errorf("%s must be a positive duration", name)
			}
			*target = value
		}
	}
	for name, target := range map[string]*int{"ROUTE_CONCURRENCY": &c.RouteConcurrency, "ADMIN_CONCURRENCY": &c.AdminConcurrency, "OPENFGA_CONCURRENCY": &c.OpenFGAConcurrency} {
		if raw := os.Getenv(name); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil || value <= 0 {
				return c, fmt.Errorf("%s must be a positive integer", name)
			}
			*target = value
		}
	}
	return c, nil
}
