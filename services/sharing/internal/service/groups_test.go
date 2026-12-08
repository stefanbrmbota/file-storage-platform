package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// fakeRepo cuva grupe u memoriji i ponasa se kao upiti u grafu.
type fakeRepo struct {
	groups map[string]*model.GroupDetails
	nextID int
	err    error
}

func newFakeRepo() *fakeRepo { return &fakeRepo{groups: map[string]*model.GroupDetails{}} }

func (f *fakeRepo) CreateGroup(_ context.Context, ownerID, name string) (model.Group, error) {
	if f.err != nil {
		return model.Group{}, f.err
	}
	f.nextID++
	id := "g" + string(rune('0'+f.nextID))
	f.groups[id] = &model.GroupDetails{Group: model.Group{ID: id, Name: name, OwnerID: ownerID, CreatedAt: time.Now()}}
	return f.groups[id].Group, nil
}

func (f *fakeRepo) ListGroups(_ context.Context, userID string) ([]model.Group, error) {
	var out []model.Group
	for _, g := range f.groups {
		if g.OwnerID == userID || hasMember(g.Members, userID) {
			c := g.Group
			c.MemberCount = len(g.Members)
			out = append(out, c)
		}
	}
	return out, f.err
}

func (f *fakeRepo) GetGroup(_ context.Context, groupID string) (model.GroupDetails, bool, error) {
	g, ok := f.groups[groupID]
	if !ok {
		return model.GroupDetails{}, false, f.err
	}
	c := *g
	c.Members = append([]model.Member(nil), g.Members...)
	return c, true, f.err
}

func (f *fakeRepo) AddMember(_ context.Context, groupID, ownerID, memberID, email string) (bool, error) {
	g, ok := f.groups[groupID]
	if !ok || g.OwnerID != ownerID {
		return false, f.err
	}
	for i := range g.Members {
		if g.Members[i].UserID == memberID {
			if email != "" {
				g.Members[i].Email = email
			}
			return true, f.err
		}
	}
	g.Members = append(g.Members, model.Member{UserID: memberID, Email: email, AddedAt: time.Now()})
	return true, f.err
}

func (f *fakeRepo) RemoveMember(_ context.Context, groupID, ownerID, memberID string) (bool, error) {
	g, ok := f.groups[groupID]
	if !ok || g.OwnerID != ownerID {
		return false, f.err
	}
	for i, m := range g.Members {
		if m.UserID == memberID {
			g.Members = append(g.Members[:i], g.Members[i+1:]...)
			return true, f.err
		}
	}
	return false, f.err
}

var ctx = context.Background()

func TestCreateGroup(t *testing.T) {
	s := NewGroups(newFakeRepo())
	g, err := s.Create(ctx, "ana", "  Tim za projekat  ")
	if err != nil {
		t.Fatal(err)
	}
	if g.Name != "Tim za projekat" || g.OwnerID != "ana" || g.Role != model.RoleOwner {
		t.Errorf("grupa = %+v", g)
	}
}

func TestCreateGroupInvalidName(t *testing.T) {
	s := NewGroups(newFakeRepo())
	for _, name := range []string{"", "   ", strings.Repeat("a", MaxGroupNameLen+1), "ime\x00sa nulom", "red\nnovi"} {
		if _, err := s.Create(ctx, "ana", name); !errors.Is(err, ErrInvalidName) {
			t.Errorf("%q: ocekivan ErrInvalidName, dobijeno %v", name, err)
		}
	}
	if _, err := s.Create(ctx, "ana", strings.Repeat("č", MaxGroupNameLen)); err != nil {
		t.Errorf("100 znakova (cirilicna/latinicna slova) treba da prodje: %v", err)
	}
	if _, err := s.Create(ctx, " ", "Tim"); !errors.Is(err, ErrMissingUser) {
		t.Errorf("bez korisnika: %v", err)
	}
}

func TestAddAndRemoveMember(t *testing.T) {
	s := NewGroups(newFakeRepo())
	g, _ := s.Create(ctx, "ana", "Tim")

	if err := s.AddMember(ctx, "ana", g.ID, "marko"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddMember(ctx, "ana", g.ID, "marko"); err != nil {
		t.Fatalf("ponovno dodavanje treba da bude bez greske: %v", err)
	}
	d, err := s.Get(ctx, "ana", g.ID)
	if err != nil || len(d.Members) != 1 || d.Members[0].UserID != "marko" {
		t.Fatalf("clanovi = %+v, err = %v", d.Members, err)
	}

	if err := s.RemoveMember(ctx, "ana", g.ID, "marko"); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveMember(ctx, "ana", g.ID, "marko"); !errors.Is(err, ErrMemberNotFound) {
		t.Errorf("uklanjanje nepostojeceg clana: %v", err)
	}
}

func TestOnlyOwnerChangesGroup(t *testing.T) {
	s := NewGroups(newFakeRepo())
	g, _ := s.Create(ctx, "ana", "Tim")
	_ = s.AddMember(ctx, "ana", g.ID, "marko")

	// Clan vidi grupu, ali ne sme da je menja.
	if err := s.AddMember(ctx, "marko", g.ID, "jelena"); !errors.Is(err, ErrForbidden) {
		t.Errorf("clan dodaje: %v", err)
	}
	if err := s.RemoveMember(ctx, "marko", g.ID, "marko"); !errors.Is(err, ErrForbidden) {
		t.Errorf("clan uklanja: %v", err)
	}
	// Neko ko nije ni clan ne sme ni da sazna da grupa postoji.
	if err := s.AddMember(ctx, "zoran", g.ID, "zoran"); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranac dodaje: %v", err)
	}
	if _, err := s.Get(ctx, "zoran", g.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("stranac cita: %v", err)
	}
}

func TestOwnerCannotAddSelf(t *testing.T) {
	s := NewGroups(newFakeRepo())
	g, _ := s.Create(ctx, "ana", "Tim")
	if err := s.AddMember(ctx, "ana", g.ID, "ana"); !errors.Is(err, ErrInvalidMember) {
		t.Errorf("vlasnik dodaje sebe: %v", err)
	}
	if err := s.AddMember(ctx, "ana", g.ID, "  "); !errors.Is(err, ErrInvalidMember) {
		t.Errorf("prazan clan: %v", err)
	}
}

func TestListShowsOwnedAndMemberGroupsWithRole(t *testing.T) {
	s := NewGroups(newFakeRepo())
	own, _ := s.Create(ctx, "ana", "Anina")
	other, _ := s.Create(ctx, "marko", "Markova")
	_ = s.AddMember(ctx, "marko", other.ID, "ana")
	_, _ = s.Create(ctx, "zoran", "Zoranova")

	groups, err := s.List(ctx, "ana")
	if err != nil || len(groups) != 2 {
		t.Fatalf("grupe = %+v, err = %v", groups, err)
	}
	roles := map[string]string{}
	for _, g := range groups {
		roles[g.ID] = g.Role
	}
	if roles[own.ID] != model.RoleOwner || roles[other.ID] != model.RoleMember {
		t.Errorf("uloge = %v", roles)
	}
}

func TestMissingGroup(t *testing.T) {
	s := NewGroups(newFakeRepo())
	if _, err := s.Get(ctx, "ana", "nepostoji"); !errors.Is(err, ErrNotFound) {
		t.Errorf("nepostojeca grupa: %v", err)
	}
	if _, err := s.Get(ctx, "ana", strings.Repeat("x", 200)); !errors.Is(err, ErrNotFound) {
		t.Errorf("predugacak ID: %v", err)
	}
}

func TestRepositoryErrorIsReturned(t *testing.T) {
	repo := newFakeRepo()
	repo.err = errors.New("neo4j pao")
	if _, err := NewGroups(repo).Create(ctx, "ana", "Tim"); err == nil || !strings.Contains(err.Error(), "neo4j pao") {
		t.Errorf("greska baze: %v", err)
	}
}

// fakeLookup je lazni Users servis: mejl -> ID; belezi broj poziva.
type fakeLookup struct {
	ids   map[string]string
	err   error
	calls int
}

func (f *fakeLookup) LookupByEmail(_ context.Context, email string) (string, error) {
	f.calls++
	if f.err != nil {
		return "", f.err
	}
	id, ok := f.ids[email]
	if !ok {
		return "", errLookupNotFound
	}
	return id, nil
}

var errLookupNotFound = errors.New("korisnik nije pronadjen")

func TestAddMemberByEmail(t *testing.T) {
	lookup := &fakeLookup{ids: map[string]string{"marko@example.com": "marko", "  Marko@Example.com ": "marko"}}
	s := NewGroups(newFakeRepo()).WithUsers(lookup)
	g, _ := s.Create(ctx, "ana", "Tim")

	id, err := s.AddMemberByEmail(ctx, "ana", g.ID, "marko@example.com")
	if err != nil || id != "marko" {
		t.Fatalf("id = %q, err = %v", id, err)
	}
	d, _ := s.Get(ctx, "marko", g.ID)
	if d.Role != model.RoleMember {
		t.Errorf("marko treba da bude clan: %+v", d)
	}
	if d.Members[0].Email != "" {
		t.Errorf("clan ne treba da vidi mejlove: %+v", d.Members)
	}
	// Vlasnik vidi mejl kojim je dodao clana (normalizovan); ponovno dodavanje
	// bez mejla ga ne brise.
	if _, err := s.AddMemberByEmail(ctx, "ana", g.ID, "  Marko@Example.com "); err != nil {
		t.Fatal(err)
	}
	_ = s.AddMember(ctx, "ana", g.ID, "marko")
	d, _ = s.Get(ctx, "ana", g.ID)
	if len(d.Members) != 1 || d.Members[0].Email != "marko@example.com" {
		t.Errorf("vlasnik vidi clanove: %+v", d.Members)
	}
	if _, err := s.AddMemberByEmail(ctx, "ana", g.ID, "niko@example.com"); !errors.Is(err, errLookupNotFound) {
		t.Errorf("nepoznat mejl: %v", err)
	}
}

func TestAddMemberByEmailChecksOwnerBeforeLookup(t *testing.T) {
	lookup := &fakeLookup{ids: map[string]string{"marko@example.com": "marko", "ana@example.com": "ana"}}
	s := NewGroups(newFakeRepo()).WithUsers(lookup)
	g, _ := s.Create(ctx, "ana", "Tim")
	_, _ = s.AddMemberByEmail(ctx, "ana", g.ID, "marko@example.com")
	lookup.calls = 0

	if _, err := s.AddMemberByEmail(ctx, "marko", g.ID, "x@example.com"); !errors.Is(err, ErrForbidden) {
		t.Errorf("clan koji nije vlasnik: %v", err)
	}
	if _, err := s.AddMemberByEmail(ctx, "petar", g.ID, "x@example.com"); !errors.Is(err, ErrNotFound) {
		t.Errorf("korisnik koji ne vidi grupu: %v", err)
	}
	if lookup.calls != 0 {
		t.Errorf("Users servis pozvan %d puta pre provere vlasnistva", lookup.calls)
	}
	if _, err := s.AddMemberByEmail(ctx, "ana", g.ID, "ana@example.com"); !errors.Is(err, ErrInvalidMember) {
		t.Errorf("vlasnik dodaje sebe: %v", err)
	}
}
