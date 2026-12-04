package ivr

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The organisation's standard prompts, as seeded; each can be reworded in Routing and is read again by the voice.
const (
	Greeting       = "greeting"
	Closed         = "closed"
	Invalid        = "invalid"
	NoChoice       = "no_choice"
	Goodbye        = "goodbye"
	PositionBefore = "position_before"
	PositionAfter  = "position_after"
	CallbackOffer  = "callback_offer"
	CallbackSaved  = "callback_saved"
	VoicemailAsk   = "voicemail"
	VoicemailSaved = "voicemail_saved"
)

var Standard = map[string]string{
	Greeting:       "Hello, and thank you for calling our customer care. Your call is important to us, and we are glad you reached out.",
	Closed:         "Thank you for calling. We are closed right now.",
	Invalid:        "Sorry, that is not one of the options.",
	NoChoice:       "We did not get a choice. Thank you for calling. Goodbye.",
	Goodbye:        "Thank you for calling. Goodbye.",
	PositionBefore: "You are caller number",
	PositionAfter:  "in the queue. Thank you for waiting.",
	CallbackOffer:  "To keep your place and have us call you back, press 1 at any time.",
	CallbackSaved:  "Thank you. We will call you back on this number shortly. Goodbye.",
	VoicemailAsk:   "Sorry, no one is available to take your call right now. Please leave your message after the tone, and press hash when you are done.",
	VoicemailSaved: "Your message has been saved. Goodbye.",
}

// Voice turns text into 8 kHz telephone audio (the voice service, deploy/voice).
type Voice struct {
	URL  string
	HTTP *http.Client
}

func (v *Voice) Speak(ctx context.Context, text string) ([]byte, error) {
	body, _ := json.Marshal(map[string]string{"text": text})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, v.URL+"/speak", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := v.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("voice: status %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

// putPrompt saves a prompt's text; its audio is cleared until the voice reads it again.
func putPrompt(ctx context.Context, tx pgx.Tx, org uuid.UUID, name, body string) error {
	_, err := tx.Exec(ctx, `insert into cc.prompts (org_id, name, body) values ($1, $2, $3)
		on conflict (org_id, name) do update set body = excluded.body, wav = case when cc.prompts.body = excluded.body
		then cc.prompts.wav end, updated_at = case when cc.prompts.body = excluded.body then cc.prompts.updated_at else now() end`,
		org, name, body)
	return err
}

// Voice reads every prompt of the organisation that has no audio yet (all organisations when org is nil).
func (s *Service) Read(ctx context.Context, org *uuid.UUID) error {
	if s.Voice == nil {
		return nil
	}
	rows, err := s.St.Owner.Query(ctx, `select id, body from cc.prompts where wav is null and ($1::uuid is null or org_id = $1) limit 200`, org)
	if err != nil {
		return err
	}
	type todo struct {
		ID   uuid.UUID
		Body string
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[todo])
	if err != nil {
		return err
	}
	for _, t := range list {
		wav, err := s.Voice.Speak(ctx, t.Body)
		if err != nil {
			return err
		}
		if _, err := s.St.Owner.Exec(ctx, `update cc.prompts set wav = $2, updated_at = now() where id = $1 and body = $3`, t.ID, wav, t.Body); err != nil {
			return err
		}
	}
	return nil
}

// ReadLoop seeds organisations that have no menus yet and gives the voice whatever is still unread, every minute (the
// voice service may start after us).
func (s *Service) ReadLoop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if err := s.SeedAll(ctx); err != nil {
			slog.Warn("ivr: standard menus not seeded", "err", err)
		}
		if err := s.Read(ctx, nil); err != nil {
			slog.Warn("ivr: prompts not read yet", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Media signs links to prompt audio for Asterisk to fetch (it cannot send credentials); the signature covers the prompt and
// its version, so a reworded prompt gets a new link and the node's cache never plays old words.
type Media struct {
	Base string
	Key  []byte
}

func (m *Media) sign(id uuid.UUID, ver int64) string {
	h := hmac.New(sha256.New, m.Key)
	fmt.Fprintf(h, "%s:%d", id, ver)
	return hex.EncodeToString(h.Sum(nil))
}

func (m *Media) link(id uuid.UUID, ver int64) string {
	return "sound:" + m.Base + "/media/" + id.String() + ".wav?" + url.Values{"v": {strconv.FormatInt(ver, 10)}, "s": {m.sign(id, ver)}}.Encode()
}

// Sounds returns the media list (comma separated) for the named prompts that the voice has read; extra entries that are
// already media (number:7) pass through.
func (s *Service) Sounds(ctx context.Context, org uuid.UUID, names ...string) string {
	var out []string
	err := s.St.WithOrg(ctx, org, func(tx pgx.Tx) error {
		for _, name := range names {
			if strings.Contains(name, "number:") || strings.HasPrefix(name, "sound:") {
				out = append(out, name)
				continue
			}
			var id uuid.UUID
			var at time.Time
			err := tx.QueryRow(ctx, `select id, updated_at from cc.prompts where name = $1 and wav is not null`, name).Scan(&id, &at)
			if err == pgx.ErrNoRows {
				continue
			}
			if err != nil {
				return err
			}
			out = append(out, s.Media.link(id, at.UnixMicro()))
		}
		return nil
	})
	if err != nil {
		slog.Warn("ivr: prompt links", "err", err)
	}
	return strings.Join(out, ",")
}

// Routes serve prompt audio to the Asterisk nodes, on the media listener only.
func (m *Media) Routes(st interface {
	Audio(ctx context.Context, id uuid.UUID, ver int64) ([]byte, error)
}) http.Handler {
	r := chi.NewRouter()
	r.Get("/media/{file}", func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(strings.TrimSuffix(chi.URLParam(r, "file"), ".wav"))
		ver, verr := strconv.ParseInt(r.URL.Query().Get("v"), 10, 64)
		if err != nil || verr != nil || !hmac.Equal([]byte(m.sign(id, ver)), []byte(r.URL.Query().Get("s"))) {
			http.NotFound(w, r)
			return
		}
		wav, err := st.Audio(r.Context(), id, ver)
		if err != nil || wav == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "audio/wav")
		w.Header().Set("Cache-Control", "private, max-age=86400")
		_, _ = w.Write(wav)
	})
	return r
}

// Audio is a prompt's audio at that version (any organisation: the link was signed by us).
func (s *Service) Audio(ctx context.Context, id uuid.UUID, ver int64) ([]byte, error) {
	var wav []byte
	var at time.Time
	err := s.St.Owner.QueryRow(ctx, `select wav, updated_at from cc.prompts where id = $1`, id).Scan(&wav, &at)
	if err != nil || at.UnixMicro() != ver {
		return nil, err
	}
	return wav, nil
}
