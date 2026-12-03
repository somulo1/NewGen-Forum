// Package carriers lets an organisation bring its own carrier: SIP trunks it signs up for itself, and the numbers it holds
// there. Trunk passwords are sealed with the service key and only ever leave it toward Asterisk; a carrier must be on the
// public internet, so a trunk can never be pointed at the private network.
package carriers

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/audit"
	"callcenter/internal/auth"
	"callcenter/internal/engine/ari"
	"callcenter/internal/httpx"
	"callcenter/internal/seal"
	"callcenter/internal/store"
)

const maxTrunks = 10

var (
	hostRe = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	userRe = regexp.MustCompile(`^[A-Za-z0-9._+-]{1,128}$`)
	cgnat  = netip.MustParsePrefix("100.64.0.0/10")
)

type Service struct {
	St      *store.Store
	KEK     []byte
	Nodes   func() []ari.Configurer
	Resolve func(ctx context.Context, host string) ([]netip.Addr, error)
}

func New(st *store.Store, kek []byte, nodes func() []ari.Configurer) *Service {
	return &Service{St: st, KEK: kek, Nodes: nodes, Resolve: func(ctx context.Context, host string) ([]netip.Addr, error) {
		return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}}
}

type Trunk struct {
	ID         uuid.UUID      `json:"id"`
	Name       string         `json:"name"`
	Host       string         `json:"host"`
	Port       int            `json:"port"`
	Transport  string         `json:"transport"`
	Username   string         `json:"username"`
	Password   string         `json:"password,omitempty"` // write only
	HasSecret  bool           `json:"has_password"`
	Register   bool           `json:"register"`
	IPs        []string       `json:"inbound_ips"` // the carrier's addresses (single or CIDR)
	InboundIPs []netip.Prefix `json:"-"`
	Priority   int            `json:"priority"`
	Active     bool           `json:"active"`
	Endpoint   string         `json:"endpoint"`
	Contact    string         `json:"-"`
	secret     []byte
}

const trunkCols = `id, name, host, port, transport, coalesce(username, ''), secret_enc, register, coalesce(contact, ''), inbound_ips,
	priority, active, endpoint`

func scanTrunk(r pgx.CollectableRow) (Trunk, error) {
	var t Trunk
	err := r.Scan(&t.ID, &t.Name, &t.Host, &t.Port, &t.Transport, &t.Username, &t.secret, &t.Register, &t.Contact, &t.InboundIPs,
		&t.Priority, &t.Active, &t.Endpoint)
	t.HasSecret = len(t.secret) > 0
	t.IPs = make([]string, len(t.InboundIPs))
	for i, p := range t.InboundIPs {
		t.IPs[i] = p.String()
	}
	return t, err
}

func (s *Service) Routes(r chi.Router) {
	r.Get("/trunks", httpx.Wrap(s.listTrunks))
	r.Post("/trunks", httpx.Wrap(s.saveTrunk))
	r.Put("/trunks/{id}", httpx.Wrap(s.saveTrunk))
	r.Delete("/trunks/{id}", httpx.Wrap(s.deleteTrunk))
	r.Get("/numbers", httpx.Wrap(s.listNumbers))
	r.Post("/numbers", httpx.Wrap(s.claimNumber))
	r.Post("/numbers/{id}/verify", httpx.Wrap(s.verifyNumber))
	r.Delete("/numbers/{id}", httpx.Wrap(s.releaseNumber))
}

func secretContext(t *Trunk) string { return "trunk-password:" + t.ID.String() }

func (s *Service) password(t *Trunk) (string, error) {
	if len(t.secret) == 0 {
		return "", nil
	}
	b, err := seal.Open(s.KEK, t.secret, secretContext(t))
	return string(b), err
}

// public says an address is on the public internet (not private, loopback, link-local, shared or multicast space).
func public(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsGlobalUnicast() && !a.IsPrivate() && !cgnat.Contains(a)
}

func (s *Service) validate(ctx context.Context, t *Trunk) error {
	t.Name, t.Host = strings.TrimSpace(t.Name), strings.ToLower(strings.TrimSpace(t.Host))
	switch {
	case t.Name == "" || len(t.Name) > 60:
		return httpx.Bad("A trunk needs a name of up to 60 characters.")
	case transports[t.Transport] == "":
		return httpx.Bad("Transport is tls, tcp or udp.")
	case t.Port < 1 || t.Port > 65535:
		return httpx.Bad("The port is 1 to 65535.")
	case t.Username != "" && !userRe.MatchString(t.Username), len(t.Password) > 128:
		return httpx.Bad("The user name is up to 128 letters, digits and . _ + -; the password up to 128 characters.")
	case t.Register && t.Username == "":
		return httpx.Bad("A trunk that registers needs a user name and password.")
	case !t.Register && len(t.IPs) == 0:
		return httpx.Bad("Give the carrier's addresses that send your calls, or let the trunk register.")
	case len(t.IPs) > 10 || t.Priority < 0 || t.Priority > 1000:
		return httpx.Bad("Up to 10 carrier addresses; priority is 0 to 1000.")
	}
	t.InboundIPs = t.InboundIPs[:0]
	for _, v := range t.IPs {
		p, err := netip.ParsePrefix(v)
		if a, aerr := netip.ParseAddr(v); aerr == nil {
			p, err = a.Prefix(a.BitLen())
		}
		if err != nil || !public(p.Addr()) || p.Bits() < map[bool]int{true: 24, false: 48}[p.Addr().Is4()] {
			return httpx.Bad("Carrier addresses must be public, and no wider than a /24 (IPv4) or /48 (IPv6).")
		}
		t.InboundIPs = append(t.InboundIPs, p.Masked())
	}
	var addrs []netip.Addr
	if a, err := netip.ParseAddr(t.Host); err == nil {
		addrs = []netip.Addr{a}
	} else if hostRe.MatchString(t.Host) {
		addrs, _ = s.Resolve(ctx, t.Host)
	}
	if len(addrs) == 0 {
		return httpx.Bad("The carrier's host name does not resolve.")
	}
	for _, a := range addrs {
		if !public(a) {
			return httpx.Bad("The carrier must be on the public internet.")
		}
	}
	return nil
}

func (s *Service) listTrunks(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	return s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `select `+trunkCols+` from cc.trunks where org_id = $1 order by priority, name`, p.Org)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, scanTrunk)
		if err == nil {
			httpx.JSON(w, 200, map[string]any{"trunks": list})
		}
		return err
	})
}

func (s *Service) saveTrunk(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	t := Trunk{Transport: "tls", Port: 5061, Priority: 10, Active: true}
	if err := httpx.Decode(r, &t, 8<<10); err != nil {
		return err
	}
	if err := s.validate(r.Context(), &t); err != nil {
		return err
	}
	editing := chi.URLParam(r, "id") != ""
	if editing {
		id, err := uuid.Parse(chi.URLParam(r, "id"))
		if err != nil {
			return httpx.NotFound("Trunk")
		}
		t.ID = id
	} else {
		t.ID = uuid.Must(uuid.NewV7())
		t.Contact = token()
	}
	t.Endpoint = "org-" + strings.ReplaceAll(t.ID.String(), "-", "")
	password := t.Password
	t.Password = ""
	err := s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		var taken bool
		if err := tx.QueryRow(r.Context(), `select cc.ips_taken($1, $2)`, p.Org, t.InboundIPs).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return httpx.Err(409, "addresses_taken", "Another organisation's trunk already uses those carrier addresses. Let this trunk register instead.")
		}
		if editing {
			if err := tx.QueryRow(r.Context(), `select secret_enc, coalesce(contact, '') from cc.trunks where id = $1 and org_id = $2`, t.ID, p.Org).
				Scan(&t.secret, &t.Contact); errors.Is(err, pgx.ErrNoRows) {
				return httpx.NotFound("Trunk")
			} else if err != nil {
				return err
			}
		} else {
			var n int
			if err := tx.QueryRow(r.Context(), `select count(*) from cc.trunks where org_id = $1`, p.Org).Scan(&n); err != nil {
				return err
			}
			if n >= maxTrunks {
				return httpx.Err(409, "too_many_trunks", "An organisation has up to 10 trunks.")
			}
		}
		if password != "" {
			var err error
			if t.secret, err = seal.Seal(s.KEK, []byte(password), secretContext(&t)); err != nil {
				return err
			}
		} else if t.Register && len(t.secret) == 0 {
			return httpx.Bad("A trunk that registers needs a password.")
		}
		t.HasSecret = len(t.secret) > 0
		_, err := tx.Exec(r.Context(), `insert into cc.trunks (id, org_id, name, endpoint, host, port, transport, username, secret_enc,
			register, contact, inbound_ips, priority, active) values ($1, $2, $3, $4, $5, $6, $7, nullif($8, ''), $9, $10, $11, $12, $13, $14)
			on conflict (id) do update set name = excluded.name, host = excluded.host, port = excluded.port, transport = excluded.transport,
			  username = excluded.username, secret_enc = excluded.secret_enc, register = excluded.register, inbound_ips = excluded.inbound_ips,
			  priority = excluded.priority, active = excluded.active`,
			t.ID, p.Org, t.Name, t.Endpoint, t.Host, t.Port, t.Transport, t.Username, t.secret, t.Register, t.Contact, t.InboundIPs, t.Priority, t.Active)
		if err != nil {
			return store.Taken(err, "Another trunk already has that name.")
		}
		return audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "trunk.save", Target: t.ID.String(),
			Details: map[string]any{"name": t.Name, "host": t.Host, "transport": t.Transport, "register": t.Register, "active": t.Active, "password_changed": password != ""}})
	})
	if err != nil {
		return err
	}
	pw := password
	if pw == "" {
		if pw, err = s.password(&t); err != nil {
			return err
		}
	}
	s.apply(r.Context(), &t, pw, false)
	httpx.JSON(w, 200, t)
	return nil
}

func (s *Service) deleteTrunk(w http.ResponseWriter, r *http.Request) error {
	p := auth.From(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		return httpx.NotFound("Trunk")
	}
	var t Trunk
	err = s.St.WithOrg(r.Context(), p.Org, func(tx pgx.Tx) error {
		var used bool
		if err := tx.QueryRow(r.Context(), `select exists (select 1 from cc.dids where trunk_id = $1)`, id).Scan(&used); err != nil {
			return err
		}
		if used {
			return httpx.Err(409, "in_use", "Numbers still use this trunk. Release them first.")
		}
		if err := tx.QueryRow(r.Context(), `delete from cc.trunks where id = $1 and org_id = $2 returning endpoint`, id, p.Org).Scan(&t.Endpoint); errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("Trunk")
		} else if err != nil {
			return err
		}
		return audit.Write(r.Context(), tx, audit.Entry{Org: p.Org, Actor: audit.Person(p.Person), Action: "trunk.delete", Target: id.String()})
	})
	if err != nil {
		return err
	}
	s.apply(r.Context(), &t, "", true)
	w.WriteHeader(204)
	return nil
}

// token is the secret contact a registering trunk gives its carrier: calls for it can only come from that registration.
func token() string {
	b := make([]byte, 12)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
