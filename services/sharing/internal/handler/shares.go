package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/client"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/service"
)

const (
	// shareTimeout je najduze trajanje jednog zahteva (Files + Users + baza + broker).
	shareTimeout = 15 * time.Second
)

// ShareService su operacije deljenja (service.Shares).
type ShareService interface {
	Grant(ctx context.Context, ownerID, resourceID string, to service.Target, permission string) (model.GrantResult, error)
	Revoke(ctx context.Context, ownerID, resourceID, granteeType, granteeID string) error
	SharedWithMe(ctx context.Context, userID string) ([]model.SharedResource, error)
	ListShares(ctx context.Context, userID, resourceID string) ([]model.Share, error)
}

// RegisterShares registruje rute za deljenje (US-37, T-37.4). Gateway ih
// prosledjuje sa /api/shares... bez prefiksa /api:
//
//	POST   /shares  {"resourceId", "email" | "groupId", "permission"}  -> 201 novo / 200 izmena
//	DELETE /shares/{resourceId}/users/{userId}                         -> 204
//	DELETE /shares/{resourceId}/groups/{groupId}                       -> 204
//	GET    /shares/with-me                                             -> 200 {"items": [...]}
//	GET    /shares/{resourceId}                                        -> 200 {"shares": [...]} (samo vlasnik)
func RegisterShares(mux *http.ServeMux, s ShareService) {
	mux.HandleFunc("POST /shares", grantShare(s))
	mux.HandleFunc("DELETE /shares/{resourceId}/users/{userId}", revokeShare(s, model.GranteeUser, "userId"))
	mux.HandleFunc("DELETE /shares/{resourceId}/groups/{groupId}", revokeShare(s, model.GranteeGroup, "groupId"))
	mux.HandleFunc("GET /shares/with-me", sharedWithMe(s))
	mux.HandleFunc("GET /shares/{resourceId}", sharesOf(s))
}

type grantRequest struct {
	ResourceID string `json:"resourceId"`
	Email      string `json:"email"`
	GroupID    string `json:"groupId"`
	Permission string `json:"permission"`
}

func grantShare(s ShareService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := requireUser(w, r)
		if !ok {
			return
		}
		var req grantRequest
		if !decodeBody(w, r, &req, "neispravan zahtev: telo mora biti JSON sa poljima resourceId, email ili groupId, i permission") {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), shareTimeout)
		defer cancel()

		res, err := s.Grant(ctx, userID, req.ResourceID, service.Target{Email: req.Email, GroupID: req.GroupID}, req.Permission)
		if err != nil {
			writeShareError(w, err, "deljenje")
			return
		}
		status := http.StatusOK
		if res.PreviousPermission == "" {
			status = http.StatusCreated
		}
		writeNoStore(w, status, res.Share)
	}
}

func revokeShare(s ShareService, granteeType, param string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := requireUser(w, r)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), shareTimeout)
		defer cancel()

		if err := s.Revoke(ctx, userID, r.PathValue("resourceId"), granteeType, r.PathValue(param)); err != nil {
			writeShareError(w, err, "ukidanje deljenja")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

func sharedWithMe(s ShareService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := requireUser(w, r)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), shareTimeout)
		defer cancel()

		items, err := s.SharedWithMe(ctx, userID)
		if err != nil {
			writeShareError(w, err, "podeljeno sa mnom")
			return
		}
		if items == nil {
			items = []model.SharedResource{}
		}
		writeNoStore(w, http.StatusOK, map[string]any{"items": items})
	}
}

func sharesOf(s ShareService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := requireUser(w, r)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), shareTimeout)
		defer cancel()

		shares, err := s.ListShares(ctx, userID, r.PathValue("resourceId"))
		if err != nil {
			writeShareError(w, err, "lista deljenja")
			return
		}
		if shares == nil {
			shares = []model.Share{}
		}
		writeNoStore(w, http.StatusOK, map[string]any{"shares": shares})
	}
}

// writeShareError prevodi gresku servisa u odgovor. Nepoznate greske idu samo
// u log (bez mejla i tela zahteva), a klijent dobija opstu poruku.
func writeShareError(w http.ResponseWriter, err error, op string) {
	switch {
	case errors.Is(err, service.ErrMissingUser):
		writeError(w, http.StatusUnauthorized, "potrebna je prijava")
	case errors.Is(err, service.ErrInvalidPermission):
		writeError(w, http.StatusBadRequest, "pravo mora biti READ ili WRITE")
	case errors.Is(err, service.ErrInvalidGrantee):
		writeError(w, http.StatusBadRequest, "zadaj tacno jedno: mejl korisnika ili grupu (ne sebe)")
	case errors.Is(err, service.ErrCannotShareRoot):
		writeError(w, http.StatusBadRequest, "koreni folder se ne deli")
	case errors.Is(err, client.ErrInvalidEmail):
		writeError(w, http.StatusBadRequest, "neispravan email")
	case errors.Is(err, service.ErrNotOwner):
		writeError(w, http.StatusForbidden, "to moze samo vlasnik resursa")
	case errors.Is(err, service.ErrResourceNotFound):
		writeError(w, http.StatusNotFound, "resurs nije pronadjen")
	case errors.Is(err, service.ErrGroupNotFound):
		writeError(w, http.StatusNotFound, "grupa nije pronadjena")
	case errors.Is(err, client.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "korisnik nije pronadjen")
	case errors.Is(err, service.ErrShareNotFound):
		writeError(w, http.StatusNotFound, "deljenje nije pronadjeno")
	case errors.Is(err, client.ErrFilesUnavailable), errors.Is(err, client.ErrUsersUnavailable):
		slog.Warn(op+": drugi servis nije dostupan", "err", err)
		writeError(w, http.StatusServiceUnavailable, "servis trenutno nije dostupan")
	default:
		slog.Error(op+" nije uspelo", "err", err)
		writeError(w, http.StatusInternalServerError, "interna greska")
	}
}
