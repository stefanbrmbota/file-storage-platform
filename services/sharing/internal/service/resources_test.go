package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

var errSourceNotFound = errors.New("izvor: ne postoji")

type fakeSource struct {
	items map[string]model.Resource
	err   error
	calls int
}

func (f *fakeSource) Resource(_ context.Context, id string) (model.Resource, error) {
	f.calls++
	if f.err != nil {
		return model.Resource{}, f.err
	}
	r, ok := f.items[id]
	if !ok {
		return model.Resource{}, errSourceNotFound
	}
	return r, nil
}

type fakeResourceRepo struct {
	saved []model.Resource
	err   error
}

func (f *fakeResourceRepo) UpsertResource(_ context.Context, r model.Resource) error {
	if f.err != nil {
		return f.err
	}
	f.saved = append(f.saved, r)
	return nil
}

var fakultet = model.Resource{ID: "r1", Type: model.ResourceFolder, OwnerID: "ana", Name: "Fakultet", ParentID: "root"}

func TestEnsureReturnsAndSavesResource(t *testing.T) {
	src := &fakeSource{items: map[string]model.Resource{"r1": fakultet}}
	repo := &fakeResourceRepo{}
	r, err := NewResources(src, repo, errSourceNotFound).Ensure(ctx, " r1 ")
	if err != nil {
		t.Fatal(err)
	}
	if r != fakultet || len(repo.saved) != 1 || repo.saved[0] != fakultet {
		t.Errorf("resurs = %+v, upisano = %+v", r, repo.saved)
	}
}

func TestEnsureMissingResource(t *testing.T) {
	src := &fakeSource{items: map[string]model.Resource{}}
	repo := &fakeResourceRepo{}
	s := NewResources(src, repo, errSourceNotFound)
	if _, err := s.Ensure(ctx, "nema"); !errors.Is(err, ErrResourceNotFound) {
		t.Errorf("nepostojeci: %v", err)
	}
	if len(repo.saved) != 0 {
		t.Errorf("nepostojeci resurs upisan u graf: %+v", repo.saved)
	}
	// Prazan ili predugacak ID ne ide ni do Files servisa.
	for _, id := range []string{"", "   ", strings.Repeat("x", 200)} {
		if _, err := s.Ensure(ctx, id); !errors.Is(err, ErrResourceNotFound) {
			t.Errorf("%q: %v", id, err)
		}
	}
	if src.calls != 1 {
		t.Errorf("Files pozvan %d puta, ocekivano 1", src.calls)
	}
}

func TestEnsureFilesUnavailableIsNotNotFound(t *testing.T) {
	down := errors.New("files ne radi")
	s := NewResources(&fakeSource{err: down}, &fakeResourceRepo{}, errSourceNotFound)
	if _, err := s.Ensure(ctx, "r1"); !errors.Is(err, down) || errors.Is(err, ErrResourceNotFound) {
		t.Errorf("err = %v", err)
	}
}

func TestEnsureRepositoryError(t *testing.T) {
	src := &fakeSource{items: map[string]model.Resource{"r1": fakultet}}
	s := NewResources(src, &fakeResourceRepo{err: errors.New("neo4j pao")}, errSourceNotFound)
	if _, err := s.Ensure(ctx, "r1"); err == nil || !strings.Contains(err.Error(), "neo4j pao") {
		t.Errorf("err = %v", err)
	}
}
