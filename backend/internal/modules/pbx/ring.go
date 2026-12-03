package pbx

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"hub/internal/httpx"
	"hub/internal/realtime"
)

var caller = regexp.MustCompile(`^\+?[0-9]{2,16}$`)

// ring is called by the call centre service (with the shared ring token) when a call rings someone's extension. The event
// reaches the person's open screens and, through the push service, wakes their phone so it can register and take the call.
func (m *Module) ring(w http.ResponseWriter, r *http.Request) error {
	tok := m.A.Cfg.PBXRingToken
	if len(tok) < 32 || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Ring-Token")), []byte(tok)) != 1 {
		return httpx.ErrForbidden
	}
	var in struct {
		Org    uuid.UUID `json:"org"`
		Person uuid.UUID `json:"person"`
		Call   uuid.UUID `json:"call"`
		From   string    `json:"from"`
	}
	if err := httpx.Decode(r, &in, 1<<10); err != nil {
		return err
	}
	if in.Org == uuid.Nil || in.Person == uuid.Nil || in.Call == uuid.Nil || (in.From != "" && !caller.MatchString(in.From)) {
		return httpx.Bad("org, person and call are ids; from is a phone number.")
	}
	var acct uuid.UUID
	err := m.A.DB.WithOrg(r.Context(), in.Org, func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `select account_id from hub.people where id = $1 and account_id is not null and status = 'active'`, in.Person).Scan(&acct)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.Err(404, "not_found", "No such person.")
	}
	if err != nil {
		return err
	}
	d, _ := json.Marshal(map[string]string{"call": in.Call.String(), "from": in.From})
	m.A.Publish(r.Context(), realtime.Event{Type: "pbx.ringing", Channel: realtime.AcctChannel(acct), Org: in.Org.String(), Data: d})
	w.WriteHeader(http.StatusAccepted)
	return nil
}
