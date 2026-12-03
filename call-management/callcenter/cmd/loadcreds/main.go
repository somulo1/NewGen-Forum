// Command loadcreds writes a SIPp injection file of SIP credentials for the live devices of one test organisation, so a
// load test signs in exactly as real devices do. It refuses to run against production (CC_ENV=prod).
//
//	CC_MIGRATE_URL=... CC_SIP_SECRET=... loadcreds -org loadtest -ttl 2h > devices.csv
package main

import (
	"context"
	"encoding/csv"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"callcenter/internal/sipcred"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "loadcreds:", err)
		os.Exit(1)
	}
}

func run() error {
	org := flag.String("org", "", "slug of the test organisation")
	ttl := flag.Duration("ttl", 2*time.Hour, "how long the credentials stay valid")
	flag.Parse()
	secret := []byte(os.Getenv("CC_SIP_SECRET"))
	switch {
	case os.Getenv("CC_ENV") == "prod":
		return errors.New("not against production")
	case *org == "" || len(secret) < 32:
		return errors.New("give -org and CC_SIP_SECRET")
	}
	ctx := context.Background()
	db, err := pgx.Connect(ctx, os.Getenv("CC_MIGRATE_URL"))
	if err != nil {
		return err
	}
	defer db.Close(ctx)
	rows, err := db.Query(ctx, `select v.id, e.number from cc.devices v join cc.extensions e on e.id = v.extension_id
		join cc.orgs o on o.org_id = v.org_id where o.slug = $1 and v.revoked_at is null and e.active order by e.number`, *org)
	if err != nil {
		return err
	}
	type dev struct {
		id  uuid.UUID
		ext string
	}
	devs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (dev, error) {
		var d dev
		return d, r.Scan(&d.id, &d.ext)
	})
	if err != nil {
		return err
	}
	if len(devs) == 0 {
		return errors.New("no live devices in that organisation")
	}
	w := csv.NewWriter(os.Stdout)
	w.Comma = ';'
	fmt.Println("SEQUENTIAL")
	now := time.Now()
	for _, d := range devs {
		c := sipcred.SIP(secret, d.id, *ttl, now)
		if err := w.Write([]string{d.ext, c.Username, c.Password}); err != nil {
			return err
		}
	}
	w.Flush()
	return w.Error()
}
