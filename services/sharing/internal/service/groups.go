// Package service je poslovna logika Sharing servisa.
package service

import (
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

const (
	// MaxGroupNameLen je najduzi naziv grupe (u znakovima).
	MaxGroupNameLen = 100
	// maxIDLen ogranicava ID-jeve iz zahteva (korisnik, grupa) pre upita.
	maxIDLen = 128
)

var (
	// ErrMissingUser znaci da nije poznato ciji je zahtev (nema X-User-ID).
	ErrMissingUser = errors.New("service: nepoznat korisnik")
	// ErrInvalidName znaci da naziv grupe nije ispravan.
	ErrInvalidName = errors.New("service: neispravan naziv grupe")
	// ErrNotFound znaci da grupa ne postoji ili je korisnik ne vidi; isti
	// odgovor za oba slucaja, da se ne otkrije postojanje tudje grupe.
	ErrNotFound = errors.New("service: grupa ne postoji")
	// ErrForbidden znaci da korisnik vidi grupu (clan je), ali nije vlasnik.
	ErrForbidden = errors.New("service: samo vlasnik menja grupu")
	// ErrInvalidMember znaci da clan nije ispravan (prazan ID ili sam vlasnik).
	ErrInvalidMember = errors.New("service: neispravan clan")
	// ErrMemberNotFound znaci da korisnik nije clan grupe.
	ErrMemberNotFound = errors.New("service: korisnik nije clan grupe")
)

// GroupRepository je pristup grupama u grafu (repository.Store).
type GroupRepository interface {
	CreateGroup(ctx context.Context, ownerID, name string) (model.Group, error)
	ListGroups(ctx context.Context, userID string) ([]model.Group, error)
	GetGroup(ctx context.Context, groupID string) (model.GroupDetails, bool, error)
	AddMember(ctx context.Context, groupID, ownerID, memberID, email string) (bool, error)
	RemoveMember(ctx context.Context, groupID, ownerID, memberID string) (bool, error)
}

// UserLookup pronalazi ID aktivnog korisnika po mejlu (client.UsersClient,
// poziv S4 ka Users servisu).
type UserLookup interface {
	LookupByEmail(ctx context.Context, email string) (string, error)
}

// Groups su pravila za grupe korisnika (US-36).
type Groups struct {
	repo  GroupRepository
	users UserLookup
}

// NewGroups pravi servis nad repozitorijumom.
func NewGroups(repo GroupRepository) *Groups {
	return &Groups{repo: repo}
}

// Create pravi grupu sa nazivom; korisnik postaje njen vlasnik.
func (s *Groups) Create(ctx context.Context, userID, name string) (model.Group, error) {
	userID, err := checkID(userID, ErrMissingUser)
	if err != nil {
		return model.Group{}, err
	}
	name, err = normalizeName(name)
	if err != nil {
		return model.Group{}, err
	}
	g, err := s.repo.CreateGroup(ctx, userID, name)
	if err != nil {
		return model.Group{}, err
	}
	g.Role = model.RoleOwner
	return g, nil
}

// List vraca grupe koje korisnik poseduje ili u kojima je clan.
func (s *Groups) List(ctx context.Context, userID string) ([]model.Group, error) {
	userID, err := checkID(userID, ErrMissingUser)
	if err != nil {
		return nil, err
	}
	groups, err := s.repo.ListGroups(ctx, userID)
	if err != nil {
		return nil, err
	}
	for i := range groups {
		groups[i].Role = roleOf(groups[i].OwnerID, userID)
	}
	return groups, nil
}

// Get vraca grupu sa clanovima, ako je korisnik vlasnik ili clan.
func (s *Groups) Get(ctx context.Context, userID, groupID string) (model.GroupDetails, error) {
	userID, err := checkID(userID, ErrMissingUser)
	if err != nil {
		return model.GroupDetails{}, err
	}
	g, err := s.visible(ctx, userID, groupID)
	if err != nil {
		return model.GroupDetails{}, err
	}
	// Mejlove clanova je uneo vlasnik; ostalim clanovima se ne prikazuju.
	if g.Role != model.RoleOwner {
		for i := range g.Members {
			g.Members[i].Email = ""
		}
	}
	return g, nil
}

// WithUsers postavlja pronalazenje korisnika po mejlu (AddMemberByEmail).
func (s *Groups) WithUsers(u UserLookup) *Groups {
	s.users = u
	return s
}

// AddMemberByEmail dodaje u grupu korisnika zadatog mejlom i vraca njegov ID.
// Vlasnistvo nad grupom se proverava PRE poziva Users servisa, da neko ko nije
// vlasnik ne moze dodavanjem clana da proveri da li mejl ima nalog. Greske
// pronalazenja (client.ErrUserNotFound, ErrInvalidEmail, ErrUsersUnavailable)
// se vracaju neizmenjene.
func (s *Groups) AddMemberByEmail(ctx context.Context, userID, groupID, email string) (string, error) {
	if s.users == nil {
		return "", errors.New("service: pronalazenje korisnika nije podeseno")
	}
	userID, err := checkID(userID, ErrMissingUser)
	if err != nil {
		return "", err
	}
	if _, err := s.owned(ctx, userID, groupID); err != nil {
		return "", err
	}
	memberID, err := s.users.LookupByEmail(ctx, email)
	if err != nil {
		return "", err
	}
	email = strings.ToLower(strings.TrimSpace(email))
	if err := s.addMember(ctx, userID, groupID, memberID, email); err != nil {
		return "", err
	}
	return memberID, nil
}

// AddMember dodaje korisnika memberID u grupu; to sme samo vlasnik grupe.
func (s *Groups) AddMember(ctx context.Context, userID, groupID, memberID string) error {
	return s.addMember(ctx, userID, groupID, memberID, "")
}

// addMember dodaje clana i pamti mejl kojim je dodat (prazan ne menja sacuvani).
func (s *Groups) addMember(ctx context.Context, userID, groupID, memberID, email string) error {
	userID, err := checkID(userID, ErrMissingUser)
	if err != nil {
		return err
	}
	memberID, err = checkID(memberID, ErrInvalidMember)
	if err != nil {
		return err
	}
	g, err := s.owned(ctx, userID, groupID)
	if err != nil {
		return err
	}
	if memberID == g.OwnerID {
		return ErrInvalidMember // vlasnik je vec u grupi kao vlasnik
	}
	ok, err := s.repo.AddMember(ctx, g.ID, userID, memberID, email)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound // grupa obrisana u medjuvremenu
	}
	return nil
}

// RemoveMember uklanja korisnika memberID iz grupe; to sme samo vlasnik grupe.
func (s *Groups) RemoveMember(ctx context.Context, userID, groupID, memberID string) error {
	userID, err := checkID(userID, ErrMissingUser)
	if err != nil {
		return err
	}
	memberID, err = checkID(memberID, ErrInvalidMember)
	if err != nil {
		return err
	}
	g, err := s.owned(ctx, userID, groupID)
	if err != nil {
		return err
	}
	ok, err := s.repo.RemoveMember(ctx, g.ID, userID, memberID)
	if err != nil {
		return err
	}
	if !ok {
		return ErrMemberNotFound
	}
	return nil
}

// visible vraca grupu ako postoji i korisnik je vlasnik ili clan, inace ErrNotFound.
func (s *Groups) visible(ctx context.Context, userID, groupID string) (model.GroupDetails, error) {
	groupID, err := checkID(groupID, ErrNotFound)
	if err != nil {
		return model.GroupDetails{}, err
	}
	g, ok, err := s.repo.GetGroup(ctx, groupID)
	if err != nil {
		return model.GroupDetails{}, err
	}
	if !ok {
		return model.GroupDetails{}, ErrNotFound
	}
	role := roleOf(g.OwnerID, userID)
	if role != model.RoleOwner && !hasMember(g.Members, userID) {
		return model.GroupDetails{}, ErrNotFound
	}
	g.Role = role
	return g, nil
}

// owned vraca grupu ako je korisnik njen vlasnik: clan dobija ErrForbidden,
// a ko grupu ne vidi, ErrNotFound.
func (s *Groups) owned(ctx context.Context, userID, groupID string) (model.GroupDetails, error) {
	g, err := s.visible(ctx, userID, groupID)
	if err != nil {
		return model.GroupDetails{}, err
	}
	if g.Role != model.RoleOwner {
		return model.GroupDetails{}, ErrForbidden
	}
	return g, nil
}

func roleOf(ownerID, userID string) string {
	if ownerID == userID {
		return model.RoleOwner
	}
	return model.RoleMember
}

func hasMember(members []model.Member, userID string) bool {
	for _, m := range members {
		if m.UserID == userID {
			return true
		}
	}
	return false
}

// checkID uklanja razmake i odbija prazan ili predugacak ID.
func checkID(id string, errEmpty error) (string, error) {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > maxIDLen {
		return "", errEmpty
	}
	return id, nil
}

// normalizeName uklanja razmake na krajevima i proverava duzinu i znakove.
func normalizeName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || !utf8.ValidString(name) || utf8.RuneCountInString(name) > MaxGroupNameLen {
		return "", ErrInvalidName
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", ErrInvalidName
		}
	}
	return name, nil
}
