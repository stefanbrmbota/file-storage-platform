package natsbus

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"

	"github.com/stefanbrmbota/file-storage-platform/pkg/events"
)

const testToken = "test-nats-token-at-least-32-characters"

// startBroker pokreÄ‡e pravi NATS server sa JetStream-om u procesu testa.
func startBroker(t *testing.T) string {
	t.Helper()
	s, err := server.NewServer(&server.Options{
		Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(),
		Authorization: testToken, NoLog: true, NoSigs: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	go s.Start()
	if !s.ReadyForConnections(5 * time.Second) {
		t.Fatal("broker se nije pokrenuo")
	}
	t.Cleanup(s.Shutdown)
	return s.ClientURL()
}

func connect(t *testing.T, url, token string) *Bus {
	t.Helper()
	b, err := Connect(Config{URL: url, Token: token, Name: "test"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Close)
	return b
}

func uploaded(t *testing.T) events.Event {
	t.Helper()
	e, err := events.New(events.FileUploaded, events.SourceFiles, "ana", map[string]any{
		"fileId": "f1", "ownerId": "ana", "parentId": "p1", "name": "cv.pdf", "size": 3, "contentType": "application/pdf",
	})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestPublishAndConsume(t *testing.T) {
	ctx := context.Background()
	b := connect(t, startBroker(t), testToken)
	if err := b.EnsureStream(ctx, events.SourceFiles); err != nil {
		t.Fatal(err)
	}
	got := make(chan events.Event, 1)
	stop, err := b.Consume(ctx, events.SourceFiles, "analytics", func(_ context.Context, e events.Event) error {
		got <- e
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	sent := uploaded(t)
	if err := b.Publish(ctx, sent); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-got:
		if e.ID != sent.ID || e.Type != events.FileUploaded {
			t.Errorf("primljeno %+v", e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("dogadjaj nije stigao")
	}
}

// Isti dogaÄ‘aj poslat dvaput (npr. ponovljeno slanje posle prekida) broker
// Äuva samo jednom, a ponovljena isporuka istog eventId-ja se obraÄ‘uje jednom.
func TestDuplicatesAreProcessedOnce(t *testing.T) {
	ctx := context.Background()
	b := connect(t, startBroker(t), testToken)
	if err := b.EnsureStream(ctx, events.SourceFiles); err != nil {
		t.Fatal(err)
	}
	e := uploaded(t)
	for i := 0; i < 3; i++ {
		if err := b.Publish(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	info, err := b.js.Stream(ctx, StreamName(events.SourceFiles))
	if err != nil {
		t.Fatal(err)
	}
	if n := info.CachedInfo().State.Msgs; n != 1 {
		t.Errorf("broker cuva %d poruka, ocekivana 1 (Nats-Msg-Id = eventId)", n)
	}

	// Ista poruka sa drugim Msg-Id (kao da je duplikat proÅ¡ao broker) se i
	// dalje obraÄ‘uje samo jednom, zahvaljujuÄ‡i events.Idempotent.
	_, err = b.js.Publish(ctx, e.Subject(), mustJSON(t, e), jetstream.WithMsgID("drugi-id"))
	if err != nil {
		t.Fatal(err)
	}

	var calls atomic.Int32
	done := make(chan struct{}, 2)
	stop, err := b.Consume(ctx, events.SourceFiles, "sharing",
		events.Idempotent(events.NewMemoryStore(), "sharing", func(context.Context, events.Event) error {
			calls.Add(1)
			return nil
		}))
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	waitFor(t, func() bool { return pending(t, b, "sharing") == 0 })
	close(done)
	if n := calls.Load(); n != 1 {
		t.Fatalf("obradjeno %d puta, ocekivano 1", n)
	}
}

// Neuspela obrada se ponavlja; posle MaxDeliver pokuÅ¡aja dogaÄ‘aj ide u dead letter.
func TestFailedProcessingRetriedThenDeadLettered(t *testing.T) {
	old := redeliveryDelay
	redeliveryDelay = 10 * time.Millisecond
	defer func() { redeliveryDelay = old }()

	ctx := context.Background()
	b := connect(t, startBroker(t), testToken)
	if err := b.EnsureStream(ctx, events.SourceFiles); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	attempts := 0
	stop, err := b.Consume(ctx, events.SourceFiles, "notifications", func(context.Context, events.Event) error {
		mu.Lock()
		defer mu.Unlock()
		attempts++
		return errors.New("baza ne radi")
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if err := b.Publish(ctx, uploaded(t)); err != nil {
		t.Fatal(err)
	}

	waitFor(t, func() bool {
		s, err := b.js.Stream(ctx, DeadLetterStream)
		return err == nil && s.CachedInfo().State.Msgs == 1
	})
	mu.Lock()
	defer mu.Unlock()
	if attempts != MaxDeliver {
		t.Errorf("pokusaja %d, ocekivano %d", attempts, MaxDeliver)
	}
}

// Bez ispravnog tokena broker odbija vezu.
func TestBrokerRequiresToken(t *testing.T) {
	url := startBroker(t)
	if _, err := nats.Connect(url, nats.Token("pogresan"), nats.Timeout(time.Second)); err == nil {
		t.Fatal("veza sa pogresnim tokenom je prihvacena")
	}
}

// Neispravan dogaÄ‘aj se ne Å¡alje.
func TestPublishRejectsInvalidEvent(t *testing.T) {
	b := connect(t, startBroker(t), testToken)
	bad := events.Event{ID: "x", Type: "nepoznat", Version: 1, OccurredAt: time.Now(), Source: "files", Payload: []byte("{}")}
	if err := b.Publish(context.Background(), bad); !errors.Is(err, events.ErrUnknownType) {
		t.Fatalf("err = %v", err)
	}
}

// Servis se pokreÄ‡e i kad broker ne radi (veza se uspostavlja u pozadini).
func TestConnectWithoutBrokerDoesNotFail(t *testing.T) {
	b, err := Connect(Config{URL: "nats://127.0.0.1:1", Token: testToken}, nil)
	if err != nil {
		t.Fatalf("Connect bez brokera: %v", err)
	}
	defer b.Close()
	start := time.Now()
	if err := b.Publish(context.Background(), uploaded(t)); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("slanje bez brokera: err = %v, ocekivano ErrNotConnected", err)
	}
	if took := time.Since(start); took > 100*time.Millisecond {
		t.Errorf("slanje bez brokera je cekalo %v, treba odmah da odustane", took)
	}
}

func pending(t *testing.T, b *Bus, consumer string) uint64 {
	c, err := b.js.Consumer(context.Background(), StreamName(events.SourceFiles), consumer)
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return info.NumPending + uint64(info.NumAckPending)
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("uslov nije ispunjen na vreme")
}

func mustJSON(t *testing.T, e events.Event) []byte {
	t.Helper()
	b, err := json.Marshal(e)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
