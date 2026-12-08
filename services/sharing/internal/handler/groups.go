package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/client"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/service"
)

const (
	// headerUserID nosi ID prijavljenog korisnika; postavlja ga gateway posle
	// provere tokena. Identitet nikad ne dolazi iz URL-a ni tela (US-62).
	headerUserID = "X-User-ID"
	// maxGroupBody ogranicava telo zahteva ({"name"} ili {"email"}).
	maxGroupBody = 1 << 10
	// groupTimeout je najduze trajanje jednog zahteva (baza + Users servis).
	groupTimeout = 10 * time.Second
)

// GroupService su operacije nad grupama (service.Groups).
type GroupService interface {
	Create(ctx context.Context, userID, name string) (model.Group, error)
	List(ctx context.Context, userID string) ([]model.Group, error)
	Get(ctx context.Context, userID, groupID string) (model.GroupDetails, error)
	AddMemberByEmail(ctx context.Context, userID, groupID, email string) (string, error)
	RemoveMember(ctx context.Context, userID, groupID, memberID string) error
}

// RegisterGroups registruje rute za grupe korisnika (US-36, T-36.4). Gateway
// ih prosledjuje sa /api/groups... bez prefiksa /api:
//
//	POST   /groups                           {"name"}  -> 201 grupa
//	GET    /groups                                     -> 200 {"groups": [...]}
//	GET    /groups/{groupId}                           -> 200 grupa sa clanovima
//	POST   /groups/{groupId}/members         {"email"} -> 201 {"userId"}
//	DELETE /groups/{groupId}/members/{userId}          -> 204
func RegisterGroups(mux *http.ServeMux, s GroupService) {
	mux.HandleFunc("POST /groups", createGroup(s))
	mux.HandleFunc("GET /groups", listGroups(s))
	mux.HandleFunc("GET /groups/{groupId}", getGroup(s))
	mux.HandleFunc("POST /groups/{groupId}/members", addMember(s))
	mux.HandleFunc("DELETE /groups/{groupId}/members/{userId}", removeMember(s))
}

func createGroup(s GroupService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := requireUser(w, r)
		if !ok {
			return
		}
		var req struct {
			Name string `json:"name"`
		}
		if !decodeBody(w, r, &req, "neispravan zahtev: telo mora biti JSON sa poljem name") {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), groupTimeout)
		defer cancel()

		g, err := s.Create(ctx, userID, req.Name)
		if err != nil {
			writeGroupError(w, err, "pravljenje grupe")
			return
		}
		writeNoStore(w, http.StatusCreated, g)
	}
}

func listGroups(s GroupService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := requireUser(w, r)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), groupTimeout)
		defer cancel()

		groups, err := s.List(ctx, userID)
		if err != nil {
			writeGroupError(w, err, "lista grupa")
			return
		}
		if groups == nil {
			groups = []model.Group{} // [] umesto null u JSON-u
		}
		writeNoStore(w, http.StatusOK, map[string]any{"groups": groups})
	}
}

func getGroup(s GroupService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := requireUser(w, r)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), groupTimeout)
		defer cancel()

		g, err := s.Get(ctx, userID, r.PathValue("groupId"))
		if err != nil {
			writeGroupError(w, err, "citanje grupe")
			return
		}
		if g.Members == nil {
			g.Members = []model.Member{}
		}
		writeNoStore(w, http.StatusOK, g)
	}
}

func addMember(s GroupService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := requireUser(w, r)
		if !ok {
			return
		}
		var req struct {
			Email string `json:"email"`
		}
		if !decodeBody(w, r, &req, "neispravan zahtev: telo mora biti JSON sa poljem email") {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), groupTimeout)
		defer cancel()

		memberID, err := s.AddMemberByEmail(ctx, userID, r.PathValue("groupId"), req.Email)
		if err != nil {
			writeGroupError(w, err, "dodavanje clana grupe")
			return
		}
		writeNoStore(w, http.StatusCreated, map[string]string{"userId": memberID})
	}
}

func removeMember(s GroupService) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		userID, ok := requireUser(w, r)
		if !ok {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), groupTimeout)
		defer cancel()

		if err := s.RemoveMember(ctx, userID, r.PathValue("groupId"), r.PathValue("userId")); err != nil {
			writeGroupError(w, err, "uklanjanje clana grupe")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// requireUser vraca ID prijavljenog korisnika iz X-User-ID, ili 401.
func requireUser(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := strings.TrimSpace(r.Header.Get(headerUserID))
	if id == "" || len(id) > 128 {
		writeError(w, http.StatusUnauthorized, "potrebna je prijava")
		return "", false
	}
	return id, true
}

// decodeBody cita JSON telo ogranicene velicine, bez nepoznatih polja.
func decodeBody(w http.ResponseWriter, r *http.Request, v any, msg string) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxGroupBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, msg)
		return false
	}
	return true
}

// writeGroupError prevodi gresku servisa u odgovor. Nepoznate greske idu samo
// u log (bez mejla i tela zahteva), a klijent dobija opstu poruku.
func writeGroupError(w http.ResponseWriter, err error, op string) {
	switch {
	case errors.Is(err, service.ErrMissingUser):
		writeError(w, http.StatusUnauthorized, "potrebna je prijava")
	case errors.Is(err, service.ErrInvalidName):
		writeError(w, http.StatusBadRequest, "naziv grupe mora imati od 1 do 100 znakova")
	case errors.Is(err, service.ErrInvalidMember):
		writeError(w, http.StatusBadRequest, "neispravan clan grupe")
	case errors.Is(err, client.ErrInvalidEmail):
		writeError(w, http.StatusBadRequest, "neispravan email")
	case errors.Is(err, service.ErrForbidden):
		writeError(w, http.StatusForbidden, "samo vlasnik menja clanove grupe")
	case errors.Is(err, service.ErrNotFound):
		writeError(w, http.StatusNotFound, "grupa nije pronadjena")
	case errors.Is(err, service.ErrMemberNotFound):
		writeError(w, http.StatusNotFound, "korisnik nije clan grupe")
	case errors.Is(err, client.ErrUserNotFound):
		writeError(w, http.StatusNotFound, "korisnik nije pronadjen")
	case errors.Is(err, client.ErrUsersUnavailable):
		slog.Warn(op+": users servis nije dostupan", "err", err)
		writeError(w, http.StatusServiceUnavailable, "servis trenutno nije dostupan")
	default:
		slog.Error(op+" nije uspelo", "err", err)
		writeError(w, http.StatusInternalServerError, "interna greska")
	}
}

func writeNoStore(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, v)
}
