package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stefanbrmbota/file-storage-platform/services/users/internal/model"
	"github.com/stefanbrmbota/file-storage-platform/services/users/internal/repository"
)

type fakeFinder struct {
	users  map[string]model.User
	err    error
	gotKey string
}

func (f *fakeFinder) FindByEmail(_ context.Context, email string) (model.User, error) {
	f.gotKey = email
	if f.err != nil {
		return model.User{}, f.err
	}
	u, ok := f.users[email]
	if !ok {
		return model.User{}, repository.ErrNotFound
	}
	return u, nil
}

func TestLookupByEmail(t *testing.T) {
	f := &fakeFinder{users: map[string]model.User{
		"ana@example.com":   {ID: "u-ana", Email: "ana@example.com", Active: true},
		"marko@example.com": {ID: "u-marko", Email: "marko@example.com", Active: false},
	}}
	s := NewUserLookupService(f)

	res, err := s.LookupByEmail(context.Background(), "  Ana@Example.COM ")
	if err != nil || res.ID != "u-ana" || !res.Active {
		t.Fatalf("res = %+v, err = %v", res, err)
	}
	if f.gotKey != "ana@example.com" {
		t.Errorf("trazeno po %q; mejl treba da bude normalizovan", f.gotKey)
	}

	res, err = s.LookupByEmail(context.Background(), "marko@example.com")
	if err != nil || res.ID != "u-marko" || res.Active {
		t.Fatalf("neaktivan: res = %+v, err = %v", res, err)
	}
}

func TestLookupByEmailErrors(t *testing.T) {
	s := NewUserLookupService(&fakeFinder{users: map[string]model.User{}})
	if _, err := s.LookupByEmail(context.Background(), "nema@example.com"); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("nepostojeci: %v", err)
	}
	for _, bad := range []string{"", "nije-mejl", "Ime <a@b.com>", "a@b", "$where@example.com\x00"} {
		if _, err := s.LookupByEmail(context.Background(), bad); !errors.Is(err, ErrInvalidEmail) {
			t.Errorf("%q: ocekivan ErrInvalidEmail, dobijeno %v", bad, err)
		}
	}
	dbErr := errors.New("mongo pao")
	if _, err := NewUserLookupService(&fakeFinder{err: dbErr}).LookupByEmail(context.Background(), "a@example.com"); !errors.Is(err, dbErr) {
		t.Errorf("greska baze: %v", err)
	}
}
