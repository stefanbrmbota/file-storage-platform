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

// caFileOf writes the certificate of a test TLS server as a CA file (the server is self-signed).
func caFileOf(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ca.crt")
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(path, pemBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// foreignCAFile makes a CA unrelated to the test server certificate (httptest
// uses the same built-in certificate for every server, so a "second" server
// cannot be used).
func foreignCAFile(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "foreign CA"},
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

// Files -> Users quota call over TLS: the client trusts the CA from the configuration (US-68).
func TestUsersClientOverTLS(t *testing.T) {
	var gotToken, gotPath string
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken, gotPath = r.Header.Get(InternalTokenHeader), r.URL.Path
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	httpClient, err := tlsutil.NewClient(caFileOf(t, srv), 5*time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := NewUsersClient(srv.URL, "internal-secret-value", 5*time.Second).WithHTTPClient(httpClient)

	if err := c.Reserve(context.Background(), "u1", 100); err != nil {
		t.Fatalf("call over TLS: %v", err)
	}
	if gotPath != "/internal/users/u1/quota/reserve" || gotToken != "internal-secret-value" {
		t.Errorf("got %q with token %q", gotPath, gotToken)
	}
}

// A service whose certificate is not signed by our CA is refused and the failure is logged.
func TestUsersClientRejectsUntrustedCertificateAndLogs(t *testing.T) {
	called := false
	srv := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true }))
	defer srv.Close()

	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, nil))
	httpClient, err := tlsutil.NewClient(foreignCAFile(t), 5*time.Second, logger)
	if err != nil {
		t.Fatal(err)
	}
	c := NewUsersClient(srv.URL, "internal-secret-value", 5*time.Second).WithHTTPClient(httpClient)

	if err := c.Reserve(context.Background(), "u1", 100); err == nil {
		t.Fatal("a certificate from an unknown CA must be refused")
	}
	if called {
		t.Error("the request must not reach a server with an untrusted certificate (the token would leak)")
	}
	out := logs.String()
	if !strings.Contains(out, "neuspela TLS konekcija") || !strings.Contains(out, "unknown_authority") {
		t.Errorf("the failed TLS connection must be logged: %s", out)
	}
	if strings.Contains(out, "internal-secret-value") {
		t.Errorf("the token must not be logged: %s", out)
	}
}
