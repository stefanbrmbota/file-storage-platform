package service

import (
	"context"
	"errors"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// ErrResourceNotFound znaci da folder ili datoteka ne postoji u Files servisu.
var ErrResourceNotFound = errors.New("service: resurs ne postoji")

// ResourceSource daje podatke o resursu iz Files servisa (client.FilesClient, S8).
type ResourceSource interface {
	Resource(ctx context.Context, id string) (model.Resource, error)
}

// ResourceRepository upisuje resurs u graf (repository.Store).
type ResourceRepository interface {
	UpsertResource(ctx context.Context, r model.Resource) error
}

// Resources pre deljenja pitaju Files ko je vlasnik resursa i kako se zove,
// pa ga upisuju u graf (US-37, T-37.1).
type Resources struct {
	source ResourceSource
	repo   ResourceRepository
	// notFound je greska izvora koja znaci "resurs ne postoji" (client.ErrResourceNotFound).
	notFound error
}

// NewResources pravi servis; notFound je greska izvora za nepostojeci resurs,
// koja se vraca kao ErrResourceNotFound. Ostale greske izvora (Files nije
// dostupan) se vracaju neizmenjene.
func NewResources(source ResourceSource, repo ResourceRepository, notFound error) *Resources {
	return &Resources{source: source, repo: repo, notFound: notFound}
}

// Ensure vraca resurs sa vlasnikom i imenom iz Files servisa i upisuje ga u
// graf. Za nepostojeci resurs vraca ErrResourceNotFound i nista ne upisuje.
func (s *Resources) Ensure(ctx context.Context, resourceID string) (model.Resource, error) {
	id, err := checkID(resourceID, ErrResourceNotFound)
	if err != nil {
		return model.Resource{}, err
	}
	r, err := s.source.Resource(ctx, id)
	if err != nil {
		if s.notFound != nil && errors.Is(err, s.notFound) {
			return model.Resource{}, ErrResourceNotFound
		}
		return model.Resource{}, err
	}
	if err := s.repo.UpsertResource(ctx, r); err != nil {
		return model.Resource{}, err
	}
	return r, nil
}
