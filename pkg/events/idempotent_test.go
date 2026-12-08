package events

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
)

func TestIdempotent_DuplicateProcessedOnce(t *testing.T) {
	var calls atomic.Int32
	h := Idempotent(NewMemoryStore(), "analytics", func(context.Context, Event) error {
		calls.Add(1)
		return nil
	})
	e, _ := New(UserLoggedIn, SourceUsers, "ana", map[string]string{"userId": "ana"})

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ { // ista poruka isporučena 10 puta, i istovremeno
		wg.Add(1)
		go func() { defer wg.Done(); _ = h(context.Background(), e) }()
	}
	wg.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("obradjeno %d puta, ocekivano 1", n)
	}
}

func TestIdempotent_FailedProcessingCanBeRetried(t *testing.T) {
	fail := true
	var calls int
	h := Idempotent(NewMemoryStore(), "notifications", func(context.Context, Event) error {
		calls++
		if fail {
			return errors.New("baza ne radi")
		}
		return nil
	})
	e, _ := New(UserLoggedIn, SourceUsers, "ana", map[string]string{"userId": "ana"})

	if err := h(context.Background(), e); err == nil {
		t.Fatal("greska obrade nije vracena (broker bi potvrdio neobradjen dogadjaj)")
	}
	fail = false
	if err := h(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	_ = h(context.Background(), e) // duplikat posle uspeha
	if calls != 2 {
		t.Fatalf("obrada pozvana %d puta, ocekivano 2 (neuspeh + uspeh, duplikat preskocen)", calls)
	}
}

// Različiti potrošači istog događaja ne smetaju jedan drugom.
func TestIdempotent_PerConsumer(t *testing.T) {
	store := NewMemoryStore()
	var calls atomic.Int32
	count := func(context.Context, Event) error { calls.Add(1); return nil }
	e, _ := New(UserDeleted, SourceUsers, "", map[string]string{"userId": "ana"})
	_ = Idempotent(store, "files", count)(context.Background(), e)
	_ = Idempotent(store, "sharing", count)(context.Background(), e)
	if calls.Load() != 2 {
		t.Fatalf("calls = %d, ocekivano 2", calls.Load())
	}
}
