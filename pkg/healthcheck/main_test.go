package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func portOf(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	_, p, err := net.SplitHostPort(srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunHealthy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	if code := run([]string{portOf(t, srv)}); code != 0 {
		t.Fatalf("ocekivan 0, dobijen %d", code)
	}
}

func TestRunUnhealthy(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	if code := run([]string{portOf(t, srv)}); code != 1 {
		t.Fatalf("ocekivan 1, dobijen %d", code)
	}
}

func TestRunNoServer(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()

	if code := run([]string{strconv.Itoa(port)}); code != 1 {
		t.Fatalf("ocekivan 1, dobijen %d", code)
	}
}

func TestRunBadArgs(t *testing.T) {
	for _, args := range [][]string{nil, {"abc"}, {"0"}, {"70000"}, {"1", "2"}} {
		if code := run(args); code != 1 {
			t.Fatalf("args %v: ocekivan 1, dobijen %d", args, code)
		}
	}
}

// ---- TLS (US-68) -----------------------------------------------------------

// tlsServer pokrece https server sa sertifikatom za "localhost" potpisanim CA-om
// koji upisuje u caFile; vraca port i putanju do CA fajla. Server odgovara statusom status.
func tlsServer(t *testing.T, status int, certNames ...string) (port, caFile string) {
	t.Helper()
	dir := t.TempDir()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true,
	}
	caDER, _ := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	caCert, _ := x509.ParseCertificate(caDER)

	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: certNames[0]},
		DNSNames: certNames, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)

	caFile = filepath.Join(dir, "ca.crt")
	if err := os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}), 0o600); err != nil {
		t.Fatal(err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{
		Handler:   http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(status) }),
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}},
	}
	go func() { _ = srv.ServeTLS(ln, "", "") }()
	t.Cleanup(func() { _ = srv.Close() })
	_, p, _ := net.SplitHostPort(ln.Addr().String())
	return p, caFile
}

func TestRunTLSHealthy(t *testing.T) {
	port, ca := tlsServer(t, http.StatusOK, "users", "localhost")
	t.Setenv("TLS_CERT_FILE", "/certs/users.crt")
	t.Setenv("TLS_CA_FILE", ca)

	if code := run([]string{port}); code != 0 {
		t.Fatalf("ocekivan 0, dobijen %d", code)
	}
}

func TestRunTLSUnhealthy(t *testing.T) {
	port, ca := tlsServer(t, http.StatusServiceUnavailable, "users", "localhost")
	t.Setenv("TLS_CERT_FILE", "/certs/users.crt")
	t.Setenv("TLS_CA_FILE", ca)

	if code := run([]string{port}); code != 1 {
		t.Fatalf("ocekivan 1, dobijen %d", code)
	}
}

// Sertifikat potpisan drugim CA ili bez imena "localhost" se ne prihvata: provera
// sertifikata se nikad ne preskace.
func TestRunTLSRejectsWrongCertificate(t *testing.T) {
	t.Setenv("TLS_CERT_FILE", "/certs/users.crt")

	t.Run("sertifikat bez imena localhost", func(t *testing.T) {
		port, ca := tlsServer(t, http.StatusOK, "users")
		t.Setenv("TLS_CA_FILE", ca)
		if code := run([]string{port}); code != 1 {
			t.Fatalf("ocekivan 1, dobijen %d", code)
		}
	})
	t.Run("tudj CA", func(t *testing.T) {
		port, _ := tlsServer(t, http.StatusOK, "users", "localhost")
		_, otherCA := tlsServer(t, http.StatusOK, "x", "localhost")
		t.Setenv("TLS_CA_FILE", otherCA)
		if code := run([]string{port}); code != 1 {
			t.Fatalf("ocekivan 1, dobijen %d", code)
		}
	})
}

func TestRunTLSBadConfig(t *testing.T) {
	port, _ := tlsServer(t, http.StatusOK, "users", "localhost")
	t.Setenv("TLS_CERT_FILE", "/certs/users.crt")

	for name, ca := range map[string]string{
		"bez TLS_CA_FILE":    "",
		"CA fajl ne postoji": filepath.Join(t.TempDir(), "nema.crt"),
	} {
		t.Setenv("TLS_CA_FILE", ca)
		if code := run([]string{port}); code != 1 {
			t.Errorf("%s: ocekivan 1, dobijen %d", name, code)
		}
	}
	junk := filepath.Join(t.TempDir(), "junk.crt")
	_ = os.WriteFile(junk, []byte("nije sertifikat"), 0o600)
	t.Setenv("TLS_CA_FILE", junk)
	if code := run([]string{port}); code != 1 {
		t.Errorf("neispravan CA fajl: ocekivan 1, dobijen %d", code)
	}
}

// Bez TLS_CERT_FILE healthcheck i dalje zove http (lokalni rad i servisi bez TLS-a).
func TestRunWithoutTLSStillUsesHTTP(t *testing.T) {
	t.Setenv("TLS_CERT_FILE", "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer srv.Close()
	if code := run([]string{portOf(t, srv)}); code != 0 {
		t.Fatalf("ocekivan 0, dobijen %d", code)
	}
}
