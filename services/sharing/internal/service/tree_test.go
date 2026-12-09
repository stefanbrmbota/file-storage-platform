package service

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"

	"github.com/stefanbrmbota/file-storage-platform/pkg/events"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// fakeTree belezi pozive repozitorijuma stabla.
type fakeTree struct {
	placed  []model.Resource
	renamed []string
	deleted []string
	err     error
}

func (f *fakeTree) PlaceResource(_ context.Context, r model.Resource) error {
	f.placed = append(f.placed, r)
	return f.err
}

func (f *fakeTree) RenameResource(_ context.Context, id, ownerID, name string) error {
	f.renamed = append(f.renamed, id+" "+ownerID+" "+name)
	return f.err
}

func (f *fakeTree) DeleteSubtree(_ context.Context, id, ownerID string) (int, error) {
	f.deleted = append(f.deleted, id+" "+ownerID)
	return 3, f.err
}

func filesEvent(t *testing.T, typ string, payload map[string]any) events.Event {
	t.Helper()
	e, err := events.New(typ, events.SourceFiles, "ana", payload)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func newTree() (*Tree, *fakeTree) {
	f := &fakeTree{}
	return NewTree(f, slog.New(slog.NewTextHandler(io.Discard, nil))), f
}

func TestTreePlacesCreatedAndUploaded(t *testing.T) {
	tr, f := newTree()
	_ = tr.Handle(ctx, filesEvent(t, events.FolderCreated, map[string]any{"folderId": "f1", "ownerId": "ana", "parentId": "root", "name": " Fakultet "}))
	_ = tr.Handle(ctx, filesEvent(t, events.FileUploaded, map[string]any{"fileId": "cv", "ownerId": "ana", "parentId": "f1", "name": "cv.pdf", "size": 10, "contentType": "application/pdf"}))
	want := []model.Resource{
		{ID: "f1", Type: model.ResourceFolder, OwnerID: "ana", Name: "Fakultet", ParentID: "root"},
		{ID: "cv", Type: model.ResourceFile, OwnerID: "ana", Name: "cv.pdf", ParentID: "f1"},
	}
	if len(f.placed) != 2 || f.placed[0] != want[0] || f.placed[1] != want[1] {
		t.Errorf("upisano %+v", f.placed)
	}
}

func TestTreeMoveRenameDelete(t *testing.T) {
	tr, f := newTree()
	_ = tr.Handle(ctx, filesEvent(t, events.FileMoved, map[string]any{"fileId": "cv", "ownerId": "ana", "oldParentId": "f1", "newParentId": "f2"}))
	if len(f.placed) != 1 || f.placed[0] != (model.Resource{ID: "cv", Type: model.ResourceFile, OwnerID: "ana", ParentID: "f2"}) {
		t.Errorf("premestanje: %+v (ime prazno = ostaje staro)", f.placed)
	}
	_ = tr.Handle(ctx, filesEvent(t, events.FolderRenamed, map[string]any{"folderId": "f1", "ownerId": "ana", "name": "Faks"}))
	_ = tr.Handle(ctx, filesEvent(t, events.FolderDeleted, map[string]any{"folderId": "f1", "ownerId": "ana"}))
	_ = tr.Handle(ctx, filesEvent(t, events.FileDeleted, map[string]any{"fileId": "cv", "ownerId": "ana", "size": 10}))
	if len(f.renamed) != 1 || f.renamed[0] != "f1 ana Faks" {
		t.Errorf("preimenovanje: %v", f.renamed)
	}
	if len(f.deleted) != 2 || f.deleted[0] != "f1 ana" || f.deleted[1] != "cv ana" {
		t.Errorf("brisanje: %v", f.deleted)
	}
}

func TestTreeIgnoresOtherEvents(t *testing.T) {
	tr, f := newTree()
	for _, e := range []events.Event{
		filesEvent(t, events.FileDownloaded, map[string]any{"fileId": "cv", "ownerId": "ana"}),
		filesEvent(t, events.FileVersionUploaded, map[string]any{"fileId": "cv", "ownerId": "ana", "parentId": "f1", "size": 1, "contentType": "text/plain"}),
	} {
		if err := tr.Handle(ctx, e); err != nil {
			t.Errorf("%s: %v", e.Type, err)
		}
	}
	if len(f.placed)+len(f.renamed)+len(f.deleted) != 0 {
		t.Error("dogadjaj koji ne menja stablo je promenio graf")
	}
}

func TestTreeRejectsInvalidEvents(t *testing.T) {
	cases := map[string]events.Event{
		"bez ID-ja":         filesEvent(t, events.FolderCreated, map[string]any{"folderId": "", "ownerId": "ana", "parentId": "root", "name": "x"}),
		"bez vlasnika":      filesEvent(t, events.FileUploaded, map[string]any{"fileId": "cv", "ownerId": " ", "parentId": "f1", "name": "x", "size": 1, "contentType": "text/plain"}),
		"predugacak ID":     filesEvent(t, events.FileDeleted, map[string]any{"fileId": strings.Repeat("x", 200), "ownerId": "ana", "size": 1}),
		"premestanje u nis": filesEvent(t, events.FolderMoved, map[string]any{"folderId": "f1", "ownerId": "ana", "oldParentId": "root", "newParentId": ""}),
		"prazno ime":        filesEvent(t, events.FileRenamed, map[string]any{"fileId": "cv", "ownerId": "ana", "name": "  "}),
		"ID nije tekst":     filesEvent(t, events.FolderDeleted, map[string]any{"folderId": 7, "ownerId": "ana"}),
	}
	for name, e := range cases {
		tr, f := newTree()
		if err := tr.Handle(ctx, e); !errors.Is(err, ErrInvalidEvent) {
			t.Errorf("%s: err = %v", name, err)
		}
		if len(f.placed)+len(f.renamed)+len(f.deleted) != 0 {
			t.Errorf("%s: neispravan dogadjaj je promenio graf", name)
		}
	}
}

func TestTreeRootFolderHasNoParent(t *testing.T) {
	tr, f := newTree()
	if err := tr.Handle(ctx, filesEvent(t, events.FolderCreated, map[string]any{"folderId": "root", "ownerId": "ana", "parentId": "", "name": "root"})); err != nil {
		t.Fatal(err)
	}
	if len(f.placed) != 1 || f.placed[0].ParentID != "" {
		t.Errorf("koreni folder: %+v", f.placed)
	}
}

// Greska baze se vraca, da broker dogadjaj posalje ponovo; sa Idempotent
// zapis se oslobadja, pa ponovljena isporuka zaista obradi dogadjaj.
func TestTreeErrorIsRetriedThroughIdempotent(t *testing.T) {
	tr, f := newTree()
	f.err = errors.New("neo4j ne radi")
	store := events.NewMemoryStore()
	h := events.Idempotent(store, TreeConsumer, tr.Handle)
	e := filesEvent(t, events.FolderDeleted, map[string]any{"folderId": "f1", "ownerId": "ana"})
	if err := h(ctx, e); err == nil {
		t.Fatal("greska baze treba da se vrati brokeru")
	}
	f.err = nil
	if err := h(ctx, e); err != nil || len(f.deleted) != 2 {
		t.Errorf("ponovljena isporuka: err = %v, pozivi %v", err, f.deleted)
	}
	if err := h(ctx, e); err != nil || len(f.deleted) != 2 {
		t.Errorf("vec obradjen dogadjaj ne sme ponovo da se obradi: %v", f.deleted)
	}
}
