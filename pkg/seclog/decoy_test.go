package seclog

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// Mamac vrednosti: ako se bilo koja pojavi u logu, zaštita ne radi (US-70).
const (
	decoyPassword      = "Mamac-Lozinka-1!"
	decoyOTP           = "739155"
	decoyJWT           = "eyJhbGciOiJIUzI1NiJ9.mamac-payload.mamac-potpis"
	decoyInternalToken = "mamac-interni-token-od-najmanje-32-znaka"
	decoyNATSToken     = "mamac-nats-token-od-najmanje-32-znaka-1"
)

func TestDecoyValuesAreMaskedUnderTypicalKeys(t *testing.T) {
	var buf bytes.Buffer
	l := NewLogger(&buf)
	l.Warn("zapis",
		"password", decoyPassword,
		"currentPassword", decoyPassword,
		"newPassword", decoyPassword,
		"otp", decoyOTP,
		"otpCode", decoyOTP,
		"token", decoyJWT,
		"jwt_token", decoyJWT,
		"authorization", "Bearer "+decoyJWT,
		"X-Internal-Token", decoyInternalToken,
		"internalToken", decoyInternalToken,
		"NATS_TOKEN", decoyNATSToken,
		"natsToken", decoyNATSToken,
		"JWT_SECRET", decoyJWT,
		"otpHmacSecret", decoyOTP,
		slog.Group("env", slog.String("NATS_TOKEN", decoyNATSToken), slog.String("INTERNAL_TOKEN", decoyInternalToken)),
	)
	assertNoDecoys(t, buf.String())
}

func assertNoDecoys(t *testing.T, out string) {
	t.Helper()
	for _, d := range []string{decoyPassword, decoyOTP, decoyJWT, decoyInternalToken, decoyNATSToken} {
		if strings.Contains(out, d) {
			t.Errorf("log sadrži mamac vrednost %q: %s", d, out)
		}
	}
}
