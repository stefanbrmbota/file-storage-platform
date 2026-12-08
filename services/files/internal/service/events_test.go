package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/stefanbrmbota/file-storage-platform/pkg/events"
)

// recordingBus pamti poslate događaje; down simulira broker koji ne radi.
type recordingBus struct {
	mu   sync.Mutex
	sent []events.Event
	down bool
}

func (b *recordingBus) Publish(_ context.Context, e events.Event) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.down {
		return errors.New("broker ne radi")
	}
	b.sent = append(b.sent, e)
	return nil
}

func (b *recordingBus) types() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, e := range b.sent {
		out = append(out, e.Type)
	}
	return out
}

func TestEvents_EmittedAfterEachAction(t *testing.T) {
	env := newUploadEnv(t)
	bus := &recordingBus{}
	env.svc.WithEvents(bus)
	env.svc.folders.WithEvents(bus)
	ctx := context.Background()

	folder, err := env.svc.folders.Create(ctx, "ana", "Fakultet", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.folders.RenameFolder(ctx, "ana", folder.ID, "Faks"); err != nil {
		t.Fatal(err)
	}
	f, err := env.svc.Upload(ctx, input("cv.txt", "sadrzaj"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := env.svc.UploadNewVersion(ctx, NewVersionInput{OwnerID: "ana", FileID: f.ID, Size: 3, Content: strings.NewReader("abc")}); err != nil {
		t.Fatal(err)
	}

	want := []string{events.FolderCreated, events.FolderRenamed, events.FileUploaded, events.FileVersionUploaded}
	if got := bus.types(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("dogadjaji = %v, ocekivano %v", got, want)
	}
	for _, e := range bus.sent {
		if e.Source != events.SourceFiles || e.ActorID != "ana" || e.Validate() != nil {
			t.Errorf("neispravan dogadjaj %+v", e)
		}
	}
	// file.uploaded nosi metapodatke, nikad sadržaj ni objectKey (IB).
	var p map[string]any
	_ = json.Unmarshal(bus.sent[2].Payload, &p)
	if p["fileId"] != f.ID || p["name"] != "cv.txt" {
		t.Errorf("payload = %v", p)
	}
	raw := string(bus.sent[2].Payload)
	if strings.Contains(raw, f.ObjectKey) || strings.Contains(raw, "sadrzaj") || strings.Contains(raw, f.Hash) {
		t.Errorf("payload otkriva objectKey, hash ili sadrzaj: %s", raw)
	}
}

// Neuspela radnja ne šalje događaj.
func TestEvents_NotEmittedOnFailure(t *testing.T) {
	env := newUploadEnv(t)
	bus := &recordingBus{}
	env.svc.WithEvents(bus)
	if _, err := env.svc.Upload(context.Background(), input("velika.txt", strings.Repeat("x", 500))); err == nil {
		t.Fatal("upload preko kvote je uspeo")
	}
	if len(bus.types()) != 0 {
		t.Fatalf("poslat dogadjaj za neuspelu radnju: %v", bus.types())
	}
}

// Broker ne radi: radnja korisnika i dalje uspeva (fallback, događaj se loguje).
func TestEvents_BrokerDownDoesNotFailAction(t *testing.T) {
	env := newUploadEnv(t)
	env.svc.WithEvents(&recordingBus{down: true})
	if _, err := env.svc.Upload(context.Background(), input("a.txt", "x")); err != nil {
		t.Fatalf("upload pao zbog brokera: %v", err)
	}
}
