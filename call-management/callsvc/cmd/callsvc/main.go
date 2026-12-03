// Command callsvc is the call management service: the API Hub uses, the brain behind every call on the Asterisk nodes,
// and the checks the SIP edge asks for.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	"callsvc/internal/auth"
	"callsvc/internal/calls"
	"callsvc/internal/config"
	"callsvc/internal/directory"
	"callsvc/internal/edge"
	"callsvc/internal/engine"
	"callsvc/internal/engine/ari"
	"callsvc/internal/limits"
	"callsvc/internal/live"
	"callsvc/internal/ops"
	"callsvc/internal/outbound"
	"callsvc/internal/presence"
	"callsvc/internal/routing"
	"callsvc/internal/server"
	"callsvc/internal/store"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("callsvc stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	st, err := store.Open(ctx, cfg.DatabaseURL, cfg.MigrateURL)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(ctx); err != nil {
		return err
	}
	if err := st.Upkeep(ctx); err != nil {
		return err
	}
	ropt, err := redis.ParseURL(cfg.RedisURL)
	if err != nil {
		return err
	}
	rdb := redis.NewClient(ropt)
	defer rdb.Close()

	now := func() time.Time { return time.Now().UTC() }
	verifier := auth.NewVerifier(cfg.HubKey)
	hub := live.New(rdb, verifier)
	pres := &presence.Store{R: rdb, Live: hub}
	callStore := &calls.Store{St: st, Live: hub}
	lim := &limits.Limits{R: rdb, Now: now}
	kam := &edge.Kamailio{URLs: cfg.KamailioRPC, Token: cfg.InternalTk, HTTP: &http.Client{Timeout: 3 * time.Second}}
	dir := &directory.Service{St: st, Cfg: cfg, Edge: kam, Presence: pres, Now: now}
	router := &routing.Router{St: st, Presence: pres, Now: now}
	eng := &engine.Engine{Cfg: cfg, St: st, Calls: callStore, Router: router, Dir: dir, Limits: lim, R: rdb, Replica: replicaID(), Now: now}
	ariHTTP := &http.Client{Timeout: 5 * time.Second}
	for _, n := range cfg.Nodes {
		eng.AddNode(n.Name, ari.New(n.URL, n.User, n.Pass, cfg.ARIApp, ariHTTP))
	}

	d := server.Deps{
		Origins: cfg.Origins, Verifier: verifier, Dir: dir, Router: router, Calls: callStore, Control: eng, Live: hub,
		Outbound: &outbound.Service{Dir: dir, Calls: callStore, Limits: lim, Claim: cfg.CallClaimTT},
		Checker:  &edge.Checker{DB: st.App, BaseDomain: cfg.SIPBaseDomain, Now: now},
		Ops:      &ops.API{St: st}, Token: cfg.InternalTk,
		Ready: func(r *http.Request) error {
			return errors.Join(st.App.Ping(r.Context()), rdb.Ping(r.Context()).Err())
		},
	}
	go hub.Run(ctx)
	go eng.Run(ctx)
	go upkeep(ctx, st)

	public := &http.Server{Addr: cfg.HTTPAddr, Handler: server.Public(d), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	private := &http.Server{Addr: cfg.InternalAddr, Handler: server.Internal(d), ReadHeaderTimeout: 5 * time.Second}
	errs := make(chan error, 2)
	for _, s := range []*http.Server{public, private} {
		go func() {
			slog.Info("listening", "addr", s.Addr)
			if err := s.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				errs <- err
			}
		}()
	}
	select {
	case <-ctx.Done():
	case err := <-errs:
		return err
	}
	shut, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return errors.Join(public.Shutdown(shut), private.Shutdown(shut))
}

func upkeep(ctx context.Context, st *store.Store) {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := st.Upkeep(ctx); err != nil {
				slog.Error("partition upkeep", "err", err)
			}
		}
	}
}

func replicaID() string {
	h, _ := os.Hostname()
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return h + "-" + hex.EncodeToString(b)
}
