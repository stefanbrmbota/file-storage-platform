package handler

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strings"

	"github.com/stefanbrmbota/file-storage-platform/pkg/seclog"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/client"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// MinInternalTokenLen je ista granica kao u ostalim servisima.
const MinInternalTokenLen = 32

// RequireInternalToken propusta samo zahteve sa ispravnim X-Internal-Token
// (interne rute, design 5.4). Ako tajna nije podesena ili je prekratka, odbija
// sve (fail closed). Poredi se SHA-256 u konstantnom vremenu, a vrednost
// zaglavlja se nikad ne loguje (US-70).
func RequireInternalToken(token string, next http.Handler) http.Handler {
	want := sha256.Sum256([]byte(token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		supplied := r.Header.Get(client.InternalTokenHeader)
		got := sha256.Sum256([]byte(supplied))
		if len(token) < MinInternalTokenLen || subtle.ConstantTimeCompare(got[:], want[:]) != 1 {
			reason := "invalid_internal_token"
			switch {
			case len(token) < MinInternalTokenLen:
				reason = "internal_token_not_configured"
			case supplied == "":
				reason = "missing_internal_token"
			}
			seclog.Warn(slog.Default(), seclog.TokenRejected, "token odbijen",
				"reason", reason, "ip", seclog.ClientIP(r), "method", r.Method, "path", seclog.Path(r))
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// ShareLister daje s kim je resurs podeljen (service.Shares.SharesOf).
type ShareLister interface {
	SharesOf(ctx context.Context, ownerID, resourceID string) ([]model.Share, error)
}

// internalShare je stavka odgovora S7; Files cita granteeId i permission.
type internalShare struct {
	GranteeID   string `json:"granteeId"`
	GranteeType string `json:"granteeType"`
	Permission  string `json:"permission"`
	GroupName   string `json:"groupName,omitempty"`
}

// RegisterInternal registruje interne rute (samo za druge servise, iza
// X-Internal-Token; gateway ih ne prosledjuje):
//
//	GET /internal/resources/{id}/shares?ownerId=  -> 200 {"shares": [{"granteeId", "granteeType", "permission"}]}
//
// Poziva ga Files pri prikazu sadrzaja foldera (S7, US-50). Za resurs koji nije
// deljen (ili ownerId nije vlasnik) lista je prazna. Mejlovi se ne vracaju.
func RegisterInternal(mux *http.ServeMux, s ShareLister, token string) {
	mux.Handle("GET /internal/resources/{id}/shares", RequireInternalToken(token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ownerID := strings.TrimSpace(r.URL.Query().Get("ownerId"))
		if ownerID == "" {
			writeError(w, http.StatusBadRequest, "ownerId je obavezan")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), shareTimeout)
		defer cancel()

		shares, err := s.SharesOf(ctx, ownerID, r.PathValue("id"))
		if err != nil {
			slog.Error("interna lista deljenja nije uspela", "err", err)
			writeError(w, http.StatusInternalServerError, "interna greska")
			return
		}
		out := make([]internalShare, 0, len(shares))
		for _, sh := range shares {
			out = append(out, internalShare{GranteeID: sh.GranteeID, GranteeType: sh.GranteeType, Permission: sh.Permission, GroupName: sh.GroupName})
		}
		writeNoStore(w, http.StatusOK, map[string]any{"shares": out})
	})))
}
