// Package edge is the call service's side of the SIP edge (Kamailio): the check Kamailio makes before it lets a device
// register or call, and the message telling Kamailio to forget a device that was signed out.
package edge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"callcenter/internal/sipcred"
)

type Identity struct {
	Org       uuid.UUID
	Slug      string
	Extension uuid.UUID
	Number    string
	Person    *uuid.UUID
	Live      bool
}

// Lookup finds the device's identity without knowing its organisation (a security-definer function returns only this).
func Lookup(ctx context.Context, db *pgxpool.Pool, device uuid.UUID) (*Identity, error) {
	id := &Identity{}
	err := db.QueryRow(ctx, `select org_id, slug, extension_id, number, person_id, live from cc.device_identity($1)`, device).
		Scan(&id.Org, &id.Slug, &id.Extension, &id.Number, &id.Person, &id.Live)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return id, err
}

type Checker struct {
	DB         *pgxpool.Pool
	BaseDomain string
	Now        func() time.Time
}

// ServeHTTP answers Kamailio: GET /internal/sip/device?au=<auth user>&user=<aor user>&domain=<aor domain> (a device
// registering or calling) or ?dev=<id> (a registered contact about to be rung). 200 carries "org=…;ext=…;dev=…".
func (c *Checker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var dev uuid.UUID
	var err error
	if au := q.Get("au"); au != "" {
		dev, err = sipcred.Device(au, c.Now())
	} else {
		dev, err = uuid.Parse(q.Get("dev"))
	}
	if err != nil {
		slog.Warn("edge: device refused", "why", "credentials expired or malformed")
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	id, err := Lookup(r.Context(), c.DB, dev)
	if err != nil {
		slog.Error("edge: device lookup", "err", err)
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
		return
	}
	user, domain := q.Get("user"), q.Get("domain")
	if id == nil || !id.Live || (user != "" && user != id.Number) || (domain != "" && domain != id.Slug+"."+c.BaseDomain) {
		slog.Warn("edge: device refused", "device", dev, "known", id != nil, "user", user, "domain", domain)
		http.Error(w, "refused", http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte("org=" + id.Org.String() + ";ext=" + id.Number + ";dev=" + dev.String()))
}

// Kamailio tells the edge nodes to drop a device from their cache.
type Kamailio struct {
	URLs  []string
	Token string
	HTTP  *http.Client
}

func (k *Kamailio) Forget(ctx context.Context, device uuid.UUID) {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": "htable.delete", "params": []string{"devices", device.String()}, "id": 1})
	for _, u := range k.URLs {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
		if err == nil {
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Internal-Token", k.Token)
			var resp *http.Response
			if resp, err = k.HTTP.Do(req); err == nil {
				resp.Body.Close()
			}
		}
		cancel()
		if err != nil {
			slog.Warn("edge: forget device", "node", u, "err", err) // the cache entry still expires within a minute
		}
	}
}
