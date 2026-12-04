package ivr

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// The menus a new organisation starts with: the main menu and a sub-menu for accounts, leading to its queues.
var seedQueues = []string{"Customer care", "Collections", "Fraud"}

const (
	seedMain     = "Welcome to our customer care. For loans and repayments press 1. For your account and wallet press 2. To report fraud press 3. To speak to someone press 0. To hear these options again press 9."
	seedAccounts = "For your balance and statements press 1. To change your details press 2. To go back to the main menu press 9."
)

// Seed gives an organisation without menus the standard script: its queues (with every active extension), the main menu,
// an accounts sub-menu and every standard prompt; then the voice reads them. It changes nothing once menus exist.
func (s *Service) Seed(ctx context.Context, org uuid.UUID) error {
	seeded := false
	err := s.St.WithOrg(ctx, org, func(tx pgx.Tx) error {
		var has bool
		if err := tx.QueryRow(ctx, `select exists (select 1 from cc.menus)`).Scan(&has); err != nil || has {
			return err
		}
		q := map[string]uuid.UUID{}
		for _, name := range seedQueues {
			var id uuid.UUID
			err := tx.QueryRow(ctx, `insert into cc.queues (org_id, name) values ($1, $2)
				on conflict (org_id, name) do update set name = excluded.name returning id`, org, name).Scan(&id)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `insert into cc.queue_members (queue_id, org_id, extension_id)
				select $1, $2, id from cc.extensions where active on conflict do nothing`, id, org); err != nil {
				return err
			}
			q[name] = id
		}
		main, accounts := uuid.Must(uuid.NewV7()), uuid.Must(uuid.NewV7())
		queue := func(name string) Action { id := q[name]; return Action{Type: ToQueue, Queue: &id} }
		menus := []Menu{
			{ID: main, Name: "Main menu", Main: true, Text: seedMain, TimeoutSec: 8, Retries: 2, Options: []Option{
				{Key: "1", Label: "Loans and repayments", Action: queue("Collections")},
				{Key: "2", Label: "Account and wallet", Action: Action{Type: ToMenu, Menu: &accounts}},
				{Key: "3", Label: "Report fraud", Action: queue("Fraud")},
				{Key: "0", Label: "Speak to someone", Action: queue("Customer care")},
				{Key: "9", Label: "Hear the options again", Action: Action{Type: ToRepeat}},
			}},
			{ID: accounts, Name: "Accounts", Text: seedAccounts, TimeoutSec: 8, Retries: 2, Options: []Option{
				{Key: "1", Label: "Balance and statements", Action: queue("Customer care")},
				{Key: "2", Label: "Change my details", Action: queue("Customer care")},
				{Key: "9", Label: "Main menu", Action: Action{Type: ToMain}},
			}},
		}
		for _, m := range menus {
			if _, err := tx.Exec(ctx, `insert into cc.menus (id, org_id, name, main, timeout_sec, retries, options) values ($1, $2, $3, $4, $5, $6, $7)`,
				m.ID, org, m.Name, m.Main, m.TimeoutSec, m.Retries, m.Options); err != nil {
				return err
			}
			if err := putPrompt(ctx, tx, org, m.Prompt(), m.Text); err != nil {
				return err
			}
		}
		for name, body := range Standard {
			if err := putPrompt(ctx, tx, org, name, body); err != nil {
				return err
			}
		}
		seeded = true
		return nil
	})
	if err == nil && seeded {
		s.readSoon(org)
	}
	return err
}

// SeedAll seeds every active organisation that has no menus yet.
func (s *Service) SeedAll(ctx context.Context) error {
	rows, err := s.St.Owner.Query(ctx, `select org_id from cc.orgs o where status = 'active'
		and not exists (select 1 from cc.menus m where m.org_id = o.org_id) limit 100`)
	if err != nil {
		return err
	}
	orgs, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	for _, org := range orgs {
		if err != nil {
			break
		}
		err = s.Seed(ctx, org)
	}
	return err
}

// readSoon has the voice read the organisation's new words in the background (it can take a few seconds).
func (s *Service) readSoon(org uuid.UUID) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if err := s.Read(ctx, &org); err != nil {
			slog.Warn("ivr: prompts not read yet (retried every minute)", "org", org, "err", err)
		}
	}()
}
