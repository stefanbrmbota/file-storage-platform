package service

import (
	"context"
	"log/slog"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/pkg/events"
)

// EventPublisher šalje događaje na broker (natsbus.Bus, US-46).
type EventPublisher interface {
	Publish(ctx context.Context, e events.Event) error
}

// publishTimeout je najduže čekanje na potvrdu brokera da je događaj sačuvan.
const publishTimeout = 2 * time.Second

// emitter šalje događaje Files servisa (design 4.2). Bez publishera (broker
// nije podešen) ne radi ništa.
//
// Događaj se šalje tek posle uspešnog upisa u bazu. Ako slanje ne uspe
// (broker ne radi), radnja korisnika ostaje uspešna, a u log ide
// fallback=event_not_sent sa eventId i tipom, bez payload-a (design 4.2, IB).
// Da se ni tada događaj ne izgubi, potreban je transakcioni outbox (design 5.5).
type emitter struct {
	pub EventPublisher
}

func (em emitter) emit(ctx context.Context, eventType, actorID string, payload map[string]any) {
	if em.pub == nil {
		return
	}
	e, err := events.New(eventType, events.SourceFiles, actorID, payload)
	if err != nil {
		slog.Error("dogadjaj nije ispravan po katalogu", "type", eventType, "err", err)
		return
	}
	// Radnja je već završena: slanje ne zavisi od toga da li je korisnik odustao.
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), publishTimeout)
	defer cancel()
	if err := em.pub.Publish(pctx, e); err != nil {
		slog.Warn("dogadjaj nije poslat", "fallback", "event_not_sent", "eventId", e.ID, "type", e.Type, "err", err)
	}
}

// WithEvents povezuje broker sa radnjama nad folderima.
func (s *FolderService) WithEvents(p EventPublisher) *FolderService {
	s.events = emitter{p}
	return s
}

// WithEvents povezuje broker sa radnjama nad sadržajem datoteka.
func (s *FileService) WithEvents(p EventPublisher) *FileService {
	s.events = emitter{p}
	return s
}
