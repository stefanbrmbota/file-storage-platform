package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/stefanbrmbota/file-storage-platform/services/users/internal/model"
	"github.com/stefanbrmbota/file-storage-platform/services/users/internal/repository"
)

// UserFinder pronalazi korisnika po mejlu (repository.UserRepository).
type UserFinder interface {
	FindByEmail(ctx context.Context, email string) (model.User, error)
}

// UserLookup je rezultat pronalazenja korisnika po mejlu.
type UserLookup struct {
	ID     string `json:"id"`
	Active bool   `json:"active"`
}

// UserLookupService pronalazi korisnika po mejlu za druge servise (poziv S4:
// Sharing deli sadrzaj i dodaje clanove grupe po mejlu, US-36/US-37).
type UserLookupService struct {
	users UserFinder
}

// NewUserLookupService pravi servis nad repozitorijumom korisnika.
func NewUserLookupService(users UserFinder) *UserLookupService {
	return &UserLookupService{users: users}
}

// LookupByEmail vraca ID korisnika i da li je nalog aktivan. Mejl se svodi na
// oblik u kom se cuva (NormalizeEmail). Nepostojeci nalog daje ErrUserNotFound.
// Pozivalac (Sharing) neaktivan i nepostojeci nalog prikazuje isto, da se
// deljenjem ne moze proveriti da li neki mejl ima nalog.
func (s *UserLookupService) LookupByEmail(ctx context.Context, email string) (UserLookup, error) {
	email = NormalizeEmail(email)
	if len(validateEmail(email)) > 0 {
		return UserLookup{}, ErrInvalidEmail
	}
	u, err := s.users.FindByEmail(ctx, email)
	if errors.Is(err, repository.ErrNotFound) {
		return UserLookup{}, ErrUserNotFound
	}
	if err != nil {
		return UserLookup{}, fmt.Errorf("service: pronalazenje korisnika: %w", err)
	}
	return UserLookup{ID: u.ID, Active: u.Active}, nil
}
