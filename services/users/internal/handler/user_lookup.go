package handler

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/services/users/internal/service"
)

const (
	maxLookupBody = 1 << 10 // telo je {"email": "..."}
	lookupTimeout = 5 * time.Second
)

// UserLookuper pronalazi korisnika po mejlu.
type UserLookuper interface {
	LookupByEmail(ctx context.Context, email string) (service.UserLookup, error)
}

type userLookupRequest struct {
	Email string `json:"email"`
}

// UserLookupHandler obradjuje POST /internal/users/lookup (S4, samo interna
// mreza, iza X-Internal-Token): {"email"} -> {"id", "active"}. Mejl ide u telo,
// ne u URL, jer URL-ovi zavrsavaju u logovima; zato se ni ne loguje.
// Odgovori: 200 pronadjen, 400 neispravan zahtev, 404 nepoznat mejl, 503 greska baze.
func UserLookupHandler(l UserLookuper) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, maxLookupBody)
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()

		var req userLookupRequest
		if err := dec.Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "neispravan zahtev: telo mora biti JSON sa poljem email")
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), lookupTimeout)
		defer cancel()

		res, err := l.LookupByEmail(ctx, req.Email)
		switch {
		case err == nil:
			setJSONHeaders(w)
			_ = json.NewEncoder(w).Encode(res)
		case errors.Is(err, service.ErrInvalidEmail):
			writeError(w, http.StatusBadRequest, "neispravan email")
		case errors.Is(err, service.ErrUserNotFound):
			writeError(w, http.StatusNotFound, "korisnik nije pronadjen")
		default:
			slog.Error("pronalazenje korisnika po mejlu nije uspelo", "err", err)
			writeError(w, http.StatusServiceUnavailable, "servis trenutno nije dostupan")
		}
	}
}
