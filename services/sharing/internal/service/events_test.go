package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stefanbrmbota/file-storage-platform/pkg/events"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// fakePublisher belezi poslate dogadjaje (umesto brokera).
type fakePublisher struct {
	sent []events.Event
	err  error
}

func (p *fakePublisher) Publish(_ context.Context, e events.Event) error {
	if p.err != nil {
		return p.err
	}
	p.sent = append(p.sent, e)
	return nil
}

func payloadOf(t *testing.T, e events.Event) map[string]any {
	t.Helper()
	var m map[string]any
	if err := e.Decode(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

func newEventsFixture() (sharesFixture, *fakePublisher) {
	f := newSharesFixture()
	pub := &fakePublisher{}
	f.s.WithEvents(pub)
	f.repo.members["tim"] = []string{"jelena", "petar"}
	return f, pub
}

func TestShareGrantedEventForUser(t *testing.T) {
	f, pub := newEventsFixture()
	if _, err := f.s.Grant(ctx, "ana", "f1", Target{Email: "marko@example.com"}, "READ"); err != nil {
		t.Fatal(err)
	}
	if len(pub.sent) != 1 {
		t.Fatalf("poslato %d dogadjaja, ocekivan 1", len(pub.sent))
	}
	e := pub.sent[0]
	if e.Type != events.ShareGranted || e.Source != events.SourceSharing || e.ActorID != "ana" || e.Validate() != nil {
		t.Errorf("omotac = %+v", e)
	}
	want := map[string]any{
		"resourceId": "f1", "resourceType": "FOLDER", "resourceName": "Fakultet",
		"ownerId": "ana", "granteeId": "marko", "permission": "READ",
	}
	got := payloadOf(t, e)
	if len(got) != len(want) {
		t.Errorf("payload = %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, ocekivano %v", k, got[k], v)
		}
	}
	// Mejl primaoca nikad ne ide u dogadjaj (IB, design 4.2).
	if strings.Contains(string(e.Payload), "example.com") {
		t.Errorf("mejl u dogadjaju: %s", e.Payload)
	}
}

func TestShareGrantedOnlyWhenChanged(t *testing.T) {
	f, pub := newEventsFixture()
	_, _ = f.s.Grant(ctx, "ana", "cv", Target{UserID: "marko"}, "READ")
	_, _ = f.s.Grant(ctx, "ana", "cv", Target{UserID: "marko"}, "READ") // isto: bez dogadjaja
	_, _ = f.s.Grant(ctx, "ana", "cv", Target{UserID: "marko"}, "WRITE")
	if len(pub.sent) != 2 {
		t.Fatalf("poslato %d dogadjaja, ocekivano 2 (novo + promena prava)", len(pub.sent))
	}
	if p := payloadOf(t, pub.sent[1]); p["permission"] != "WRITE" || p["resourceType"] != "FILE" {
		t.Errorf("promena prava: %v", p)
	}
}

func TestShareGrantedForEachGroupMember(t *testing.T) {
	f, pub := newEventsFixture()
	if _, err := f.s.Grant(ctx, "ana", "f1", Target{GroupID: "tim"}, "WRITE"); err != nil {
		t.Fatal(err)
	}
	if len(pub.sent) != 2 {
		t.Fatalf("poslato %d dogadjaja, ocekivano 2 (po clanu)", len(pub.sent))
	}
	got := map[any]bool{}
	for _, e := range pub.sent {
		p := payloadOf(t, e)
		got[p["granteeId"]] = true
		if p["groupId"] != "tim" || p["groupName"] != "Tim" || p["permission"] != "WRITE" {
			t.Errorf("payload clana: %v", p)
		}
	}
	if !got["jelena"] || !got["petar"] {
		t.Errorf("primaoci = %v", got)
	}
	// Prazna grupa: deljenje se upisuje, ali nema kome da se javi.
	f.repo.groups["prazna"] = "ana"
	pub.sent = nil
	if _, err := f.s.Grant(ctx, "ana", "f1", Target{GroupID: "prazna"}, "READ"); err != nil || len(pub.sent) != 0 {
		t.Errorf("prazna grupa: err = %v, dogadjaja %d", err, len(pub.sent))
	}
}

func TestShareRevokedEvents(t *testing.T) {
	f, pub := newEventsFixture()
	_, _ = f.s.Grant(ctx, "ana", "cv", Target{UserID: "marko"}, "READ")
	_, _ = f.s.Grant(ctx, "ana", "cv", Target{GroupID: "tim"}, "READ")
	pub.sent = nil

	if err := f.s.Revoke(ctx, "ana", "cv", model.GranteeUser, "marko"); err != nil {
		t.Fatal(err)
	}
	if len(pub.sent) != 1 {
		t.Fatalf("ukidanje korisniku: %d dogadjaja", len(pub.sent))
	}
	e := pub.sent[0]
	p := payloadOf(t, e)
	if e.Type != events.ShareRevoked || e.ActorID != "ana" || p["granteeId"] != "marko" || p["resourceType"] != "FILE" ||
		p["resourceId"] != "cv" || p["ownerId"] != "ana" || p["groupId"] != nil {
		t.Errorf("share.revoked = %+v %v", e, p)
	}

	pub.sent = nil
	if err := f.s.Revoke(ctx, "ana", "cv", model.GranteeGroup, "tim"); err != nil {
		t.Fatal(err)
	}
	if len(pub.sent) != 2 {
		t.Fatalf("ukidanje grupi: %d dogadjaja, ocekivano 2", len(pub.sent))
	}
	for _, e := range pub.sent {
		if p := payloadOf(t, e); p["groupId"] != "tim" {
			t.Errorf("clan grupe: %v", p)
		}
	}

	// Neuspelo ukidanje ne salje nista.
	pub.sent = nil
	_ = f.s.Revoke(ctx, "ana", "cv", model.GranteeUser, "marko")
	if len(pub.sent) != 0 {
		t.Errorf("neuspelo ukidanje poslalo %d dogadjaja", len(pub.sent))
	}
}

func TestNoEventWhenGrantFails(t *testing.T) {
	f, pub := newEventsFixture()
	_, _ = f.s.Grant(ctx, "marko", "f1", Target{UserID: "zoran"}, "READ") // nije vlasnik
	_, _ = f.s.Grant(ctx, "ana", "root", Target{UserID: "marko"}, "READ") // koren
	_, _ = f.s.Grant(ctx, "ana", "f1", Target{UserID: "marko"}, "ADMIN")  // pogresno pravo
	if len(pub.sent) != 0 {
		t.Errorf("neuspelo deljenje poslalo %d dogadjaja", len(pub.sent))
	}
}

func TestBrokerDownDoesNotFailSharing(t *testing.T) {
	f, pub := newEventsFixture()
	pub.err = errors.New("broker ne radi")
	if _, err := f.s.Grant(ctx, "ana", "f1", Target{UserID: "marko"}, "READ"); err != nil {
		t.Errorf("deljenje treba da uspe i bez brokera: %v", err)
	}
	if err := f.s.Revoke(ctx, "ana", "f1", model.GranteeUser, "marko"); err != nil {
		t.Errorf("ukidanje treba da uspe i bez brokera: %v", err)
	}
}

func TestNoPublisherNoEvents(t *testing.T) {
	f := newSharesFixture() // bez WithEvents
	if _, err := f.s.Grant(ctx, "ana", "f1", Target{UserID: "marko"}, "READ"); err != nil {
		t.Fatal(err)
	}
}
