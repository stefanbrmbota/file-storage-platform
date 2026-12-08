package handler

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stefanbrmbota/file-storage-platform/services/users/internal/service"
)

// Mamac vrednosti (US-70): kroz sve tokove koji primaju tajne nijedna ne sme
// stići u log, ni kad zahtev uspe, ni kad ga servis odbije, ni kad padne.
const (
	decoyPassword = "Mamac-Lozinka-1!"
	decoyNewPass  = "Mamac-Nova-Lozinka-2@"
	decoyOTP      = "739155"
	decoyJWT      = "eyJhbGciOiJIUzI1NiJ9.mamac-payload.mamac-potpis"
	decoyLink     = "mamac-link-token-abcdef0123456789"
	decoyInternal = "mamac-interni-token-od-najmanje-32-znaka"
)

func TestSecretsNeverReachTheLog(t *testing.T) {
	errs := map[string]error{
		"uspeh":          nil,
		"odbijeno":       service.ErrInvalidCredentials,
		"nevazeci token": service.ErrInvalidAuthToken,
		"interna greska": errors.New("baza pala"),
	}
	for name, e := range errs {
		t.Run(name, func(t *testing.T) {
			buf := captureLog(t)

			doLogin(&fakeLogin{err: e}, `{"email":"ana@example.com","password":"`+decoyPassword+`"}`)
			doLoginVerify(&fakeFinisher{err: e}, `{"email":"ana@example.com","code":"`+decoyOTP+`"}`)
			doLogout(&fakeLogouter{err: e}, "Bearer "+decoyJWT)
			doChangePassword(&fakePasswordChanger{err: e},
				`{"currentPassword":"`+decoyPassword+`","newPassword":"`+decoyNewPass+`","newPasswordConfirm":"`+decoyNewPass+`"}`,
				map[string]string{"X-User-ID": "u1", "Authorization": "Bearer " + decoyJWT})
			post(PasswordResetConfirmHandler(&fakeResetter{err: e}), "/password-reset/confirm?token="+decoyLink,
				`{"token":"`+decoyLink+`","newPassword":"`+decoyNewPass+`","newPasswordConfirm":"`+decoyNewPass+`"}`)
			post(MagicLinkLoginHandler(&fakeMagicLoginer{err: e}), "/magic-link/login", `{"token":"`+decoyLink+`"}`)

			// Interni poziv sa pogresnim tokenom.
			mux := newInternalMux(t, &fakeReserver{}, &fakeReleaser{})
			postInternal(mux, "/internal/users/u1/quota/reserve", decoyInternal, true)

			// Zahtev odbijen zbog uloge, sa tokenom u zaglavlju.
			req := httptest.NewRequest(http.MethodGet, "/admin/users?token="+decoyJWT, nil)
			req.Header.Set("Authorization", "Bearer "+decoyJWT)
			RequireRole("ADMIN")(http.NotFoundHandler()).ServeHTTP(httptest.NewRecorder(), req)

			out := buf.String()
			for _, d := range []string{decoyPassword, decoyNewPass, decoyOTP, decoyJWT, decoyLink, decoyInternal} {
				if strings.Contains(out, d) {
					t.Errorf("log sadrži mamac vrednost %q:\n%s", d, out)
				}
			}
			if strings.Contains(out, "goroutine ") || strings.Contains(out, ".go:") {
				t.Errorf("log ne sme da sadrži stack trace:\n%s", out)
			}
		})
	}
}
