// Command guild-cloud runs the hosted Guild service that keeps teammates' Guild apps in step
// per GitHub repo. It serves plain HTTP; in production CloudFront terminates TLS in front of it.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nickreck/guild/internal/cloud"
)

// githubAPIEnv overrides the GitHub REST API the service checks tokens with.
const githubAPIEnv = "GUILD_CLOUD_GITHUB_API"

// shutdownGrace is how long requests get to finish once the service is told to stop.
const shutdownGrace = 10 * time.Second

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stderr))
}

// run parses the flags and serves until ctx ends, returning the exit status.
func run(ctx context.Context, args []string, stderr io.Writer) int {
	fs := flag.NewFlagSet("guild-cloud", flag.ContinueOnError)
	fs.SetOutput(stderr)
	addr := fs.String("addr", ":8080", "address to listen on")
	db := fs.String("db", "guild-cloud.db", "path of the SQLite database, created when missing")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: guild-cloud [flags]\n\n"+
			"Runs the Guild cloud service, which keeps teammates' Guild apps in step per GitHub repo.\n"+
			"Set %s to check sign-ins against another GitHub API.\n\nFlags:\n", githubAPIEnv)
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "guild-cloud: unexpected argument %q\n", fs.Arg(0))
		fs.Usage()
		return 2
	}
	log := slog.New(slog.NewTextHandler(stderr, nil))
	if err := serve(ctx, *addr, cloud.Options{DB: *db, GitHubAPI: os.Getenv(githubAPIEnv)}, log); err != nil {
		log.Error("guild-cloud stopped", "err", err)
		return 1
	}
	return 0
}

// serve runs the service on addr until ctx ends, then lets requests finish for shutdownGrace.
// Feeds are told to end through their request contexts, which derive from ctx.
func serve(ctx context.Context, addr string, o cloud.Options, log *slog.Logger) error {
	srv, err := cloud.New(o)
	if err != nil {
		return err
	}
	defer srv.Close()
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	hs := &http.Server{
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second, // a feed lifts it for its own stream
		IdleTimeout:       2 * time.Minute,
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	errc := make(chan error, 1)
	go func() { errc <- hs.Serve(ln) }()
	log.Info("guild-cloud listening", "addr", ln.Addr().String(), "db", o.DB)
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), shutdownGrace)
	defer cancel()
	if err := hs.Shutdown(shutdown); err != nil {
		return err
	}
	if err := <-errc; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
