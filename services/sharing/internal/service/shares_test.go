package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// fakeShareRepo cuva deljenja u memoriji, kao veze HAS_ACCESS u grafu (bez
// nasledjivanja kroz foldere; to proverava test nad pravim Neo4j-om).
type fakeShareRepo struct {
	owners  map[string]string            // resurs -> vlasnik (resursi u grafu)
	groups  map[string]string            // grupa -> vlasnik
	shares  map[string]model.Share       // kljuc: resurs|tip|primalac
	access  map[string]map[string]string // korisnik -> resurs -> pravo (za Access)
	members map[string][]string          // grupa -> clanovi
	types   map[string]string            // resurs -> FOLDER/FILE
	err     error
}

func newFakeShareRepo() *fakeShareRepo {
	return &fakeShareRepo{
		owners: map[string]string{}, groups: map[string]string{},
		shares: map[string]model.Share{}, access: map[string]map[string]string{},
		members: map[string][]string{}, types: map[string]string{},
	}
}

func key(resourceID, granteeType, granteeID string) string {
	return resourceID + "|" + granteeType + "|" + granteeID
}

func (f *fakeShareRepo) Grant(_ context.Context, s model.Share) (model.GrantResult, bool, error) {
	if f.err != nil {
		return model.GrantResult{}, false, f.err
	}
	if f.owners[s.ResourceID] != s.GrantedBy {
		return model.GrantResult{}, false, nil
	}
	if s.GranteeType == model.GranteeGroup && f.groups[s.GranteeID] != s.GrantedBy {
		return model.GrantResult{}, false, nil
	}
	k := key(s.ResourceID, s.GranteeType, s.GranteeID)
	before := f.shares[k].Permission
	s.GrantedAt = time.Now()
	f.shares[k] = s
	res := model.GrantResult{Share: s, PreviousPermission: before}
	if s.GranteeType == model.GranteeGroup {
		res.Share.GroupName = "Tim"
		res.Members = f.members[s.GranteeID]
	}
	return res, true, nil
}

func (f *fakeShareRepo) Revoke(_ context.Context, resourceID, ownerID, granteeType, granteeID string) (model.Revoked, bool, error) {
	k := key(resourceID, granteeType, granteeID)
	if _, ok := f.shares[k]; !ok || f.owners[resourceID] != ownerID {
		return model.Revoked{}, false, f.err
	}
	delete(f.shares, k)
	members := []string{granteeID}
	if granteeType == model.GranteeGroup {
		members = f.members[granteeID]
	}
	return model.Revoked{ResourceType: f.types[resourceID], Members: members}, true, f.err
}

func (f *fakeShareRepo) Access(_ context.Context, userID, resourceID string) (model.Access, bool, error) {
	owner, ok := f.owners[resourceID]
	if !ok {
		return model.Access{}, false, f.err
	}
	return model.Access{IsOwner: owner == userID, Permission: f.access[userID][resourceID]}, true, f.err
}

func (f *fakeShareRepo) SharedWithMe(_ context.Context, userID string) ([]model.SharedResource, error) {
	var out []model.SharedResource
	for _, s := range f.shares {
		if s.GranteeType == model.GranteeUser && s.GranteeID == userID {
			out = append(out, model.SharedResource{Resource: model.Resource{ID: s.ResourceID}, Permission: s.Permission})
		}
	}
	return out, f.err
}

func (f *fakeShareRepo) SharesOf(_ context.Context, resourceID, ownerID string) ([]model.Share, error) {
	out := []model.Share{}
	if f.owners[resourceID] != ownerID {
		return out, f.err
	}
	for _, s := range f.shares {
		if s.ResourceID == resourceID {
			out = append(out, s)
		}
	}
	return out, f.err
}

// fakeGraphResources upisuje resurs i u lazni graf deljenja (vlasnik resursa).
type fakeGraphResources struct{ repo *fakeShareRepo }

func (f fakeGraphResources) UpsertResource(_ context.Context, r model.Resource) error {
	f.repo.owners[r.ID] = r.OwnerID
	f.repo.types[r.ID] = r.Type
	return nil
}

type sharesFixture struct {
	s      *Shares
	repo   *fakeShareRepo
	files  *fakeSource
	lookup *fakeLookup
}

func newSharesFixture() sharesFixture {
	repo := newFakeShareRepo()
	files := &fakeSource{items: map[string]model.Resource{
		"f1":   {ID: "f1", Type: model.ResourceFolder, OwnerID: "ana", Name: "Fakultet", ParentID: "root"},
		"cv":   {ID: "cv", Type: model.ResourceFile, OwnerID: "ana", Name: "cv.pdf", ParentID: "root"},
		"root": {ID: "root", Type: model.ResourceFolder, OwnerID: "ana", Name: "root"},
		"mf":   {ID: "mf", Type: model.ResourceFolder, OwnerID: "marko", Name: "Markov", ParentID: "mroot"},
	}}
	lookup := &fakeLookup{ids: map[string]string{"marko@example.com": "marko", "ana@example.com": "ana"}}
	resources := NewResources(files, fakeGraphResources{repo}, errSourceNotFound)
	repo.groups["tim"] = "ana"
	repo.groups["markova-grupa"] = "marko"
	return sharesFixture{s: NewShares(repo, resources, lookup), repo: repo, files: files, lookup: lookup}
}

func TestGrantByEmailAndChangePermission(t *testing.T) {
	f := newSharesFixture()
	res, err := f.s.Grant(ctx, "ana", "f1", Target{Email: " marko@example.com "}, "read")
	if err != nil {
		t.Fatal(err)
	}
	if res.Share.GranteeType != model.GranteeUser || res.Share.GranteeID != "marko" || res.Share.Permission != model.PermissionRead ||
		res.Share.GrantedBy != "ana" || !res.Changed() {
		t.Fatalf("deljenje = %+v", res)
	}
	// Isto deljenje ponovo: nista se ne menja (bez novog dogadjaja u T-37.3).
	res, _ = f.s.Grant(ctx, "ana", "f1", Target{Email: "marko@example.com"}, "READ")
	if res.Changed() {
		t.Errorf("ponovljeno deljenje ne treba da bude promena: %+v", res)
	}
	// Promena prava.
	res, err = f.s.Grant(ctx, "ana", "f1", Target{UserID: "marko"}, "WRITE")
	if err != nil || res.PreviousPermission != model.PermissionRead || res.Share.Permission != model.PermissionWrite {
		t.Errorf("promena prava: %+v, err = %v", res, err)
	}
	if len(f.repo.shares) != 1 {
		t.Errorf("deljenja = %d, ocekivano 1 (bez duplikata)", len(f.repo.shares))
	}
}

func TestGrantToGroup(t *testing.T) {
	f := newSharesFixture()
	res, err := f.s.Grant(ctx, "ana", "cv", Target{GroupID: "tim"}, "READ")
	if err != nil || res.Share.GranteeType != model.GranteeGroup || res.Share.GranteeID != "tim" {
		t.Fatalf("deljenje sa grupom: %+v, err = %v", res, err)
	}
	// Tudja ili nepostojeca grupa.
	for _, g := range []string{"markova-grupa", "nema"} {
		if _, err := f.s.Grant(ctx, "ana", "cv", Target{GroupID: g}, "READ"); !errors.Is(err, ErrGroupNotFound) {
			t.Errorf("grupa %q: %v", g, err)
		}
	}
	if f.lookup.calls != 0 {
		t.Errorf("deljenje sa grupom ne treba da zove Users servis")
	}
}

func TestOnlyOwnerShares(t *testing.T) {
	f := newSharesFixture()
	// Marko nema pristup Aninom folderu: isti odgovor kao za nepostojeci.
	if _, err := f.s.Grant(ctx, "marko", "f1", Target{Email: "x@example.com"}, "READ"); !errors.Is(err, ErrResourceNotFound) {
		t.Errorf("stranac deli: %v", err)
	}
	// Marko ima WRITE na folderu, ali ga i dalje ne sme deliti dalje.
	f.repo.access["marko"] = map[string]string{"f1": model.PermissionWrite}
	if _, err := f.s.Grant(ctx, "marko", "f1", Target{Email: "x@example.com"}, "READ"); !errors.Is(err, ErrNotOwner) {
		t.Errorf("korisnik sa WRITE deli: %v", err)
	}
	// Mejl se nije trazio pre provere vlasnistva.
	if f.lookup.calls != 0 {
		t.Errorf("Users pozvan %d puta pre provere vlasnistva", f.lookup.calls)
	}
	if len(f.repo.shares) != 0 {
		t.Errorf("upisano deljenje: %+v", f.repo.shares)
	}
}

func TestGrantValidation(t *testing.T) {
	f := newSharesFixture()
	cases := []struct {
		name       string
		owner, res string
		to         Target
		perm       string
		want       error
	}{
		{"pogresno pravo", "ana", "f1", Target{UserID: "marko"}, "ADMIN", ErrInvalidPermission},
		{"bez primaoca", "ana", "f1", Target{}, "READ", ErrInvalidGrantee},
		{"dva primaoca", "ana", "f1", Target{UserID: "marko", GroupID: "tim"}, "READ", ErrInvalidGrantee},
		{"samom sebi po ID-ju", "ana", "f1", Target{UserID: "ana"}, "READ", ErrInvalidGrantee},
		{"samom sebi po mejlu", "ana", "f1", Target{Email: "ana@example.com"}, "READ", ErrInvalidGrantee},
		{"koreni folder", "ana", "root", Target{UserID: "marko"}, "READ", ErrCannotShareRoot},
		{"nepostojeci resurs", "ana", "nema", Target{UserID: "marko"}, "READ", ErrResourceNotFound},
		{"bez korisnika", " ", "f1", Target{UserID: "marko"}, "READ", ErrMissingUser},
		{"nepoznat mejl", "ana", "f1", Target{Email: "niko@example.com"}, "READ", errLookupNotFound},
	}
	for _, c := range cases {
		if _, err := f.s.Grant(ctx, c.owner, c.res, c.to, c.perm); !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, ocekivano %v", c.name, err, c.want)
		}
	}
	if len(f.repo.shares) != 0 {
		t.Errorf("neispravno deljenje upisano: %+v", f.repo.shares)
	}
}

func TestGrantFilesUnavailable(t *testing.T) {
	f := newSharesFixture()
	down := errors.New("files ne radi")
	f.files.err = down
	if _, err := f.s.Grant(ctx, "ana", "f1", Target{UserID: "marko"}, "READ"); !errors.Is(err, down) {
		t.Errorf("err = %v", err)
	}
}

func TestRevoke(t *testing.T) {
	f := newSharesFixture()
	_, _ = f.s.Grant(ctx, "ana", "f1", Target{UserID: "marko"}, "READ")
	_, _ = f.s.Grant(ctx, "ana", "f1", Target{GroupID: "tim"}, "WRITE")

	// Ko nije vlasnik dobija isto sto i za nepostojece deljenje.
	if err := f.s.Revoke(ctx, "marko", "f1", model.GranteeUser, "marko"); !errors.Is(err, ErrShareNotFound) {
		t.Errorf("primalac ukida sebi: %v", err)
	}
	if err := f.s.Revoke(ctx, "ana", "f1", model.GranteeUser, "marko"); err != nil {
		t.Fatal(err)
	}
	if err := f.s.Revoke(ctx, "ana", "f1", model.GranteeUser, "marko"); !errors.Is(err, ErrShareNotFound) {
		t.Errorf("ponovno ukidanje: %v", err)
	}
	// Grupa i korisnik sa istim ID-jem su razliciti primaoci.
	if err := f.s.Revoke(ctx, "ana", "f1", model.GranteeUser, "tim"); !errors.Is(err, ErrShareNotFound) {
		t.Errorf("pogresan tip primaoca: %v", err)
	}
	if err := f.s.Revoke(ctx, "ana", "f1", model.GranteeGroup, "tim"); err != nil {
		t.Errorf("ukidanje grupi: %v", err)
	}
	if err := f.s.Revoke(ctx, "ana", "f1", "ADMIN", "tim"); !errors.Is(err, ErrInvalidGrantee) {
		t.Errorf("nepoznat tip: %v", err)
	}
	if f.files.calls > 2 {
		t.Errorf("ukidanje ne treba da zove Files (pozvano %d puta ukupno)", f.files.calls)
	}
}

func TestSharesOfOnlyForOwner(t *testing.T) {
	f := newSharesFixture()
	_, _ = f.s.Grant(ctx, "ana", "f1", Target{UserID: "marko"}, "READ")
	list, err := f.s.SharesOf(ctx, "ana", "f1")
	if err != nil || len(list) != 1 {
		t.Fatalf("vlasnik: %+v, err = %v", list, err)
	}
	list, err = f.s.SharesOf(ctx, "marko", "f1")
	if err != nil || len(list) != 0 {
		t.Errorf("tudji resurs treba da da praznu listu: %+v, err = %v", list, err)
	}
	if list, err := f.s.SharesOf(ctx, "ana", strings.Repeat("x", 200)); err != nil || len(list) != 0 {
		t.Errorf("predugacak ID: %+v, %v", list, err)
	}
}

func TestListSharesOnlyForOwner(t *testing.T) {
	f := newSharesFixture()
	// Vlasnik vidi listu i za resurs koji jos nije u grafu (provera preko Files-a).
	list, err := f.s.ListShares(ctx, "ana", "cv")
	if err != nil || len(list) != 0 || f.files.calls != 1 {
		t.Fatalf("nedeljen resurs: %+v, err = %v, Files pozvan %d puta", list, err, f.files.calls)
	}
	_, _ = f.s.Grant(ctx, "ana", "f1", Target{UserID: "marko"}, "READ")
	calls := f.files.calls
	if list, err = f.s.ListShares(ctx, "ana", "f1"); err != nil || len(list) != 1 || f.files.calls != calls {
		t.Errorf("vlasnik: %+v, err = %v (resurs u grafu ne treba da zove Files)", list, err)
	}
	f.repo.access["marko"] = map[string]string{"f1": model.PermissionRead}
	if _, err := f.s.ListShares(ctx, "marko", "f1"); !errors.Is(err, ErrNotOwner) {
		t.Errorf("korisnik kome je podeljeno: %v, ocekivano ErrNotOwner", err)
	}
	if _, err := f.s.ListShares(ctx, "zoran", "f1"); !errors.Is(err, ErrResourceNotFound) {
		t.Errorf("stranac: %v, ocekivano ErrResourceNotFound", err)
	}
	if _, err := f.s.ListShares(ctx, "ana", "nema"); !errors.Is(err, ErrResourceNotFound) {
		t.Errorf("nepostojeci resurs: %v", err)
	}
	if _, err := f.s.ListShares(ctx, "", "f1"); !errors.Is(err, ErrMissingUser) {
		t.Errorf("bez korisnika: %v", err)
	}
}

func TestAccessAndSharedWithMe(t *testing.T) {
	f := newSharesFixture()
	_, _ = f.s.Grant(ctx, "ana", "f1", Target{UserID: "marko"}, "READ")
	f.repo.access["marko"] = map[string]string{"f1": model.PermissionRead}

	a, err := f.s.Access(ctx, "marko", "f1")
	if err != nil || a.IsOwner || a.Permission != model.PermissionRead {
		t.Errorf("marko: %+v, %v", a, err)
	}
	if a, _ := f.s.Access(ctx, "ana", "f1"); !a.IsOwner {
		t.Errorf("ana je vlasnik: %+v", a)
	}
	if a, err := f.s.Access(ctx, "zoran", "nikad-deljen"); err != nil || a.IsOwner || a.Permission != "" {
		t.Errorf("nepoznat resurs: %+v, %v", a, err)
	}
	list, err := f.s.SharedWithMe(ctx, "marko")
	if err != nil || len(list) != 1 || list[0].ID != "f1" {
		t.Errorf("podeljeno sa markom: %+v, %v", list, err)
	}
	if _, err := f.s.SharedWithMe(ctx, ""); !errors.Is(err, ErrMissingUser) {
		t.Errorf("bez korisnika: %v", err)
	}
}
