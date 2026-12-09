package handler

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/service"
)

// GET /internal/resources/{id}  ->  200 {"id", "type", "ownerId", "name", "parentId"?}
// Poziva ga Sharing pre deljenja (US-37, T-37.1, design 5.4 S8), da sazna
// vlasnika, ime i tip resursa. 404 ako ne postoji ni folder ni datoteka.
func (h *Handler) internalResource(w http.ResponseWriter, r *http.Request) {
	res, err := h.folders.Resource(r.Context(), r.PathValue("id"))
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, res)
	case errors.Is(err, service.ErrInvalidID):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, service.ErrResourceNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	default:
		slog.Error("internal resource lookup failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal error")
	}
}
