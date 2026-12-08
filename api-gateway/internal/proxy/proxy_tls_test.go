package proxy

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"log/slog"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/pkg/tlsutil"
)

// caFileOf upisuje sertifikat probnog TLS servera kao CA fajl (server je samopotpisan).
func caFileOf(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ca.crt")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(path, pemBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// foreignCAFile pravi CA koji nema veze sa sertifikatom probnog servera
// (httptest za svaki server koristi isti ugradjeni sertifikat).
func foreignCAFile(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "tudj CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "foreign-ca.crt")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// Gateway -> servis preko https sa CA iz konfiguracije (US-68).
func TestProxyOverTLS(t *testing.T) {
	var gotPath, gotUser string
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotUser = r.URL.Path, r.Header.Get(HeaderUserID)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer upstream.Close()

	tlsCfg, err := tlsutil.ClientTLSConfig(caFileOf(t, upstream))
	if err != nil {
		t.Fatal(err)
	}
	h := NewWithTLS(mustURL(t, upstream.URL), time.Second, discardLogger(), tlsCfg)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/folders/x/contents", nil))

	if rec.Code != http.StatusOK || gotPath != "/folders/x/contents" {
		t.Fatalf("status = %d, putanja = %q", rec.Code, gotPath)
	}
	if gotUser != "" {
		t.Errorf("klijentsko zaglavlje identiteta mora biti obrisano: %q", gotUser)
	}
}

// Servis sa sertifikatom koji nije potpisan nasim CA se odbija: klijent dobija opsti 502,
// a neuspela TLS konekcija ide u log (bez putanje i upita iz TLS zapisa).
func TestProxyRefusesUntrustedUpstreamCertificate(t *testing.T) {
	called := false
	upstream := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer upstream.Close()

	tlsCfg, err := tlsutil.ClientTLSConfig(foreignCAFile(t))
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	h := NewWithTLS(mustURL(t, upstream.URL), time.Second, logger, tlsCfg)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/auth/login?token=abc123", strings.NewReader(`{"password":"tajna-lozinka"}`)))

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, ocekivano 502", rec.Code)
	}
	if called {
		t.Error("zahtev ne sme stici do servera sa nepoverenim sertifikatom (lozinka bi procurela)")
	}
	body := rec.Body.String()
	for _, leak := range []string{"x509", "certificate", "unknown authority", upstream.Listener.Addr().String()} {
		if strings.Contains(body, leak) {
			t.Errorf("odgovor klijentu otkriva detalje (%q): %s", leak, body)
		}
	}
	out := logs.String()
	if !strings.Contains(out, "neuspela TLS konekcija") || !strings.Contains(out, `"reason":"unknown_authority"`) {
		t.Errorf("neuspela TLS konekcija mora biti u logu: %s", out)
	}
	if strings.Contains(out, "tajna-lozinka") || strings.Contains(out, "abc123") {
		t.Errorf("log ne sme sadrzati lozinku ni query: %s", out)
	}
}

// TLS podesavanje se koristi samo za https adrese; http servis radi kao do sada.
func TestProxyHTTPUpstreamIgnoresTLSConfig(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }))
	defer upstream.Close()

	tlsCfg, _ := tlsutil.ClientTLSConfig(foreignCAFile(t))
	h := NewWithTLS(mustURL(t, upstream.URL), time.Second, discardLogger(), tlsCfg)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
}
