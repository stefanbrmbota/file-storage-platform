package handler

import (
	"log/slog"
	"net/http"

	"github.com/stefanbrmbota/file-storage-platform/pkg/seclog"
)

// Bezbednosni dogadjaji (US-70). Zapisi idu na podrazumevani logger (slog.Default),
// kao i ostali zapisi servisa. U njih nikad ne ulaze tokeni, lozinke, OTP ni
// query string: samo razlog, IP, metoda, putanja i (ako je poznat) ID korisnika.

// logTokenRejected beleži odbijen token: nevažeći, istekao ili nedostajući token
// korisnika, pogrešan interni token ili nevažeći link za reset lozinke.
func logTokenRejected(r *http.Request, reason, userID string) {
	seclog.Warn(slog.Default(), seclog.TokenRejected, "token odbijen", securityArgs(r, reason, userID)...)
}

// logAccessDenied beleži zahtev koji je kontrola pristupa odbila (uloga, pogrešna
// trenutna lozinka pri promeni lozinke).
func logAccessDenied(r *http.Request, reason, userID string) {
	seclog.Warn(slog.Default(), seclog.AccessDenied, "pristup odbijen", securityArgs(r, reason, userID)...)
}

// logAdminAction beleži administratorsku aktivnost (pregled); odluke o kvoti
// loguje servis istom porukom.
func logAdminAction(r *http.Request, action, adminID string) {
	seclog.Info(slog.Default(), seclog.AdminAction, "administratorska aktivnost",
		"action", action,
		"adminId", seclog.Sanitize(adminID, maxUserIDLen),
		"ip", clientIP(r),
	)
}

func securityArgs(r *http.Request, reason, userID string) []any {
	args := []any{
		"reason", reason,
		"ip", clientIP(r),
		"method", r.Method,
		"path", seclog.Path(r),
	}
	if userID != "" {
		args = append(args, "userId", seclog.Sanitize(userID, maxUserIDLen))
	}
	return args
}
