package events

import (
	"context"
	"sync"
)

// Handler obrađuje jedan događaj. Greška znači da obrada nije uspela i da
// događaj treba ponovo isporučiti.
type Handler func(ctx context.Context, e Event) error

// ProcessedStore pamti koje je događaje potrošač već obradio (design 4.4).
// Implementacija mora biti atomična: od dva istovremena Claim-a za isti
// događaj samo jedan dobija true (Mongo: jedinstven _id; Cassandra:
// INSERT ... IF NOT EXISTS).
type ProcessedStore interface {
	// Claim beleži da potrošač obrađuje događaj. Vraća false ako je već obrađen.
	Claim(ctx context.Context, consumer, eventID string) (bool, error)
	// Release briše zapis kad obrada nije uspela, da ponovljena isporuka
	// može ponovo da ga obradi.
	Release(ctx context.Context, consumer, eventID string) error
}

// Idempotent omotava handler tako da isti događaj (isti eventId) bude obrađen
// najviše jednom, iako ga broker isporuči više puta (isporuka barem jednom).
//
//  1. Claim: ako je događaj već obrađen, ne radi ništa i vraća nil (broker ga
//     potvrđuje i više ga ne šalje).
//  2. Obrada.
//  3. Ako obrada ne uspe: Release i greška, pa broker događaj šalje ponovo.
func Idempotent(store ProcessedStore, consumer string, h Handler) Handler {
	return func(ctx context.Context, e Event) error {
		first, err := store.Claim(ctx, consumer, e.ID)
		if err != nil {
			return err
		}
		if !first {
			return nil
		}
		if err := h(ctx, e); err != nil {
			if rerr := store.Release(context.WithoutCancel(ctx), consumer, e.ID); rerr != nil {
				return rerr
			}
			return err
		}
		return nil
	}
}

// MemoryStore je ProcessedStore u memoriji, za testove i lokalni rad. Ne
// preživljava restart, pa ga servisi u radu ne koriste.
type MemoryStore struct {
	mu   sync.Mutex
	seen map[string]bool
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{seen: map[string]bool{}} }

func (m *MemoryStore) Claim(_ context.Context, consumer, eventID string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := consumer + "/" + eventID
	if m.seen[k] {
		return false, nil
	}
	m.seen[k] = true
	return true, nil
}

func (m *MemoryStore) Release(_ context.Context, consumer, eventID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.seen, consumer+"/"+eventID)
	return nil
}
