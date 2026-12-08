package auth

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
	"net/url"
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

// Gateway -> Users provera opoziva preko https sa CA iz konfiguracije (US-68).
func TestTokenCheckOverTLS(t *testing.T) {
	users := &fakeUsers{revoked: map[string]bool{}}
	srv := httptest.NewTLSServer(users)
	defer srv.Close()
	u, _ := url.Parse(srv.URL)

	tr, err := tlsutil.NewTransport(caFileOf(t, srv), nil)
	if err != nil {
		t.Fatal(err)
	}
	a := New(secret, u, time.Second, slog.New(slog.NewTextHandler(bytes.NewBuffer(nil), nil))).WithTransport(tr)

	rec, id := serve(a.Require, "Bearer "+validToken(t, RoleUser))
	if rec.Code != http.StatusOK || id == nil || users.calls.Load() != 1 {
		t.Fatalf("status = %d, identitet = %v, poziva = %d", rec.Code, id != nil, users.calls.Load())
	}
}

// Ako Users ne moze da se proveri (sertifikat nije nas), zahtev se odbija (fail closed, 503),
// a neuspela TLS konekcija ide u log.
func TestTokenCheckRefusesUntrustedCertificateAndFailsClosed(t *testing.T) {
	users := &fakeUsers{revoked: map[string]bool{}}
	srv := httptest.NewTLSServer(users)
	defer srv.Close()
	u, _ := url.Parse(srv.URL)

	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	tr, err := tlsutil.NewTransport(foreignCAFile(t), logger)
	if err != nil {
		t.Fatal(err)
	}
	a := New(secret, u, time.Second, logger).WithTransport(tr)

	rec, id := serve(a.Require, "Bearer "+validToken(t, RoleUser))
	if rec.Code != http.StatusServiceUnavailable || id != nil {
		t.Fatalf("status = %d, stiglo dalje = %v; ocekivano 503 bez prolaza", rec.Code, id != nil)
	}
	if users.calls.Load() != 0 {
		t.Error("jti ne sme stici do servera sa nepoverenim sertifikatom")
	}
	if !strings.Contains(logs.String(), "neuspela TLS konekcija") {
		t.Errorf("log: %s", logs.String())
	}
	if strings.Contains(logs.String(), validToken(t, RoleUser)) {
		t.Errorf("token se ne loguje: %s", logs.String())
	}
}
