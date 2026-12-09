package service

import (
	"context"
	"errors"
	"strings"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

var (
	// ErrInvalidPermission znaci da pravo nije READ ni WRITE.
	ErrInvalidPermission = errors.New("service: pravo mora biti READ ili WRITE")
	// ErrInvalidGrantee znaci da primalac nije zadat tacno jednom (korisnik,
	// mejl ili grupa) ili je to sam vlasnik.
	ErrInvalidGrantee = errors.New("service: neispravan primalac")
	// ErrNotOwner znaci da korisnik ima pristup resursu (podeljen mu je), ali
	// nije vlasnik; deliti moze samo vlasnik (design 2.3).
	ErrNotOwner = errors.New("service: samo vlasnik deli resurs")
	// ErrCannotShareRoot znaci da se koreni folder ne deli (to bi bilo sve).
	ErrCannotShareRoot = errors.New("service: koreni folder se ne deli")
	// ErrGroupNotFound znaci da vlasnik nema grupu sa tim ID-jem.
	ErrGroupNotFound = errors.New("service: grupa ne postoji")
	// ErrShareNotFound znaci da takvo deljenje ne postoji.
	ErrShareNotFound = errors.New("service: deljenje ne postoji")
)

// ShareRepository je pristup deljenjima u grafu (repository.Store).
type ShareRepository interface {
	Grant(ctx context.Context, s model.Share) (model.GrantResult, bool, error)
	Revoke(ctx context.Context, resourceID, ownerID, granteeType, granteeID string) (model.Revoked, bool, error)
	Access(ctx context.Context, userID, resourceID string) (model.Access, bool, error)
	SharedWithMe(ctx context.Context, userID string) ([]model.SharedResource, error)
	SharesOf(ctx context.Context, resourceID, ownerID string) ([]model.Share, error)
}

// Target je kome se deli: tacno jedno od UserID, Email ili GroupID.
type Target struct {
	UserID  string
	Email   string
	GroupID string
}

// Shares su pravila deljenja (US-37, T-37.2, design 2.3).
type Shares struct {
	repo      ShareRepository
	resources *Resources
	users     UserLookup
	events    EventPublisher // nil: broker nije podesen (WithEvents)
}

// NewShares pravi servis. resources pitaju Files za vlasnika resursa (S8), a
// users pronalaze primaoca po mejlu (S4).
func NewShares(repo ShareRepository, resources *Resources, users UserLookup) *Shares {
	return &Shares{repo: repo, resources: resources, users: users}
}

// Grant deli resurs sa korisnikom ili grupom, ili menja pravo postojecem
// deljenju. Deli samo vlasnik: vlasnistvo se proverava u Files servisu (S8)
// PRE pronalazenja primaoca po mejlu, da neko ko nije vlasnik ne moze da
// proveri da li mejl ima nalog. Greske Files i Users servisa (nedostupan,
// nepoznat mejl) se vracaju neizmenjene.
func (s *Shares) Grant(ctx context.Context, ownerID, resourceID string, to Target, permission string) (model.GrantResult, error) {
	ownerID, err := checkID(ownerID, ErrMissingUser)
	if err != nil {
		return model.GrantResult{}, err
	}
	permission, err = normalizePermission(permission)
	if err != nil {
		return model.GrantResult{}, err
	}
	to = Target{UserID: strings.TrimSpace(to.UserID), Email: strings.TrimSpace(to.Email), GroupID: strings.TrimSpace(to.GroupID)}
	granteeType, err := to.kind()
	if err != nil {
		return model.GrantResult{}, err
	}

	res, err := s.resources.Ensure(ctx, resourceID)
	if err != nil {
		return model.GrantResult{}, err
	}
	if res.OwnerID != ownerID {
		return model.GrantResult{}, s.notOwnerError(ctx, ownerID, res.ID)
	}
	if res.Type == model.ResourceFolder && res.ParentID == "" {
		return model.GrantResult{}, ErrCannotShareRoot
	}

	granteeID, err := s.granteeID(ctx, to)
	if err != nil {
		return model.GrantResult{}, err
	}
	if granteeType == model.GranteeUser && granteeID == ownerID {
		return model.GrantResult{}, ErrInvalidGrantee // vlasnik vec ima sva prava
	}

	result, ok, err := s.repo.Grant(ctx, model.Share{
		ResourceID: res.ID, GranteeType: granteeType, GranteeID: granteeID,
		Email: strings.ToLower(to.Email), Permission: permission, GrantedBy: ownerID,
	})
	if err != nil {
		return model.GrantResult{}, err
	}
	if !ok {
		if granteeType == model.GranteeGroup {
			return model.GrantResult{}, ErrGroupNotFound
		}
		return model.GrantResult{}, ErrResourceNotFound // resurs nestao u medjuvremenu
	}
	s.emitGranted(ctx, res, result)
	return result, nil
}

// Revoke ukida deljenje sa korisnikom (granteeType USER) ili grupom (GROUP).
// Ne pita Files: deljenje se moze ukinuti i za resurs koji je u medjuvremenu
// obrisan. Ko nije vlasnik dobija ErrShareNotFound, isto kao za nepostojece.
func (s *Shares) Revoke(ctx context.Context, ownerID, resourceID, granteeType, granteeID string) error {
	ownerID, err := checkID(ownerID, ErrMissingUser)
	if err != nil {
		return err
	}
	if granteeType != model.GranteeUser && granteeType != model.GranteeGroup {
		return ErrInvalidGrantee
	}
	resourceID, err = checkID(resourceID, ErrShareNotFound)
	if err != nil {
		return err
	}
	granteeID, err = checkID(granteeID, ErrShareNotFound)
	if err != nil {
		return err
	}
	revoked, removed, err := s.repo.Revoke(ctx, resourceID, ownerID, granteeType, granteeID)
	if err != nil {
		return err
	}
	if !removed {
		return ErrShareNotFound
	}
	s.emitRevoked(ctx, ownerID, resourceID, model.Share{GranteeType: granteeType, GranteeID: granteeID}, revoked)
	return nil
}

// Access vraca pravo korisnika nad resursom: vlasnik, ili najjace pravo
// direktno, preko grupe ili nasledjeno od foldera iznad (design 2.3). Resurs
// koji nije u grafu nikad nije deljen, pa korisnik nema pravo.
func (s *Shares) Access(ctx context.Context, userID, resourceID string) (model.Access, error) {
	userID, err := checkID(userID, ErrMissingUser)
	if err != nil {
		return model.Access{}, err
	}
	resourceID, err = checkID(resourceID, ErrResourceNotFound)
	if err != nil {
		return model.Access{}, nil
	}
	a, _, err := s.repo.Access(ctx, userID, resourceID)
	return a, err
}

// SharedWithMe vraca resurse koje su drugi podelili sa korisnikom.
func (s *Shares) SharedWithMe(ctx context.Context, userID string) ([]model.SharedResource, error) {
	userID, err := checkID(userID, ErrMissingUser)
	if err != nil {
		return nil, err
	}
	return s.repo.SharedWithMe(ctx, userID)
}

// SharesOf vraca s kim je resurs podeljen; vidi samo vlasnik. Za tudj ili
// nikad deljen resurs lista je prazna (ne otkriva se da li resurs postoji).
// ListShares je lista deljenja za vlasnika (GET /shares/{resourceId}). Za
// razliku od SharesOf, ne-vlasnik dobija gresku: ErrNotOwner ako resurs vidi
// (podeljen mu je), inace ErrResourceNotFound (ne otkriva se da postoji).
// Resurs koji jos nije u grafu (nikad deljen) proverava se preko Files-a.
func (s *Shares) ListShares(ctx context.Context, userID, resourceID string) ([]model.Share, error) {
	userID, err := checkID(userID, ErrMissingUser)
	if err != nil {
		return nil, err
	}
	resourceID, err = checkID(resourceID, ErrResourceNotFound)
	if err != nil {
		return nil, err
	}
	a, _, err := s.repo.Access(ctx, userID, resourceID)
	if err != nil {
		return nil, err
	}
	if !a.IsOwner {
		res, err := s.resources.Ensure(ctx, resourceID)
		if err != nil {
			return nil, err
		}
		if res.OwnerID != userID {
			return nil, s.notOwnerError(ctx, userID, res.ID)
		}
	}
	return s.repo.SharesOf(ctx, resourceID, userID)
}

// SharesOf je lista deljenja za interni poziv Files-a (S7): za resurs koji
// nije deljen ili ownerId nije vlasnik vraca praznu listu.
func (s *Shares) SharesOf(ctx context.Context, ownerID, resourceID string) ([]model.Share, error) {
	ownerID, err := checkID(ownerID, ErrMissingUser)
	if err != nil {
		return nil, err
	}
	resourceID, err = checkID(resourceID, ErrResourceNotFound)
	if err != nil {
		return []model.Share{}, nil
	}
	return s.repo.SharesOf(ctx, resourceID, ownerID)
}

// notOwnerError: ko ima pristup resursu dobija ErrNotOwner, a ostali isti
// odgovor kao za nepostojeci resurs, da se ne otkrije tudj resurs.
func (s *Shares) notOwnerError(ctx context.Context, userID, resourceID string) error {
	a, _, err := s.repo.Access(ctx, userID, resourceID)
	if err != nil {
		return err
	}
	if a.Permission != "" {
		return ErrNotOwner
	}
	return ErrResourceNotFound
}

// granteeID vraca ID primaoca; mejl se pretvara u ID preko Users servisa.
func (s *Shares) granteeID(ctx context.Context, to Target) (string, error) {
	switch {
	case to.UserID != "":
		return checkID(to.UserID, ErrInvalidGrantee)
	case to.GroupID != "":
		return checkID(to.GroupID, ErrGroupNotFound)
	default:
		if s.users == nil {
			return "", errors.New("service: pronalazenje korisnika nije podeseno")
		}
		return s.users.LookupByEmail(ctx, to.Email)
	}
}

// kind proverava da je zadat tacno jedan primalac (polja su vec bez
// razmaka) i vraca njegov tip.
func (t Target) kind() (string, error) {
	n := 0
	for _, v := range []string{t.UserID, t.Email, t.GroupID} {
		if v != "" {
			n++
		}
	}
	switch {
	case n != 1:
		return "", ErrInvalidGrantee
	case t.GroupID != "":
		return model.GranteeGroup, nil
	default:
		return model.GranteeUser, nil
	}
}

func normalizePermission(p string) (string, error) {
	switch strings.ToUpper(strings.TrimSpace(p)) {
	case model.PermissionRead:
		return model.PermissionRead, nil
	case model.PermissionWrite:
		return model.PermissionWrite, nil
	}
	return "", ErrInvalidPermission
}
