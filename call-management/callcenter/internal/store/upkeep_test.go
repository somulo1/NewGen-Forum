package store_test

import (
	"context"
	"testing"

	"callcenter/internal/testenv"
)

func TestUpkeepKeepsPartitionsAhead(t *testing.T) {
	e := testenv.New(t)
	for range 2 { // safe to repeat
		if err := e.St.Upkeep(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := e.St.Owner.QueryRow(context.Background(), `select count(*) from pg_inherits i join pg_class p on p.oid = i.inhparent
		join pg_namespace s on s.oid = p.relnamespace where s.nspname = 'cc' and p.relname = 'calls'`).Scan(&n); err != nil || n < 3 {
		t.Fatalf("partitions: %d %v", n, err)
	}
}
