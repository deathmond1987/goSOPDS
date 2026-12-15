package serve

import (
	"context"
	"log/slog"
	"sync/atomic"
)

type scanQueue struct {
	ch   chan string
	busy atomic.Bool
}

func newScanQueue() *scanQueue {
	return &scanQueue{ch: make(chan string, 1)}
}

func (q *scanQueue) request(source string, log *slog.Logger) {
	select {
	case q.ch <- source:
		log.Info("scan queued", "source", source)
	default:
		log.Info("scan already queued, request coalesced", "source", source)
	}
}

func (q *scanQueue) running() bool {
	return q.busy.Load()
}

func (q *scanQueue) run(ctx context.Context, scan func(source string), log *slog.Logger) {
	for {
		select {
		case <-ctx.Done():
			return
		case source := <-q.ch:
			q.busy.Store(true)
			scan(source)
			q.busy.Store(false)
		}
	}
}
