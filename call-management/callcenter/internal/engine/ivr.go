package engine

import (
	"context"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"callcenter/internal/engine/ari"
	"callcenter/internal/ivr"
	"callcenter/internal/recordings"
	"callcenter/internal/routing"
)

const (
	voicemailMaxSec = 120
	hangAfterSaved  = 2 * time.Second // the caller hears "saved", then the call ends
	extRingSec      = 25
)

// Menus is the organisation's phone menu and spoken prompts (package ivr).
type Menus interface {
	Menu(ctx context.Context, org uuid.UUID, id *uuid.UUID) (*ivr.Menu, error)
	Sounds(ctx context.Context, org uuid.UUID, names ...string) string
	AddCallback(ctx context.Context, org, call uuid.UUID, number string, queue *uuid.UUID) error
}

// Voicemails keeps the messages callers leave (package recordings).
type Voicemails interface {
	SaveVoicemail(src ari.Storage, name string, v recordings.Voicemail, org uuid.UUID, done func(error))
}

// atMenu is the menu a caller is in: the key they may press, and when we stop waiting for it.
type atMenu struct {
	ID      uuid.UUID `json:"id"`
	Name    string    `json:"name"`
	Prompt  string    `json:"prompt"`
	Timeout int       `json:"timeout"`
	Retries int       `json:"retries"`
	Tries   int       `json:"tries"`
	Wait    time.Time `json:"wait,omitempty"` // zero while the menu is still being read
}

// atVM is a caller leaving a message.
type atVM struct {
	Box       string     `json:"box"`
	Queue     *uuid.UUID `json:"queue,omitempty"`
	Recording bool       `json:"recording,omitempty"`
}

func (n *node) step(st *state, text string) { st.Call.Journey = append(st.Call.Journey, text) }

// playback names one prompt played to the caller: its kind (what to do when it finishes), a turn number, and the call.
func (n *node) playback(st *state, kind string) string {
	st.Plays++
	st.PB = kind + strconv.Itoa(st.Plays) + "-" + st.id()
	return st.PB
}

// sounds plays the named prompts to the caller; false when there is nothing to play (the voice has not read them yet).
func (n *node) sounds(ctx context.Context, st *state, kind string, names ...string) bool {
	media := n.e.Menus.Sounds(ctx, st.Org.ID, names...)
	if media == "" {
		return false
	}
	if err := n.ari.Play(ctx, st.A, n.playback(st, kind), media); err != nil {
		slog.Warn("engine: play prompt", "call", st.id(), "err", err)
		return false
	}
	return true
}

func (n *node) stopSounds(ctx context.Context, st *state) {
	if st.PB != "" {
		_ = n.ari.StopPlay(ctx, st.PB)
		st.PB = ""
	}
}

// startMenu answers the caller and reads them a menu (the main menu when id is nil), after the greeting when greet.
func (n *node) startMenu(ctx context.Context, st *state, id *uuid.UUID, greet bool) {
	m, err := n.e.Menus.Menu(ctx, st.Org.ID, id)
	if err != nil || m == nil {
		slog.Warn("engine: no phone menu", "call", st.id(), "err", err)
		n.voicemail(ctx, st, "General", nil)
		return
	}
	if err := n.up(ctx, st); err != nil {
		n.hangupAll(ctx, st, "normal")
		return
	}
	st.IVR = &atMenu{ID: m.ID, Name: m.Name, Prompt: m.Prompt(), Timeout: m.TimeoutSec, Retries: m.Retries}
	n.step(st, "Heard "+m.Name)
	names := []string{m.Prompt()}
	if greet {
		names = append([]string{ivr.Greeting}, names...)
	}
	n.readMenu(ctx, st, names...)
}

func (n *node) readMenu(ctx context.Context, st *state, names ...string) {
	st.IVR.Wait = time.Time{}
	if !n.sounds(ctx, st, "iv", names...) {
		n.menuRead(st)
	}
	n.save(ctx, st)
}

// menuRead: the caller heard the menu; now we wait for their key.
func (n *node) menuRead(st *state) {
	if st.IVR != nil {
		st.IVR.Wait = n.e.Now().Add(time.Duration(st.IVR.Timeout) * time.Second)
	}
}

// menuTick: the caller pressed nothing in time. Read the menu again, then take key 0 if the menu has it, else say goodbye.
func (n *node) menuTick(ctx context.Context, st *state) {
	at := st.IVR
	if at == nil || at.Wait.IsZero() || n.e.Now().Before(at.Wait) {
		return
	}
	if at.Tries++; at.Tries <= at.Retries {
		n.readMenu(ctx, st, at.Prompt)
		return
	}
	m, err := n.e.Menus.Menu(ctx, st.Org.ID, &at.ID)
	if err == nil && m != nil {
		if o := m.Option("0"); o != nil {
			n.step(st, m.Name+": no key, sent on to "+label(o))
			n.act(ctx, st, m, o)
			return
		}
	}
	n.step(st, at.Name+": no choice")
	st.Result = "no_choice"
	n.closing(ctx, st, ivr.NoChoice)
}

// dtmf: the caller pressed a key. In a menu it chooses; waiting in a queue, 1 asks for a call-back.
func (n *node) dtmf(ctx context.Context, ch, digit string) {
	st := n.byChan[ch]
	if st == nil || ch != st.A || st.ADone || st.Closing || n.e.Menus == nil {
		return
	}
	switch {
	case st.IVR != nil:
		n.key(ctx, st, digit)
	case st.Queue != nil && st.Winner == "" && digit == "1":
		n.callback(ctx, st)
	}
}

func (n *node) key(ctx context.Context, st *state, digit string) {
	m, err := n.e.Menus.Menu(ctx, st.Org.ID, &st.IVR.ID)
	if err != nil || m == nil {
		return
	}
	n.stopSounds(ctx, st)
	o := m.Option(digit)
	if o == nil {
		n.step(st, m.Name+": pressed "+digit+" (not an option)")
		if st.IVR.Tries++; st.IVR.Tries > m.Retries {
			st.Result = "no_choice"
			n.closing(ctx, st, ivr.Invalid, ivr.NoChoice)
			return
		}
		n.readMenu(ctx, st, ivr.Invalid, m.Prompt())
		return
	}
	n.step(st, m.Name+": pressed "+digit+", "+label(o))
	n.act(ctx, st, m, o)
}

func label(o *ivr.Option) string {
	if o.Label != "" {
		return o.Label
	}
	return o.Type
}

// act takes the caller where the key leads.
func (n *node) act(ctx context.Context, st *state, m *ivr.Menu, o *ivr.Option) {
	switch o.Type {
	case ivr.ToRepeat:
		st.IVR.Tries = 0
		n.readMenu(ctx, st, m.Prompt())
		return
	case ivr.ToMenu:
		n.startMenu(ctx, st, o.Menu, false)
		return
	case ivr.ToMain:
		n.startMenu(ctx, st, nil, false)
		return
	}
	st.IVR = nil
	switch o.Type {
	case ivr.ToHangup:
		st.Result = "ended_by_menu"
		n.closing(ctx, st, ivr.Goodbye)
	case ivr.ToVoicemail:
		n.voicemail(ctx, st, first(o.Label, m.Name), o.Queue)
	case ivr.ToQueue:
		q, err := n.e.Router.Queue(ctx, st.Org.ID, *o.Queue)
		if err != nil {
			slog.Warn("engine: menu queue", "call", st.id(), "err", err)
			n.voicemail(ctx, st, label(o), o.Queue)
			return
		}
		n.enqueue(ctx, st, &routing.Decision{Org: st.Org.ID, Slug: st.Org.Slug, Queue: q})
	case ivr.ToExtensions:
		st.Box = label(o)
		n.music(ctx, st, st.A)
		if n.ringTargets(ctx, st, st.Org.Slug, n.readyOf(ctx, st, o.Targets), extRingSec, 0) == 0 {
			n.step(st, "Nobody free at "+st.Box)
			n.voicemail(ctx, st, st.Box, nil)
			return
		}
		n.step(st, "Ringing "+st.Box)
		n.save(ctx, st)
	}
}

// announceQueue tells a caller who just joined a queue their place and offers a call-back; music follows.
func (n *node) announceQueue(ctx context.Context, st *state) bool {
	if n.e.Menus == nil {
		return false
	}
	rank, err := n.e.R.ZRank(ctx, queueKey(st.Queue.ID), st.id()).Result()
	if err != nil {
		return false
	}
	n.step(st, "Waiting in "+st.Queue.Name+", number "+strconv.FormatInt(rank+1, 10))
	return n.sounds(ctx, st, "qa", ivr.PositionBefore, "number:"+strconv.FormatInt(rank+1, 10), ivr.PositionAfter, ivr.CallbackOffer)
}

// callback: the caller pressed 1 while waiting. Their number is kept for an agent to call back, and the call ends.
func (n *node) callback(ctx context.Context, st *state) {
	q := st.Queue
	if err := n.e.Menus.AddCallback(ctx, st.Org.ID, st.Call.ID, st.Call.From, &q.ID); err != nil {
		slog.Error("engine: call-back not kept", "call", st.id(), "err", err)
		return
	}
	n.step(st, "Asked for a call-back from "+q.Name)
	st.Result = "callback"
	n.closing(ctx, st, ivr.CallbackSaved)
}

// voicemail asks the caller to leave a message after the tone; the recording starts when the prompt ends.
func (n *node) voicemail(ctx context.Context, st *state, box string, queue *uuid.UUID, lead ...string) {
	if n.e.Menus == nil || n.e.VM == nil {
		n.announce(ctx, st, soundNoAgent)
		return
	}
	n.leaveQueue(ctx, st)
	n.music(ctx, st, "")
	n.stopSounds(ctx, st)
	if err := n.up(ctx, st); err != nil {
		n.hangupAll(ctx, st, "normal")
		return
	}
	st.IVR, st.VM = nil, &atVM{Box: box, Queue: queue}
	n.step(st, "Asked to leave a message for "+box)
	if !n.sounds(ctx, st, "vm", append(lead, ivr.VoicemailAsk)...) {
		n.recordMessage(ctx, st)
	}
	n.save(ctx, st)
}

// recordMessage records the caller (a beep first) until they press #, stop talking, or the time is up.
func (n *node) recordMessage(ctx context.Context, st *state) {
	if st.VM == nil || st.VM.Recording {
		return
	}
	name := "vm-" + st.id()
	if !n.keepMeta(ctx, st, name, &vmMeta{Box: st.VM.Box, Queue: st.VM.Queue, From: st.Call.From}) {
		n.hangupAll(ctx, st, "normal")
		return
	}
	if err := n.ari.RecordChannel(ctx, st.A, name, voicemailMaxSec); err != nil {
		slog.Error("engine: voicemail not recorded", "call", st.id(), "err", err)
		n.hangupAll(ctx, st, "normal")
		return
	}
	st.VM.Recording = true
	n.save(ctx, st)
}

// messageDone: the caller's message is finished. It is saved at once; the caller hears so and the call ends 2 s later.
func (n *node) messageDone(ctx context.Context, name string, m recMeta, seconds int, ok bool) {
	src, canFetch := n.ari.(ari.Storage)
	kept := ok && canFetch && seconds > 0
	if kept {
		n.e.VM.SaveVoicemail(src, name, recordings.Voicemail{Call: m.Call, Box: m.VM.Box, Queue: m.VM.Queue, From: m.VM.From,
			DurationMs: seconds * 1000}, m.Org, nil)
	}
	st := n.calls[m.Call.String()]
	if st == nil || st.ADone {
		return
	}
	if !kept {
		n.step(st, "Left no message")
		st.Result = "no_message"
		n.closing(ctx, st, ivr.Goodbye)
		return
	}
	n.step(st, "Left a "+strconv.Itoa(seconds)+" s message for "+m.VM.Box)
	st.Result = "voicemail"
	n.closing(ctx, st, ivr.VoicemailSaved)
	st.HangAt = n.e.Now().Add(hangAfterSaved)
	n.save(ctx, st)
}

// closing plays the last words and hangs up when they end (straight away when there are none).
func (n *node) closing(ctx context.Context, st *state, names ...string) {
	st.Closing, st.IVR = true, nil
	for ch := range st.Legs {
		_ = n.ari.Hangup(ctx, ch, "normal")
	}
	n.leaveQueue(ctx, st)
	n.music(ctx, st, "")
	n.stopSounds(ctx, st)
	media := n.e.Menus.Sounds(ctx, st.Org.ID, names...)
	if media == "" || n.ari.Play(ctx, st.A, "pb-"+st.id(), media) != nil {
		_ = n.ari.Hangup(ctx, st.A, "normal")
	}
	n.save(ctx, st)
}

// ivrPlayed handles the end of a prompt: a menu waits for a key, a queue caller hears music, voicemail starts recording.
func (n *node) ivrPlayed(ctx context.Context, playback string) {
	kind, id, ok := strings.Cut(playback, "-")
	st := n.calls[id]
	if !ok || st == nil || st.ADone || st.PB != playback {
		return
	}
	st.PB = ""
	switch strings.TrimRight(kind, "0123456789") {
	case "iv":
		n.menuRead(st)
	case "qa":
		if st.Queue != nil && st.Winner == "" {
			n.music(ctx, st, st.A)
		}
	case "vm":
		n.recordMessage(ctx, st)
	}
	n.save(ctx, st)
}

// testLine: an agent dialled the test line to hear the phone menu as a customer does (their own phone is not rung).
func (n *node) testLine(ctx context.Context, st *state, self uuid.UUID) {
	n.e.Dir.Presence.Claim(ctx, self, st.Call.ID, 4*time.Hour)
	st.Agent, st.AIsAgent = &self, false
	n.startMenu(ctx, st, nil, true)
}

// hangTick ends calls whose last words are over (a saved message: 2 s after the caller pressed #).
func (n *node) hangTick(ctx context.Context, st *state) {
	if !st.HangAt.IsZero() && !n.e.Now().Before(st.HangAt) && !st.ADone {
		st.HangAt = time.Time{}
		_ = n.ari.Hangup(ctx, st.A, "normal")
	}
}
