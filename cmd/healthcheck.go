package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go-rummi-q-server/internal/config"
)

const healthTimeout = 2 * time.Second

// checkHealth asks the server that runs with cfg if it is up. The container
// image has no shell and no curl, so the binary checks itself.
func checkHealth(ctx context.Context, cfg config.HTTPConfig) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL(cfg), nil)
	if err != nil {
		return fmt.Errorf("health check: %w", err)
	}
	client := &http.Client{
		Timeout: healthTimeout,
		// Not the default transport: HTTP_PROXY must not redirect the check.
		Transport: &http.Transport{DisableKeepAlives: true},
		// A redirect is not a healthy answer, so don't follow it.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("health check: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("health check: got status %d, want %d", resp.StatusCode, http.StatusOK)
	}
	return nil
}

// healthURL returns the address of the health endpoint, as seen from the same
// machine.
func healthURL(cfg config.HTTPConfig) string {
	// The listen host of an IPv6 address has brackets, and JoinHostPort adds
	// its own.
	host := strings.Trim(cfg.ListenHost, "[]")
	switch host {
	case "", "0.0.0.0", "::":
		// These mean "all interfaces" and are no address to connect to.
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(cfg.ListenPort)) + "/api/health"
}
