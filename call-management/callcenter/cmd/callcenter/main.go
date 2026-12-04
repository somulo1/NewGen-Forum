// Command callcenter is the call management service: the API Hub uses, the brain behind every call on the Asterisk nodes,
// and the checks the SIP edge asks for.
package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"

	"callcenter/internal/auth"
	"callcenter/internal/calls"
	"callcenter/internal/carriers"
	"callcenter/internal/config"
	"callcenter/internal/directory"
	"callcenter/internal/edge"
	"callcenter/internal/engine"
	"callcenter/internal/engine/ari"
	"callcenter/internal/ivr"
	"callcenter/internal/limits"
	"callcenter/internal/live"
	"callcenter/internal/ops"
	"callcenter/internal/outbound"
	"callcenter/internal/presence"
	"callcenter/internal/recordings"
	"callcenter/internal/ring"
	"callcenter/internal/routing"
	"callcenter/internal/server"
	"callcenter/internal/store"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	if err := run(); err != nil {
		slog.Error("callcenter stopped", "err", err)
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
	privHTTP, serverTLS, err := privateTLS(cfg)
	if err != nil {
		return err
	}
	kam := &edge.Kamailio{URLs: cfg.KamailioRPC, Token: cfg.InternalTk, HTTP: privHTTP(3 * time.Second)}
	dir := &directory.Service{St: st, Cfg: cfg, Edge: kam, Presence: pres, Now: now}
	router := &routing.Router{St: st, Presence: pres, Now: now}
	eng := &engine.Engine{Cfg: cfg, St: st, Calls: callStore, Router: router, Dir: dir, Limits: lim, R: rdb, Replica: replicaID(), Now: now,
		Ring: ring.New(cfg.HubRingURL, cfg.HubRingToken, &http.Client{Timeout: 5 * time.Second})}
	ariHTTP := privHTTP(5 * time.Second)
	for _, n := range cfg.Nodes {
		eng.AddNode(n.Name, ari.New(n.URL, n.User, n.Pass, cfg.ARIApp, ariHTTP))
	}
	if err := os.MkdirAll(cfg.RecordingsDir, 0o700); err != nil {
		return err
	}
	car := carriers.New(st, cfg.KEK, eng.Configurers)
	rec := &recordings.Service{St: st, KEK: cfg.KEK, Dir: cfg.RecordingsDir, Now: now}
	eng.Trunks, eng.Rec = car, rec
	menus := &ivr.Service{St: st, Media: &ivr.Media{Base: cfg.MediaURL, Key: mediaKey(cfg.KEK)}}
	if cfg.VoiceURL != "" {
		menus.Voice = &ivr.Voice{URL: cfg.VoiceURL, HTTP: &http.Client{Timeout: time.Minute}}
		eng.Menus, eng.VM = menus, rec
		go menus.ReadLoop(ctx)
	}

	d := server.Deps{
		Origins: cfg.Origins, Verifier: verifier, Dir: dir, Router: router, Calls: callStore, Control: eng, Live: hub,
		Outbound: &outbound.Service{Dir: dir, Calls: callStore, Limits: lim, Claim: cfg.CallClaimTT},
		Checker:  &edge.Checker{DB: st.App, BaseDomain: cfg.SIPBaseDomain, Now: now},
		Ops:      &ops.API{St: st}, Token: cfg.InternalTk, Carriers: car, Rec: rec, IVR: menus,
		Ready: func(r *http.Request) error {
			return errors.Join(st.App.Ping(r.Context()), rdb.Ping(r.Context()).Err())
		},
	}
	go hub.Run(ctx)
	go eng.Run(ctx)
	go upkeep(ctx, st)
	go rec.PurgeLoop(ctx)

	public := &http.Server{Addr: cfg.HTTPAddr, Handler: server.Public(d), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 120 * time.Second}
	private := &http.Server{Addr: cfg.InternalAddr, Handler: server.Internal(d), ReadHeaderTimeout: 5 * time.Second, TLSConfig: serverTLS}
	media := &http.Server{Addr: cfg.MediaAddr, Handler: menus.Media.Routes(menus), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 30 * time.Second}
	errs := make(chan error, 3)
	for _, s := range []*http.Server{public, private, media} {
		go func() {
			slog.Info("listening", "addr", s.Addr, "tls", s.TLSConfig != nil)
			var err error
			if s.TLSConfig != nil {
				err = s.ListenAndServeTLS("", "")
			} else {
				err = s.ListenAndServe()
			}
			if !errors.Is(err, http.ErrServerClosed) {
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
	return errors.Join(public.Shutdown(shut), private.Shutdown(shut), media.Shutdown(shut))
}

// mediaKey signs the links to spoken prompts; it is derived from the KEK, so it never needs its own secret.
func mediaKey(kek []byte) []byte {
	h := hmac.New(sha256.New, kek)
	h.Write([]byte("prompt-links"))
	return h.Sum(nil)
}

// privateTLS gives HTTP clients for Asterisk and Kamailio and the private listener's TLS: mutual TLS with the private CA
// when it is configured (always in production), plain otherwise (development).
func privateTLS(cfg *config.Config) (func(time.Duration) *http.Client, *tls.Config, error) {
	if !cfg.Private.Set() {
		return func(d time.Duration) *http.Client { return &http.Client{Timeout: d} }, nil, nil
	}
	client, err := cfg.Private.Client()
	if err != nil {
		return nil, nil, err
	}
	srv, err := cfg.Private.Server()
	if err != nil {
		return nil, nil, err
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = client
	return func(d time.Duration) *http.Client { return &http.Client{Timeout: d, Transport: tr} }, srv, nil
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
