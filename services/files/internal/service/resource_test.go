package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/model"
	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/repository"
)

// failingStores vraćaju zadatu grešku pri traženju po ID-ju.
type failingFolders struct{ err error }

func (f failingFolders) Create(context.Context, *model.Folder) error { return nil }
func (f failingFolders) FindByID(context.Context, string) (*model.Folder, error) {
	return nil, f.err
}
func (f failingFolders) FindRoot(context.Context, string) (*model.Folder, error) { return nil, f.err }
func (f failingFolders) ListByParent(context.Context, string, string) ([]model.Folder, error) {
	return nil, f.err
}
func (f failingFolders) Rename(context.Context, string, string, time.Time) error { return f.err }

type failingFiles struct{ err error }

func (f failingFiles) FindByID(context.Context, string) (*model.File, error) { return nil, f.err }
func (f failingFiles) ListByParent(context.Context, string, string) ([]model.File, error) {
	return nil, f.err
}
func (f failingFiles) Rename(context.Context, string, string, time.Time) error { return f.err }

const someID = "33333333-3333-4333-8333-333333333333"

func TestResourceNotFoundInBothCollections(t *testing.T) {
	s := NewFolderService(failingFolders{repository.ErrNotFound}, failingFiles{repository.ErrNotFound})
	if _, err := s.Resource(context.Background(), someID); !errors.Is(err, ErrResourceNotFound) {
		t.Errorf("err = %v, očekivano ErrResourceNotFound", err)
	}
}

func TestResourceDatabaseErrorIsNotNotFound(t *testing.T) {
	dbErr := errors.New("mongo pao")
	// Greška baze kod foldera ne sme da se pretvori u "ne postoji" (Sharing bi
	// tada odbio deljenje sa pogrešnim razlogom).
	s := NewFolderService(failingFolders{dbErr}, failingFiles{repository.ErrNotFound})
	if _, err := s.Resource(context.Background(), someID); !errors.Is(err, dbErr) {
		t.Errorf("folderi: err = %v", err)
	}
	s = NewFolderService(failingFolders{repository.ErrNotFound}, failingFiles{dbErr})
	if _, err := s.Resource(context.Background(), someID); !errors.Is(err, dbErr) {
		t.Errorf("datoteke: err = %v", err)
	}
}

func TestResourceInvalidIDDoesNotReachDatabase(t *testing.T) {
	s := NewFolderService(failingFolders{errors.New("ne sme biti pozvano")}, failingFiles{errors.New("ne sme biti pozvano")})
	for _, id := range []string{"", "abc", `{"$ne":1}`, someID + "x"} {
		if _, err := s.Resource(context.Background(), id); !errors.Is(err, ErrInvalidID) {
			t.Errorf("%q: err = %v", id, err)
		}
	}
}
