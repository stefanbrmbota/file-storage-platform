// Package seclog je zajednicka osnova za logovanje bezbednosnih dogadjaja
// (US-70, zahtev 2.20).
//
// Svaki bezbednosni zapis ima polje "event" sa jednom od konstanti ispod, pa se
// u logu mogu naci jednim filterom (npr. event=login_attempt). Paket daje:
//   - konstante dogadjaja i funkcije Warn/Info koje dodaju polje "event";
//   - ReplaceAttr/NewLogger koji maskiraju lozinke, tokene, OTP i tajne, cak i
//     kad ih neki poziv greskom prosledi u log;
//   - Recover, middleware koji hvata panic, loguje samo poruku (bez stack
//     trace-a) i klijentu vraca opsti 500 bez detalja.
//
// Nivo logera je INFO: debug zapisa nema. Lozinke, tokeni i OTP se ne loguju
// ni na jednom nivou (pravilo je opisano u docs/design.md).
package seclog

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"
)

// Tipovi bezbednosnih dogadjaja (vrednost polja "event").
const (
	// ValidationFailed: ulaz nije prosao validaciju (400, 413, 415, 422).
	ValidationFailed = "validation_failed"
	// LoginAttempt: pokusaj prijave, uspesan ili neuspesan.
	LoginAttempt = "login_attempt"
	// AccessDenied: kontrola pristupa je odbila zahtev (403, tudj resurs, 429).
	AccessDenied = "access_denied"
	// TokenRejected: nevalidan, istekao ili opozvan token, ili pogresan interni token.
	TokenRejected = "token_rejected"
	// StateAnomaly: neocekivana promena stanja ili nekonzistentni podaci.
	StateAnomaly = "state_anomaly"
	// AdminAction: administratorska aktivnost.
	AdminAction = "admin_action"
	// TLSFailure: neuspela TLS konekcija.
	TLSFailure = "tls_failure"
)

// EventKey je ime polja u zapisu.
const EventKey = "event"

// Masked je vrednost koja zamenjuje osetljive podatke u logu.
const Masked = "***"

// Attr vraca polje event=<event>.
func Attr(event string) slog.Attr { return slog.String(EventKey, event) }

// Warn upisuje WARN zapis sa poljem event. args su obicni slog parovi kljuc-vrednost.
func Warn(logger *slog.Logger, event, msg string, args ...any) {
	logger.LogAttrs(context.Background(), slog.LevelWarn, msg, withEvent(event, args)...)
}

// Info upisuje INFO zapis sa poljem event.
func Info(logger *slog.Logger, event, msg string, args ...any) {
	logger.LogAttrs(context.Background(), slog.LevelInfo, msg, withEvent(event, args)...)
}

func withEvent(event string, args []any) []slog.Attr {
	attrs := []slog.Attr{Attr(event)}
	// Isti nacin tumacenja parova kao u slog.Logger.Log.
	r := slog.NewRecord(time.Time{}, slog.LevelInfo, "", 0)
	r.Add(args...)
	r.Attrs(func(a slog.Attr) bool {
		attrs = append(attrs, a)
		return true
	})
	return attrs
}

// sensitiveWords su delovi imena kljuca cija se vrednost nikad ne upisuje u log.
var sensitiveWords = []string{"password", "token", "authorization", "otp", "secret"}

// IsSensitiveKey kaze da li se vrednost polja sa tim imenom maskira. Poredi se
// bez velikih slova, "_" i "-", a kljuc se poklapa ako ime pocinje ili se
// zavrsava osetljivom recju (npr. "password", "internalToken", "jwt_secret", "otpCode").
func IsSensitiveKey(key string) bool {
	k := strings.ToLower(key)
	k = strings.NewReplacer("_", "", "-", "").Replace(k)
	for _, w := range sensitiveWords {
		if strings.HasPrefix(k, w) || strings.HasSuffix(k, w) {
			return true
		}
	}
	return false
}

// ReplaceAttr je slog.HandlerOptions.ReplaceAttr koji maskira osetljive
// kljuceve. slog ga poziva i za polja unutar grupa.
func ReplaceAttr(_ []string, a slog.Attr) slog.Attr {
	if IsSensitiveKey(a.Key) && a.Value.Kind() != slog.KindGroup {
		return slog.String(a.Key, Masked)
	}
	return a
}

// Options vraca opcije za slog handler: nivo INFO (bez debug zapisa), bez
// izvornog fajla i linije, uz maskiranje osetljivih polja. Ako je base zadat,
// njegov ReplaceAttr se primenjuje pre maskiranja.
func Options(base *slog.HandlerOptions) *slog.HandlerOptions {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if base != nil {
		opts.Level = base.Level
		prev := base.ReplaceAttr
		if prev != nil {
			opts.ReplaceAttr = func(g []string, a slog.Attr) slog.Attr { return ReplaceAttr(g, prev(g, a)) }
			return opts
		}
	}
	opts.ReplaceAttr = ReplaceAttr
	return opts
}

// NewLogger pravi JSON logger za servis (nivo INFO, maskiranje, bez izvora).
func NewLogger(w io.Writer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, Options(nil)))
}

// Sanitize uklanja kontrolne znakove (zapis u logu se ne moze lazirati novim
// redom) i skracuje vrednost na najvise n bajtova.
func Sanitize(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Path je putanja zahteva bez query-ja (u query-ju mogu biti osetljive vrednosti).
func Path(r *http.Request) string { return Sanitize(r.URL.Path, 200) }

// RemoteIP je adresa TCP veze (bez porta). Koristi je gateway, jer
// X-Forwarded-For moze da izmisli klijent.
func RemoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return Sanitize(r.RemoteAddr, 64)
	}
	return host
}

// ClientIP je prva adresa iz X-Forwarded-For (postavlja je gateway), a bez nje
// adresa TCP veze. Za servise iza gateway-a.
func ClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		return Sanitize(strings.TrimSpace(first), 64)
	}
	return RemoteIP(r)
}
