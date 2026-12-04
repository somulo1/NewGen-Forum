// Package ivr is the phone menu callers hear: menus and sub-menus whose keys lead to a queue, extensions, another menu or
// voicemail; the spoken prompts (their text and the voice's audio); and the call-backs callers ask for while they wait.
package ivr

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/store"
)

// TestLine is the number an agent dials to call in as a customer: it runs the organisation's main menu.
const TestLine = "0"

const (
	ToQueue      = "queue"
	ToExtensions = "extensions"
	ToMenu       = "menu"
	ToMain       = "main"
	ToRepeat     = "repeat"
	ToVoicemail  = "voicemail"
	ToHangup     = "hangup"
	maxOptions   = 12
)

var keyRe = regexp.MustCompile(`^[0-9*#]$`)

// Action is where a key leads.
type Action struct {
	Type    string      `json:"type"`
	Queue   *uuid.UUID  `json:"queue_id,omitempty"`
	Targets []uuid.UUID `json:"targets,omitempty"`
	Menu    *uuid.UUID  `json:"menu_id,omitempty"`
}

type Option struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Action
}

type Menu struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Main       bool      `json:"main"`
	Text       string    `json:"text"`
	TimeoutSec int       `json:"timeout_sec"`
	Retries    int       `json:"retries"`
	Options    []Option  `json:"options"`
	Voiced     bool      `json:"voiced"` // the voice has read the text (its audio is ready)
}

// Prompt is the name of the menu's spoken text.
func (m *Menu) Prompt() string { return "menu:" + m.ID.String() }

// Option returns the option for key, or nil.
func (m *Menu) Option(key string) *Option {
	for i := range m.Options {
		if m.Options[i].Key == key {
			return &m.Options[i]
		}
	}
	return nil
}

func (m *Menu) Validate() error {
	m.Name, m.Text = strings.TrimSpace(m.Name), strings.TrimSpace(m.Text)
	switch {
	case m.Name == "" || len(m.Name) > 40:
		return errors.New("give the menu a name of up to 40 characters")
	case m.Text == "" || len(m.Text) > 2000:
		return errors.New("write what callers hear, up to 2000 characters")
	case m.TimeoutSec < 3 || m.TimeoutSec > 30:
		return errors.New("wait 3 to 30 seconds for a key")
	case m.Retries < 0 || m.Retries > 5:
		return errors.New("repeat the menu 0 to 5 times")
	case len(m.Options) > maxOptions:
		return errors.New("a menu has up to 12 keys")
	}
	seen := map[string]bool{}
	for i := range m.Options {
		o := &m.Options[i]
		o.Label = strings.TrimSpace(o.Label)
		if !keyRe.MatchString(o.Key) || seen[o.Key] {
			return errors.New("each key is one of 0-9, * or #, used once")
		}
		seen[o.Key] = true
		if len(o.Label) > 80 {
			return errors.New("a key's label is up to 80 characters")
		}
		if err := o.Action.validate(m.ID); err != nil {
			return err
		}
	}
	return nil
}

func (a *Action) validate(self uuid.UUID) error {
	switch a.Type {
	case ToQueue:
		if a.Queue == nil {
			return errors.New("choose the queue")
		}
		a.Targets, a.Menu = nil, nil
	case ToExtensions:
		if len(a.Targets) == 0 || len(a.Targets) > 50 {
			return errors.New("choose 1 to 50 extensions")
		}
		a.Queue, a.Menu = nil, nil
	case ToMenu:
		if a.Menu == nil || *a.Menu == self {
			return errors.New("choose another menu")
		}
		a.Queue, a.Targets = nil, nil
	case ToVoicemail:
		a.Targets, a.Menu = nil, nil
	case ToMain, ToRepeat, ToHangup:
		a.Queue, a.Targets, a.Menu = nil, nil, nil
	default:
		return errors.New("a key goes to a queue, extensions, a menu, voicemail, the main menu, repeats, or hangs up")
	}
	return nil
}

// owned fails unless every queue, extension and menu the options name belongs to the organisation in tx.
func (m *Menu) owned(ctx context.Context, tx pgx.Tx) error {
	var queues, exts, menus []uuid.UUID
	for _, o := range m.Options {
		if o.Queue != nil {
			queues = append(queues, *o.Queue)
		}
		if o.Menu != nil {
			menus = append(menus, *o.Menu)
		}
		exts = append(exts, o.Targets...)
	}
	for _, c := range []struct {
		table string
		ids   []uuid.UUID
		msg   string
	}{{"queues", queues, "a queue"}, {"extensions", exts, "an extension"}, {"menus", menus, "a menu"}} {
		var n int
		if err := tx.QueryRow(ctx, `select count(distinct id) from cc.`+c.table+` where id = any($1)`, c.ids).Scan(&n); err != nil {
			return err
		}
		if n != len(unique(c.ids)) {
			return errors.New("one of the keys leads to " + c.msg + " that does not exist")
		}
	}
	return nil
}

func unique(ids []uuid.UUID) map[uuid.UUID]bool {
	out := map[uuid.UUID]bool{}
	for _, id := range ids {
		out[id] = true
	}
	return out
}

const menuCols = `m.id, m.name, m.main, coalesce(p.body, ''), m.timeout_sec, m.retries, m.options, p.wav is not null`

func scanMenu(r pgx.CollectableRow) (Menu, error) {
	var m Menu
	return m, r.Scan(&m.ID, &m.Name, &m.Main, &m.Text, &m.TimeoutSec, &m.Retries, &m.Options, &m.Voiced)
}

func listMenus(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]Menu, error) {
	rows, err := tx.Query(ctx, `select `+menuCols+` from cc.menus m left join cc.prompts p on p.org_id = m.org_id
		and p.name = 'menu:' || m.id::text `+where+` order by m.main desc, m.name`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanMenu)
}

// Service keeps menus and prompts and speaks them with the voice.
type Service struct {
	St    *store.Store
	Voice *Voice
	Media *Media
}

// Menu loads one menu, or the main menu when id is nil (nil, nil when the organisation has none).
func (s *Service) Menu(ctx context.Context, org uuid.UUID, id *uuid.UUID) (*Menu, error) {
	var list []Menu
	err := s.St.WithOrg(ctx, org, func(tx pgx.Tx) error {
		var err error
		if id == nil {
			list, err = listMenus(ctx, tx, `where m.main`)
		} else {
			list, err = listMenus(ctx, tx, `where m.id = $1`, *id)
		}
		return err
	})
	if err != nil || len(list) == 0 {
		return nil, err
	}
	return &list[0], nil
}
