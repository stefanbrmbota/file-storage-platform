package service

import (
	"context"
	"errors"

	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/repository"
)

// Tipovi resursa koje Sharing deli (design 2.1: :Resource:Folder, :Resource:File).
const (
	ResourceFolder = "FOLDER"
	ResourceFile   = "FILE"
)

// ErrResourceNotFound znači da ne postoji ni folder ni datoteka sa tim ID-jem.
var ErrResourceNotFound = errors.New("resource not found")

// Resource su osnovni podaci o folderu ili datoteci koje Sharing upisuje u
// graf pre deljenja (US-37, T-37.1, poziv S8). Bez sadržaja i ključa u MinIO-u.
type Resource struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	OwnerID string `json:"ownerId"`
	Name    string `json:"name"`
	// ParentID je prazan samo za koreni folder (njega Sharing ne deli).
	ParentID string `json:"parentId,omitempty"`
}

// Resource vraća folder ili datoteku sa datim ID-jem, bez obzira na vlasnika:
// poziva ga samo drugi servis (interna ruta), koji sam proverava ko sme da deli.
// Folderi i datoteke imaju UUID-jeve, pa se ID ne poklapa između kolekcija.
func (s *FolderService) Resource(ctx context.Context, id string) (*Resource, error) {
	if err := validateID(id); err != nil {
		return nil, err
	}
	folder, err := s.store.FindByID(ctx, id)
	switch {
	case err == nil:
		return &Resource{ID: folder.ID, Type: ResourceFolder, OwnerID: folder.OwnerID, Name: folder.Name, ParentID: folder.ParentID}, nil
	case !errors.Is(err, repository.ErrNotFound):
		return nil, err
	}
	file, err := s.files.FindByID(ctx, id)
	switch {
	case err == nil:
		return &Resource{ID: file.ID, Type: ResourceFile, OwnerID: file.OwnerID, Name: file.Name, ParentID: file.ParentID}, nil
	case errors.Is(err, repository.ErrNotFound):
		return nil, ErrResourceNotFound
	default:
		return nil, err
	}
}
