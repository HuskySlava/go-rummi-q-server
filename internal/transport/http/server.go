package transport

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"time"
)

// newServer returns a server that slow or greedy clients can't tie up. The
// timeouts don't cut the WebSockets: net/http clears them when a connection is
// hijacked, and from then on every read and write has a deadline of its own.
func newServer(handler http.Handler, logger *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second, // from the end of the headers, so it includes reading the body
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}
}

// Serve serves the API on ln until ctx ends. Then it accepts nothing new, tells
// all WebSockets that it goes away, and waits for what is still running, but not
// longer than grace. It returns an error only if serving failed before that.
func Serve(ctx context.Context, ln net.Listener, grace time.Duration, deps Deps) error {
	router := NewRouter(deps)
	srv := newServer(router, deps.Logger)
	srv.RegisterOnShutdown(router.sockets.closeAll)

	served := make(chan error, 1)
	go func() { served <- srv.Serve(ln) }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}

	deps.Logger.Info("Shutting down")
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), grace)
	defer cancel()
	// Shutdown first: a request that it waits for may still become a socket.
	err := srv.Shutdown(ctx)
	if socketsErr := router.sockets.wait(ctx); err == nil {
		err = socketsErr
	}
	if err != nil {
		deps.Logger.Warn("Shutdown took too long, closing what is left", "error", err)
		_ = srv.Close() // there is nobody left to tell
	}
	return nil
}
