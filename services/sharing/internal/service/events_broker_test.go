package service

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/nats-io/nats.go"

	"github.com/stefanbrmbota/file-storage-platform/pkg/events"
	"github.com/stefanbrmbota/file-storage-platform/pkg/events/natsbus"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// TestEventsThroughRealBroker radi samo uz pravi NATS (Docker), npr.
// SHARING_TEST_NATS_URL=nats://nats:4222 i SHARING_TEST_NATS_TOKEN. Deljenje
// grupi sa dva clana mora da stigne na temu sharing.events.share.granted kao
// dva dogadjaja, a ukidanje kao dva share.revoked.
func TestEventsThroughRealBroker(t *testing.T) {
	url := os.Getenv("SHARING_TEST_NATS_URL")
	if url == "" {
		t.Skip("SHARING_TEST_NATS_URL nije postavljen")
	}
	token := os.Getenv("SHARING_TEST_NATS_TOKEN")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	bus, err := natsbus.Connect(natsbus.Config{URL: url, Token: token, Name: "sharing-test"}, logger)
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := bus.EnsureStream(ctx, events.SourceSharing); err != nil {
		t.Fatal(err)
	}

	// Obican (ne-JetStream) pretplatnik vidi svaku poruku poslatu na temu.
	nc, err := nats.Connect(url, nats.Token(token))
	if err != nil {
		t.Fatal(err)
	}
	defer nc.Close()
	received := make(chan *nats.Msg, 10)
	sub, err := nc.ChanSubscribe(events.SubjectPrefix(events.SourceSharing)+">", received)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sub.Unsubscribe() }()
	_ = nc.Flush()

	f := newSharesFixture()
	f.repo.members["tim"] = []string{"jelena", "petar"}
	f.s.WithEvents(bus)

	if _, err := f.s.Grant(ctx, "ana", "f1", Target{GroupID: "tim"}, "READ"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Revoke(ctx, "ana", "f1", model.GranteeGroup, "tim"); err != nil {
		t.Fatal(err)
	}

	got := map[string]int{}
	timeout := time.After(5 * time.Second)
	for len(got) < 2 || got[events.ShareGranted]+got[events.ShareRevoked] < 4 {
		select {
		case m := <-received:
			var e events.Event
			if err := json.Unmarshal(m.Data, &e); err != nil || e.Validate() != nil {
				t.Fatalf("neispravan dogadjaj na %s: %s", m.Subject, m.Data)
			}
			if m.Subject != e.Subject() || m.Header.Get("Nats-Msg-Id") != e.ID {
				t.Errorf("tema %s / Nats-Msg-Id %q za %+v", m.Subject, m.Header.Get("Nats-Msg-Id"), e)
			}
			got[e.Type]++
			t.Logf("primljeno: %s (eventId %s)", m.Subject, e.ID)
		case <-timeout:
			t.Fatalf("primljeno %v, ocekivano po 2 share.granted i share.revoked", got)
		}
	}
	if got[events.ShareGranted] != 2 || got[events.ShareRevoked] != 2 {
		t.Errorf("primljeno %v", got)
	}
}
