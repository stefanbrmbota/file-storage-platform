package tlsutil

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"log/slog"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// ---- pomocno -----------------------------------------------------------------

// syncBuf je bafer bezbedan za istovremeno pisanje (server loguje iz svoje goroutine).
type syncBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func testLogger() (*slog.Logger, *syncBuf) {
	b := &syncBuf{}
	return slog.New(slog.NewJSONHandler(b, nil)), b
}

// waitLog ceka da se u logu pojavi tekst (server loguje asinhrono) ili pada posle 3 s.
func waitLog(t *testing.T, b *syncBuf, want string) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(b.String(), want) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("u logu nema %q:\n%s", want, b.String())
}

type pki struct {
	caFile, certFile, keyFile string
}

// newPKI pravi CA i sertifikat servera za localhost/127.0.0.1 potpisan tim CA.
func newPKI(t *testing.T, dir string, notAfter time.Time) pki {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true, IsCA: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDER)

	srvKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	srvTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "localhost"},
		DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore: time.Now().Add(-2 * time.Hour), NotAfter: notAfter,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	srvDER, err := x509.CreateCertificate(rand.Reader, srvTmpl, caCert, &srvKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalPKCS8PrivateKey(srvKey)

	p := pki{filepath.Join(dir, "ca.crt"), filepath.Join(dir, "srv.crt"), filepath.Join(dir, "srv.key")}
	write := func(path, typ string, der []byte) {
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(p.caFile, "CERTIFICATE", caDER)
	write(p.certFile, "CERTIFICATE", srvDER)
	write(p.keyFile, "PRIVATE KEY", keyDER)
	return p
}

// startServer pokrece server sa zadatim Config-om na slobodnom portu i vraca njegovu adresu.
func startServer(t *testing.T, cfg Config, logger *slog.Logger) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok") }),
	}
	go func() { _ = cfg.Serve(srv, ln, logger) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln.Addr().String()
}

func get(c *http.Client, url string) (string, error) {
	resp, err := c.Get(url)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b), nil
}

// ---- FromEnv -----------------------------------------------------------------

func TestFromEnv(t *testing.T) {
	dir := t.TempDir()
	p := newPKI(t, dir, time.Now().Add(time.Hour))

	t.Run("nista nije zadato", func(t *testing.T) {
		t.Setenv(EnvCertFile, "")
		t.Setenv(EnvKeyFile, "")
		t.Setenv(EnvCAFile, "")
		c, err := FromEnv()
		if err != nil || c.ServerEnabled() || c.CAFile != "" {
			t.Fatalf("c = %+v, err = %v", c, err)
		}
	})
	t.Run("sve zadato", func(t *testing.T) {
		t.Setenv(EnvCertFile, p.certFile)
		t.Setenv(EnvKeyFile, p.keyFile)
		t.Setenv(EnvCAFile, p.caFile)
		c, err := FromEnv()
		if err != nil || !c.ServerEnabled() || c.CAFile != p.caFile {
			t.Fatalf("c = %+v, err = %v", c, err)
		}
	})
	t.Run("samo CA (klijent bez servera)", func(t *testing.T) {
		t.Setenv(EnvCertFile, "")
		t.Setenv(EnvKeyFile, "")
		t.Setenv(EnvCAFile, p.caFile)
		c, err := FromEnv()
		if err != nil || c.ServerEnabled() {
			t.Fatalf("c = %+v, err = %v", c, err)
		}
	})
	t.Run("sertifikat bez kljuca i obrnuto", func(t *testing.T) {
		for _, pair := range [][2]string{{p.certFile, ""}, {"", p.keyFile}} {
			t.Setenv(EnvCertFile, pair[0])
			t.Setenv(EnvKeyFile, pair[1])
			t.Setenv(EnvCAFile, "")
			if _, err := FromEnv(); err == nil {
				t.Errorf("cert=%q key=%q: ocekivana greska", pair[0], pair[1])
			}
		}
	})
	t.Run("fajl ne postoji", func(t *testing.T) {
		t.Setenv(EnvCertFile, p.certFile)
		t.Setenv(EnvKeyFile, p.keyFile)
		t.Setenv(EnvCAFile, filepath.Join(dir, "nema.crt"))
		_, err := FromEnv()
		if err == nil || !strings.Contains(err.Error(), EnvCAFile) {
			t.Fatalf("err = %v, ocekivana greska sa nazivom %s", err, EnvCAFile)
		}
		if strings.Contains(err.Error(), dir) {
			t.Errorf("greska ne sme otkrivati putanju: %v", err)
		}
	})
}

func TestServerTLSConfig_MinVersion(t *testing.T) {
	c := ServerTLSConfig()
	if c.MinVersion != tls.VersionTLS12 || len(c.CipherSuites) == 0 {
		t.Fatalf("%+v", c)
	}
	for _, id := range c.CipherSuites {
		name := tls.CipherSuiteName(id)
		if !strings.Contains(name, "ECDHE") || !(strings.Contains(name, "GCM") || strings.Contains(name, "CHACHA20")) {
			t.Errorf("slaba sifra: %s", name)
		}
	}
}

// ---- server i klijent -------------------------------------------------------

func TestTLS_ClientTrustingCAWorks(t *testing.T) {
	p := newPKI(t, t.TempDir(), time.Now().Add(time.Hour))
	logger, logs := testLogger()
	addr := startServer(t, Config{CertFile: p.certFile, KeyFile: p.keyFile}, logger)

	client, err := NewClient(p.caFile, 5*time.Second, logger)
	if err != nil {
		t.Fatal(err)
	}
	body, err := get(client, "https://"+addr+"/")
	if err != nil || body != "ok" {
		t.Fatalf("body = %q, err = %v", body, err)
	}
	if strings.Contains(logs.String(), logMessage) {
		t.Errorf("uspesan poziv se ne loguje kao greska: %s", logs.String())
	}
}

func TestTLS_ClientRejectsUnknownCA_AndLogsOutbound(t *testing.T) {
	good := newPKI(t, t.TempDir(), time.Now().Add(time.Hour))
	other := newPKI(t, t.TempDir(), time.Now().Add(time.Hour)) // drugi CA
	serverLog, _ := testLogger()
	addr := startServer(t, Config{CertFile: good.certFile, KeyFile: good.keyFile}, serverLog)

	logger, logs := testLogger()
	client, _ := NewClient(other.caFile, 5*time.Second, logger)
	if _, err := get(client, "https://"+addr+"/tajna/putanja?token=abc123"); err == nil {
		t.Fatal("sertifikat nepoznatog CA mora biti odbijen")
	}

	out := logs.String()
	for _, want := range []string{logMessage, `"direction":"outbound"`, `"reason":"unknown_authority"`, addr} {
		if !strings.Contains(out, want) {
			t.Errorf("u logu nema %q:\n%s", want, out)
		}
	}
	for _, secret := range []string{"tajna", "abc123", "token"} {
		if strings.Contains(out, secret) {
			t.Errorf("log ne sme sadrzati putanju ni query (%q):\n%s", secret, out)
		}
	}
}

func TestTLS_ExpiredCertificate_LogsReason(t *testing.T) {
	p := newPKI(t, t.TempDir(), time.Now().Add(-time.Minute)) // istekao pre minut
	serverLog, _ := testLogger()
	addr := startServer(t, Config{CertFile: p.certFile, KeyFile: p.keyFile}, serverLog)

	logger, logs := testLogger()
	client, _ := NewClient(p.caFile, 5*time.Second, logger)
	if _, err := get(client, "https://"+addr+"/"); err == nil {
		t.Fatal("istekao sertifikat mora biti odbijen")
	}
	if !strings.Contains(logs.String(), `"reason":"certificate_expired"`) {
		t.Errorf("log: %s", logs.String())
	}
}

func TestTLS_HTTPSClientToPlainServer_LogsNotTLS(t *testing.T) {
	logger, logs := testLogger()
	addr := startServer(t, Config{}, logger) // obican HTTP server

	p := newPKI(t, t.TempDir(), time.Now().Add(time.Hour))
	client, _ := NewClient(p.caFile, 5*time.Second, logger)
	if _, err := get(client, "https://"+addr+"/"); err == nil {
		t.Fatal("https poziv ka HTTP serveru mora pasti")
	}
	if !strings.Contains(logs.String(), logMessage) {
		t.Errorf("neuspeo TLS poziv mora biti u logu: %s", logs.String())
	}
}

func TestTLS_NetworkErrorIsNotLoggedAsTLS(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	addr := ln.Addr().String()
	_ = ln.Close() // niko ne slusa: odbijena konekcija

	p := newPKI(t, t.TempDir(), time.Now().Add(time.Hour))
	logger, logs := testLogger()
	client, _ := NewClient(p.caFile, 2*time.Second, logger)
	if _, err := get(client, "https://"+addr+"/"); err == nil {
		t.Fatal("ocekivana greska")
	}
	if strings.Contains(logs.String(), logMessage) {
		t.Errorf("odbijena konekcija nije TLS greska: %s", logs.String())
	}
}

func TestTLS_ServerRejectsOldProtocolVersion(t *testing.T) {
	p := newPKI(t, t.TempDir(), time.Now().Add(time.Hour))
	logger, logs := testLogger()
	addr := startServer(t, Config{CertFile: p.certFile, KeyFile: p.keyFile}, logger)

	conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS10, MaxVersion: tls.VersionTLS11})
	if err == nil {
		_ = conn.Close()
		t.Fatal("TLS 1.1 mora biti odbijen")
	}
	waitLog(t, logs, `"reason":"protocol_version"`)
}

func TestTLS_ServerLogsInboundFailures(t *testing.T) {
	p := newPKI(t, t.TempDir(), time.Now().Add(time.Hour))
	other := newPKI(t, t.TempDir(), time.Now().Add(time.Hour))
	logger, logs := testLogger()
	addr := startServer(t, Config{CertFile: p.certFile, KeyFile: p.keyFile}, logger)

	t.Run("obican HTTP na TLS port", func(t *testing.T) {
		resp, err := http.Get("http://" + addr + "/")
		if err == nil {
			resp.Body.Close()
		}
		waitLog(t, logs, `"reason":"plain_http"`)
	})
	t.Run("klijent ne veruje sertifikatu", func(t *testing.T) {
		client, _ := NewClient(other.caFile, 5*time.Second, nil)
		_, _ = get(client, "https://"+addr+"/")
		waitLog(t, logs, `"reason":"bad_certificate"`)
	})

	out := logs.String()
	if !strings.Contains(out, `"direction":"inbound"`) || !strings.Contains(out, `"peer":"127.0.0.1"`) {
		t.Errorf("dolazni zapis mora imati smer i IP bez porta:\n%s", out)
	}
}

func TestListen_WithoutCertificateServesPlainHTTP(t *testing.T) {
	logger, _ := testLogger()
	addr := startServer(t, Config{}, logger)
	body, err := get(http.DefaultClient, "http://"+addr+"/")
	if err != nil || body != "ok" {
		t.Fatalf("body = %q, err = %v", body, err)
	}
}

func TestListen_ReturnsErrServerClosed(t *testing.T) {
	srv := &http.Server{Addr: "127.0.0.1:0", Handler: http.NotFoundHandler()}
	done := make(chan error, 1)
	go func() { done <- Config{}.Listen(srv, nil) }()
	time.Sleep(100 * time.Millisecond)
	_ = srv.Close()
	select {
	case err := <-done:
		if !errors.Is(err, http.ErrServerClosed) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Listen se nije zavrsio")
	}
}

func TestNewTransport_BadCA(t *testing.T) {
	dir := t.TempDir()
	if _, err := NewTransport(filepath.Join(dir, "nema.crt"), nil); err == nil {
		t.Error("nepostojeci CA fajl mora dati gresku")
	}
	junk := filepath.Join(dir, "junk.crt")
	_ = os.WriteFile(junk, []byte("nije sertifikat"), 0o600)
	if _, err := NewTransport(junk, nil); err == nil {
		t.Error("neispravan CA fajl mora dati gresku")
	}
	if tr, err := NewTransport("", nil); err != nil || tr == nil {
		t.Errorf("bez CA fajla transport radi sa sistemskim CA: %v", err)
	}
}

func TestHandshakeWriter_OtherMessagesKeptGeneric(t *testing.T) {
	logger, logs := testLogger()
	_, _ = handshakeWriter{logger: logger}.Write([]byte("http: Accept error: neka greska; retrying\n"))
	out := logs.String()
	if strings.Contains(out, logMessage) || !strings.Contains(out, "greska http servera") {
		t.Errorf("log: %s", out)
	}
}

func TestClassify(t *testing.T) {
	cases := map[string]string{
		"client sent an HTTP request to an HTTPS server":                 "plain_http",
		"remote error: tls: bad certificate":                             "bad_certificate",
		"remote error: tls: unknown certificate authority":               "unknown_authority",
		"x509: certificate signed by unknown authority":                  "unknown_authority",
		"x509: certificate has expired or is not yet valid":              "certificate_expired",
		"tls: client offered only unsupported versions: [302 301]":       "protocol_version",
		"remote error: tls: protocol version not supported":              "protocol_version",
		"tls: no cipher suite supported by both client and server":       "no_cipher_suite",
		"local error: tls: bad record MAC":                               "handshake_aborted",
		"remote error: tls: handshake failure":                           "handshake_failure",
		"read tcp 1.2.3.4:5->6.7.8.9:10: read: connection reset by peer": "connection_closed",
		"EOF":                "connection_closed",
		"nesto sasvim drugo": "other",
	}
	for in, want := range cases {
		if got := classify(in); got != want {
			t.Errorf("classify(%q) = %q, ocekivano %q", in, got, want)
		}
	}
}

func TestClientTLSConfig(t *testing.T) {
	p := newPKI(t, t.TempDir(), time.Now().Add(time.Hour))

	cfg, err := ClientTLSConfig("")
	if err != nil || cfg != nil {
		t.Fatalf("bez CA fajla: cfg=%v err=%v; ocekivano nil (sistemski CA)", cfg, err)
	}
	cfg, err = ClientTLSConfig(p.caFile)
	if err != nil || cfg == nil || cfg.RootCAs == nil || cfg.MinVersion != tls.VersionTLS12 {
		t.Fatalf("cfg=%+v err=%v", cfg, err)
	}
	if _, err := ClientTLSConfig(filepath.Join(t.TempDir(), "nema.crt")); err == nil {
		t.Error("nepostojeci CA fajl mora dati gresku")
	}
}

// LogFailures radi i nad transportom koji pozivalac sam pravi (gateway).
func TestLogFailures_WrapsCallersOwnTransport(t *testing.T) {
	good := newPKI(t, t.TempDir(), time.Now().Add(time.Hour))
	other := newPKI(t, t.TempDir(), time.Now().Add(time.Hour))
	serverLog, _ := testLogger()
	addr := startServer(t, Config{CertFile: good.certFile, KeyFile: good.keyFile}, serverLog)

	cfg, _ := ClientTLSConfig(other.caFile) // klijent veruje drugom CA
	logger, logs := testLogger()
	tr := &http.Transport{TLSClientConfig: cfg, ResponseHeaderTimeout: time.Second}
	client := &http.Client{Transport: LogFailures(tr, logger), Timeout: 5 * time.Second}

	if _, err := get(client, "https://"+addr+"/"); err == nil {
		t.Fatal("sertifikat nepoznatog CA mora biti odbijen")
	}
	if !strings.Contains(logs.String(), `"reason":"unknown_authority"`) {
		t.Errorf("log: %s", logs.String())
	}
}

// Zapis neuspele TLS konekcije nosi event=tls_failure (US-70), a ErrorLog ga pravi i za servere van Serve.
func TestErrorLogWritesTLSFailureEvent(t *testing.T) {
	var buf bytes.Buffer
	l := ErrorLog(slog.New(slog.NewJSONHandler(&buf, nil)))
	l.Printf("http: TLS handshake error from 10.1.2.3:5555: remote error: tls: bad certificate")
	out := buf.String()
	for _, want := range []string{`"msg":"neuspela TLS konekcija"`, `"event":"tls_failure"`, `"direction":"inbound"`, `"peer":"10.1.2.3"`, `"reason":"bad_certificate"`} {
		if !strings.Contains(out, want) {
			t.Errorf("nedostaje %s: %s", want, out)
		}
	}
}
