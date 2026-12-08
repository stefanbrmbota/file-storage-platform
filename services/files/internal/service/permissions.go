package service

import (
	"context"
	"log/slog"

	"github.com/stefanbrmbota/file-storage-platform/pkg/seclog"
	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/model"
)

// Akcije nad tuđim resursom koje se beleže kao access_denied (US-70).
const (
	actionRead       = "read"        // sadržaj foldera
	actionDownload   = "download"    // preuzimanje datoteke
	actionRename     = "rename"      // izmena naziva foldera ili datoteke
	actionCreate     = "create"      // pravljenje foldera u tuđem folderu
	actionUpload     = "upload"      // otpremanje u tuđi folder
	actionNewVersion = "new_version" // nova verzija tuđe datoteke
)

// canWrite odlučuje da li korisnik sme da upisuje sadržaj u folder (US-65).
// Za sada pravo upisa ima samo vlasnik; deljenje sa pravom upisa dolazi sa
// Sharing servisom i tada se proverava ovde, na jednom mestu.
func canWrite(userID, ownerID string) bool {
	return userID != "" && userID == ownerID
}

// logAccessDenied beleži pokušaj pristupa tuđem resursu (US-70, event
// access_denied). Klijent za takav resurs dobija isto što i za nepostojeći
// (404), pa se pokušaj vidi samo u logu. U log idu korisnik, vrsta i ID resursa
// i akcija; ne ide ime resursa ni sadržaj.
func logAccessDenied(action, resourceType, resourceID, userID string) {
	msg := "pristup tuđem resursu odbijen"
	switch action {
	case actionUpload:
		msg = "otpremanje odbijeno: korisnik nema pravo upisa u folder"
	case actionNewVersion:
		msg = "nova verzija odbijena: korisnik nema pravo upisa u datoteku"
	}
	seclog.Warn(slog.Default(), seclog.AccessDenied, msg,
		"reason", "not_owner",
		"action", action,
		"resourceType", resourceType,
		"resourceId", seclog.Sanitize(resourceID, 128),
		"userId", seclog.Sanitize(userID, 128),
	)
}

// uploadTarget vraća folder u koji korisnik otprema datoteku i proverava da
// li sme da piše u njega. Tuđi folder se klijentu prijavljuje kao nepostojeći
// (ne otkriva se da postoji), ali se pokušaj beleži u log (ownFolder).
func (s *FolderService) uploadTarget(ctx context.Context, userID, folderID string) (*model.Folder, error) {
	return s.ownFolder(ctx, userID, folderID, actionUpload)
}

// checkFileWrite proverava da li korisnik sme da otpremi novu verziju
// datoteke. Kao i za folder, tuđa datoteka izgleda kao nepostojeća.
func checkFileWrite(userID string, file *model.File) error {
	if !canWrite(userID, file.OwnerID) {
		logAccessDenied(actionNewVersion, "file", file.ID, userID)
		return ErrFileNotFound
	}
	return nil
}
