package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/pkg/events"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/repository"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/service"
)

const (
	// treeEventTimeout je najduza obrada jednog Files dogadjaja.
	treeEventTimeout = 10 * time.Second
	// consumeRetry je pauza izmedju pokusaja da se potrosac pokrene (broker
	// ili tok FILES_EVENTS jos ne postoje).
	consumeRetry = 5 * time.Second
	// processedTTL: broker cuva dogadjaje 7 dana, pa stariji zapisi o
	// obradjenim dogadjajima vise nisu potrebni.
	processedTTL = 8 * 24 * time.Hour
	pruneEvery   = 6 * time.Hour
	pruneTimeout = 30 * time.Second
)

// consumer je deo natsbus.Bus koji treba za primanje.
type consumer interface {
	Consume(ctx context.Context, source, consumer string, h events.Handler) (stop func(), err error)
}

// startTreeConsumer u pozadini pokrece potrosaca Files dogadjaja koji
// odrzava stablo foldera u grafu (T-37.6). Servis radi i dok broker ne radi:
// pokusava ponovo dok ne uspe, a dogadjaji cekaju na brokeru (trajni
// potrosac nastavlja od poslednjeg potvrdjenog). Vraca funkciju za zaustavljanje.
func startTreeConsumer(ctx context.Context, bus consumer, store *repository.Store, logger *slog.Logger) (stop func()) {
	tree := service.NewTree(store, logger)
	h := events.Idempotent(store, service.TreeConsumer, func(ctx context.Context, e events.Event) error {
		ctx, cancel := context.WithTimeout(ctx, treeEventTimeout)
		defer cancel()
		return tree.Handle(ctx, e)
	})

	ctx, cancel := context.WithCancel(ctx)
	stopped := make(chan func(), 1)
	go func() {
		for {
			stopConsume, err := bus.Consume(ctx, events.SourceFiles, service.TreeConsumer, h)
			if err == nil {
				logger.Info("potrosac Files dogadjaja je pokrenut", "consumer", service.TreeConsumer)
				stopped <- stopConsume
				return
			}
			logger.Warn("potrosac Files dogadjaja jos nije pokrenut, pokusacu ponovo", "err", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(consumeRetry):
			}
		}
	}()
	go pruneProcessed(ctx, store, logger)

	return func() {
		cancel()
		select {
		case s := <-stopped:
			s()
		default:
		}
	}
}

// pruneProcessed povremeno brise stare zapise o obradjenim dogadjajima.
func pruneProcessed(ctx context.Context, store *repository.Store, logger *slog.Logger) {
	t := time.NewTicker(pruneEvery)
	defer t.Stop()
	for {
		pctx, cancel := context.WithTimeout(ctx, pruneTimeout)
		if n, err := store.PruneProcessed(pctx, processedTTL); err != nil {
			logger.Warn("ciscenje obradjenih dogadjaja nije uspelo", "err", err)
		} else if n > 0 {
			logger.Info("obrisani stari zapisi o obradjenim dogadjajima", "count", n)
		}
		cancel()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
