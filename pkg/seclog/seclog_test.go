package seclog

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func parseLines(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if l == "" {
			continue
		}
		m := map[string]any{}
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("zapis nije JSON: %q", l)
		}
		out = append(out, m)
	}
	return out
}

func TestWarnDodajeEvent(t *testing.T) {
	var buf bytes.Buffer
	l := NewLogger(&buf)
	Warn(l, AccessDenied, "pristup odbijen", "ip", "1.2.3.4", "status", 403)
	Info(l, AdminAction, "admin")
	got := parseLines(t, &buf)
	if len(got) != 2 {
		t.Fatalf("očekivana 2 zapisa, ima %d", len(got))
	}
	if got[0]["event"] != "access_denied" || got[0]["level"] != "WARN" || got[0]["ip"] != "1.2.3.4" || got[0]["status"] != float64(403) {
		t.Errorf("neispravan zapis: %v", got[0])
	}
	if got[1]["event"] != "admin_action" || got[1]["level"] != "INFO" {
		t.Errorf("neispravan zapis: %v", got[1])
	}
}

func TestMaskiranjeKljuceva(t *testing.T) {
	var buf bytes.Buffer
	l := NewLogger(&buf)
	l.Warn("x",
		"password", "tajna-lozinka",
		"Token", "jwt.abc.def",
		"authorization", "Bearer abc",
		"otp", "123456",
		"secret", "s3cret",
		"internalToken", "int-tok",
		"jwt_secret", "js",
		"otpCode", "654321",
		slog.Group("req", slog.String("password", "u-grupi"), slog.String("ip", "1.1.1.1")),
		"ip", "9.9.9.9",
	)
	out := buf.String()
	for _, s := range []string{"tajna-lozinka", "jwt.abc.def", "Bearer abc", "123456", "s3cret", "int-tok", `"js"`, "654321", "u-grupi"} {
		if strings.Contains(out, s) {
			t.Errorf("log sadrži %q: %s", s, out)
		}
	}
	if !strings.Contains(out, "9.9.9.9") || !strings.Contains(out, "1.1.1.1") {
		t.Errorf("neosetljiva polja moraju ostati: %s", out)
	}
	if strings.Count(out, Masked) != 9 {
		t.Errorf("očekivano 9 maskiranih vrednosti: %s", out)
	}
}

func TestNemaDebugNivoa(t *testing.T) {
	var buf bytes.Buffer
	l := NewLogger(&buf)
	l.Debug("debug poruka")
	if buf.Len() != 0 {
		t.Errorf("debug se ne loguje: %s", buf.String())
	}
}

func TestOptionsCuvaPrethodniReplaceAttr(t *testing.T) {
	var buf bytes.Buffer
	opts := Options(&slog.HandlerOptions{ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {
		if a.Key == "ime" {
			return slog.String("ime", "zamenjeno")
		}
		return a
	}})
	l := slog.New(slog.NewJSONHandler(&buf, opts))
	l.Warn("x", "ime", "a", "password", "p")
	out := buf.String()
	if !strings.Contains(out, "zamenjeno") || strings.Contains(out, `"p"`) {
		t.Errorf("neispravno: %s", out)
	}
}

func TestIsSensitiveKey(t *testing.T) {
	for k, want := range map[string]bool{
		"password": true, "newPassword": true, "TOKEN": true, "access_token": true,
		"Authorization": true, "otp": true, "secret": true, "reason": false,
		"userId": false, "ip": false, "event": false, "route": false,
	} {
		if IsSensitiveKey(k) != want {
			t.Errorf("IsSensitiveKey(%q) = %v", k, !want)
		}
	}
}

func TestPathBezQueryJaINovogReda(t *testing.T) {
	r := httptest.NewRequest("GET", "/files/a?token=tajna", nil)
	if Path(r) != "/files/a" {
		t.Errorf("Path = %q", Path(r))
	}
	if Sanitize("a\nb\r", 10) != "ab" || Sanitize("abcdef", 3) != "abc" {
		t.Error("Sanitize ne radi")
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "10.0.0.5:4444"
	if RemoteIP(r) != "10.0.0.5" || ClientIP(r) != "10.0.0.5" {
		t.Errorf("remote=%s client=%s", RemoteIP(r), ClientIP(r))
	}
	r.Header.Set("X-Forwarded-For", "8.8.8.8, 10.0.0.1")
	if ClientIP(r) != "8.8.8.8" || RemoteIP(r) != "10.0.0.5" {
		t.Errorf("remote=%s client=%s", RemoteIP(r), ClientIP(r))
	}
}

func TestRecoverBezStackTraceA(t *testing.T) {
	var buf bytes.Buffer
	l := NewLogger(&buf)
	h := Recover(l, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("nesto puklo\nnovi red")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/x/y?password=abc", nil))

	if rec.Code != 500 {
		t.Fatalf("status = %d", rec.Code)
	}
	if rec.Body.String() != "{\"error\":\"internal error\"}\n" {
		t.Errorf("telo = %q", rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q", ct)
	}
	out := buf.String()
	for _, s := range []string{"goroutine", "runtime/", ".go:", "abc"} {
		if strings.Contains(out, s) {
			t.Errorf("log ne sme sadržati %q: %s", s, out)
		}
	}
	got := parseLines(t, &buf)
	if len(got) != 1 || got[0]["level"] != "ERROR" || got[0]["path"] != "/x/y" || got[0]["panic"] != "nesto puklonovi red" {
		t.Errorf("zapis: %v", got)
	}
}

func TestRecoverOdgovorVecPoceo(t *testing.T) {
	var buf bytes.Buffer
	h := Recover(NewLogger(&buf), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		panic("kasno")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
		t.Errorf("status=%d telo=%q", rec.Code, rec.Body.String())
	}
	if buf.Len() == 0 {
		t.Error("panic mora biti u logu")
	}
}

func TestRecoverPropustaNormalanZahtevIAbort(t *testing.T) {
	var buf bytes.Buffer
	ok := Recover(NewLogger(&buf), http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	rec := httptest.NewRecorder()
	ok.ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if rec.Code != http.StatusNoContent || buf.Len() != 0 {
		t.Errorf("status=%d log=%q", rec.Code, buf.String())
	}

	abort := Recover(NewLogger(&buf), http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	defer func() {
		if recover() != http.ErrAbortHandler {
			t.Error("ErrAbortHandler mora ići dalje")
		}
	}()
	abort.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
}
