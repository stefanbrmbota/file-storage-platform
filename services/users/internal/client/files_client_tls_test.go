package client

import (
	"bytes"
	"context"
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
// (httptest za svaki server koristi isti ugradjeni sertifikat, pa se ne moze
// uzeti "drugi" server).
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

// Poziv Users -> Files preko TLS-a: klijent veruje CA iz konfiguracije (US-68).
func TestFilesClientOverTLS(t *testing.T) {
	var gotToken, gotPath string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken, gotPath = r.Header.Get(internalTokenHeader), r.URL.Path
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()

	httpClient, err := tlsutil.NewClient(caFileOf(t, srv), 5*time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := NewFilesClient(srv.URL, "tajna-interna-vrednost", 5*time.Second).WithHTTPClient(httpClient)

	if err := c.CreateRootFolder(context.Background(), "u1"); err != nil {
		t.Fatalf("poziv preko TLS-a: %v", err)
	}
	if gotPath != "/internal/folders/root" || gotToken != "tajna-interna-vrednost" {
		t.Errorf("stiglo %q sa tokenom %q", gotPath, gotToken)
	}
}

// Servis ciji sertifikat nije potpisan nasim CA se odbija, a neuspeh se loguje.
func TestFilesClientRejectsUntrustedCertificateAndLogs(t *testing.T) {
	called := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer srv.Close()

	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	httpClient, err := tlsutil.NewClient(foreignCAFile(t), 5*time.Second, logger)
	if err != nil {
		t.Fatal(err)
	}
	c := NewFilesClient(srv.URL, "tajna-interna-vrednost", 5*time.Second).WithHTTPClient(httpClient)

	if err := c.CreateRootFolder(context.Background(), "u1"); err == nil {
		t.Fatal("sertifikat nepoznatog CA mora biti odbijen")
	}
	if called {
		t.Error("zahtev ne sme stici do servera sa nepoverenim sertifikatom (token bi procurio)")
	}
	out := logs.String()
	if !strings.Contains(out, "neuspela TLS konekcija") || !strings.Contains(out, "unknown_authority") {
		t.Errorf("neuspela TLS konekcija mora biti u logu: %s", out)
	}
	if strings.Contains(out, "tajna-interna-vrednost") {
		t.Errorf("token se ne loguje: %s", out)
	}
}
