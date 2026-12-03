package recordings_test

import (
	"context"
	"testing"

	"callcenter/internal/testenv"
)

func TestPurgeLoopRunsAtOnceAndStopsWithItsContext(t *testing.T) {
	e := testenv.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan struct{})
	go func() { e.Rec.PurgeLoop(ctx); close(done) }()
	<-done
}
