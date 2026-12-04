// Package server assembles the two HTTP listeners: the public API (Hub and devices) and the private one (Kamailio,
// operators, metrics), which must only be reachable on the private network.
package server

import (
	"crypto/subtle"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"callcenter/internal/auth"
	"callcenter/internal/calls"
	"callcenter/internal/carriers"
	"callcenter/internal/directory"
	"callcenter/internal/edge"
	"callcenter/internal/httpx"
	"callcenter/internal/ivr"
	"callcenter/internal/live"
	"callcenter/internal/ops"
	"callcenter/internal/outbound"
	"callcenter/internal/recordings"
	"callcenter/internal/routing"
)

type Deps struct {
	Origins  []string
	Verifier *auth.Verifier
	Dir      *directory.Service
	Router   *routing.Router
	Outbound *outbound.Service
	Calls    *calls.Store
	Control  calls.Controller
	Live     *live.Hub
	Checker  *edge.Checker
	Ops      *ops.API
	Carriers *carriers.Service
	Rec      *recordings.Service
	IVR      *ivr.Service
	Token    string
	Ready    func(r *http.Request) error
}

func Public(d Deps) http.Handler {
	r := chi.NewRouter()
	r.Use(httpx.Middleware(d.Origins), bodyLimit(64<<10))
	r.Get("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	r.Get("/readyz", httpx.Wrap(func(w http.ResponseWriter, r *http.Request) error {
		if err := d.Ready(r); err != nil {
			return httpx.Err(503, "not_ready", "Not ready.")
		}
		w.WriteHeader(204)
		return nil
	}))
	r.Get("/v1/live", d.Live.Handler(d.Origins))
	r.With(d.Verifier.Require(auth.Use)).Route("/v1/me", d.Dir.MeRoutes)
	r.With(d.Verifier.Require(auth.Use)).Route("/v1/calls", func(r chi.Router) {
		r.Post("/", httpx.Wrap(d.Outbound.Handle))
		d.Calls.Routes(r, d.Control)
	})
	r.With(d.Verifier.Require(auth.Admin)).Route("/v1/admin", func(r chi.Router) {
		d.Dir.AdminRoutes(r)
		d.Carriers.Routes(r)
	})
	r.With(d.Verifier.Require(auth.Recordings)).Route("/v1/recordings", d.Rec.Routes)
	r.With(d.Verifier.Require(auth.Routing)).Route("/v1/routing", func(r chi.Router) {
		d.Router.AdminRoutes(r)
		d.IVR.AdminRoutes(r)
	})
	r.With(d.Verifier.Require(auth.Use)).Route("/v1/voicemail", d.Rec.VoicemailRoutes)
	r.With(d.Verifier.Require(auth.Use)).Route("/v1/callbacks", d.IVR.CallbackRoutes)
	return r
}

func Internal(d Deps) http.Handler {
	r := chi.NewRouter()
	r.Use(httpx.Middleware(nil), bodyLimit(64<<10), internalToken(d.Token))
	r.Handle("/internal/sip/device", d.Checker)
	r.Route("/internal/ops", d.Ops.Routes)
	r.Handle("/metrics", promhttp.Handler())
	return r
}

func internalToken(token string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Internal-Token")), []byte(token)) != 1 {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func bodyLimit(n int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, n)
			next.ServeHTTP(w, r)
		})
	}
}
