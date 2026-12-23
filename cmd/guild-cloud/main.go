// Command guild-cloud runs the hosted Guild service that keeps teammates' Guild apps in step
// per GitHub repo. It serves plain HTTP; in production CloudFront terminates TLS in front of it.
package main

import (
	"cmp"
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
	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/config"
)

// githubAPIEnv overrides the GitHub REST API the service checks tokens with.
const githubAPIEnv = "GUILD_CLOUD_GITHUB_API"

// githubURLEnv overrides where the admin sign-in relays GitHub's OAuth device flow.
const githubURLEnv = "GUILD_CLOUD_GITHUB_URL"

// The settings of Apple push notifications. Push is off until the key, its id and the Apple team's
// id are set. The key is the .p8 file's contents, or the path of the file when apnsKeyFileEnv is
// set, which wins. The topic is the iPhone app's bundle id.
const (
	apnsKeyEnv     = "GUILD_CLOUD_APNS_KEY"
	apnsKeyFileEnv = "GUILD_CLOUD_APNS_KEY_FILE"
	apnsKeyIDEnv   = "GUILD_CLOUD_APNS_KEY_ID"
	apnsTeamIDEnv  = "GUILD_CLOUD_APNS_TEAM_ID"
	apnsTopicEnv   = "GUILD_CLOUD_APNS_TOPIC"
	defaultTopic   = "dev.guild.mobile"
)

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
	clientID := fs.String("github-client-id", config.DefaultCloudGitHubClientID,
		"client id of the GitHub OAuth app the admin dashboard signs in with")
	adminRepo := cloud.DefaultAdminRepo
	fs.Func("admin-repo", "GitHub repo `owner/repo` whose admins may read the usage statistics (default "+
		cloud.DefaultAdminRepo+")", func(v string) (err error) {
		adminRepo, err = wire.ParseSlug(v)
		return err
	})
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: guild-cloud [flags]\n\n"+
			"Runs the Guild cloud service, which keeps teammates' Guild apps in step per GitHub repo.\n"+
			"Set %s to check sign-ins against another GitHub API, and\n"+
			"%s to relay the admin sign-in to another GitHub.\n"+
			"Set %s (or %s), %s and %s to send push notifications (%s defaults to %s).\n\nFlags:\n",
			githubAPIEnv, githubURLEnv, apnsKeyEnv, apnsKeyFileEnv, apnsKeyIDEnv, apnsTeamIDEnv, apnsTopicEnv, defaultTopic)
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
	o := cloud.Options{DB: *db, GitHubAPI: os.Getenv(githubAPIEnv), GitHubURL: os.Getenv(githubURLEnv),
		GitHubClientID: *clientID, AdminRepo: adminRepo, Pusher: apnsPusher(os.Getenv, log)}
	if err := serve(ctx, *addr, o, log); err != nil {
		log.Error("guild-cloud stopped", "err", err)
		return 1
	}
	return 0
}

// apnsPusher returns the APNs pusher the environment configures, or nil, which turns push off,
// when it lacks a setting or its key is not usable. It logs which, once, and never the key.
func apnsPusher(getenv func(string) string, log *slog.Logger) cloud.Pusher {
	key, keyID, teamID := getenv(apnsKeyEnv), getenv(apnsKeyIDEnv), getenv(apnsTeamIDEnv)
	if path := getenv(apnsKeyFileEnv); path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			log.Error("push notifications are off: the APNs key file is not readable", "err", err)
			return nil
		}
		key = string(data)
	}
	if key == "" || keyID == "" || teamID == "" {
		log.Info("push notifications are off: the APNs key, " + apnsKeyIDEnv + " and " + apnsTeamIDEnv + " are not all set")
		return nil
	}
	topic := cmp.Or(getenv(apnsTopicEnv), defaultTopic)
	p, err := cloud.NewAPNs(cloud.APNsConfig{Key: []byte(key), KeyID: keyID, TeamID: teamID, Topic: topic})
	if err != nil {
		log.Error("push notifications are off: the APNs key is not usable", "err", err)
		return nil
	}
	log.Info("push notifications are on", "topic", topic)
	return p
}

// serve runs the service on addr until ctx ends, then ends the feeds and lets the other
// requests finish for shutdownGrace.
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
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	hs.RegisterOnShutdown(srv.EndFeeds)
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
