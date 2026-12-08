// Package tlsutil daje servisima isto TLS podešavanje za komunikaciju između
// servisa (US-68).
//
// Sertifikati dolaze iz konfiguracije (env promenljive):
//
//	TLS_CERT_FILE  sertifikat servera (PEM)
//	TLS_KEY_FILE   privatni ključ servera (PEM); postavlja se zajedno sa TLS_CERT_FILE
//	TLS_CA_FILE    CA kojem se veruje pri pozivu drugih servisa (PEM)
//
// Server (TLS_CERT_FILE zadat) služi samo preko HTTPS-a, a bez njega radi preko
// HTTP-a, za lokalni "go run" i testove. Klijent (TLS_CA_FILE zadat) veruje
// samo tom CA, ne sistemskim.
//
// Neuspele TLS konekcije se loguju (poruka "neuspela TLS konekcija"), i dolazne
// (server: klijent nije prihvatio sertifikat, stara verzija protokola, običan
// HTTP na TLS port) i odlazne (klijent: sertifikat servisa nije valjan). U log
// idu smer, adresa i vrsta greške; putanja, query, zaglavlja i telo ne idu.
//
// Upotreba:
//
//	cfg, err := tlsutil.FromEnv()
//	client, err := tlsutil.NewClient(cfg.CAFile, 5*time.Second, logger)
//	err = cfg.Listen(srv, logger)
package tlsutil

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"
)

// Nazivi env promenljivih.
const (
	EnvCertFile = "TLS_CERT_FILE"
	EnvKeyFile  = "TLS_KEY_FILE"
	EnvCAFile   = "TLS_CA_FILE"
)

// logMessage je poruka kojom se beleži svaka neuspela TLS konekcija.
const logMessage = "neuspela TLS konekcija"

// eventTLSFailure je vrednost polja "event" (US-70); ista kao seclog.TLSFailure.
// Ovaj paket ne uvozi seclog, da servisi ne bi morali da dodaju njegov replace.
const eventTLSFailure = "tls_failure"

// Config su putanje do sertifikata iz konfiguracije.
type Config struct {
	CertFile string
	KeyFile  string
	CAFile   string
}

// FromEnv čita TLS_CERT_FILE, TLS_KEY_FILE i TLS_CA_FILE. Greška ako je zadat
// samo jedan od sertifikata i ključa ili ako zadat fajl ne postoji, da servis
// pada odmah pri pokretanju, a ne tek na prvom zahtevu.
func FromEnv() (Config, error) {
	c := Config{
		CertFile: os.Getenv(EnvCertFile),
		KeyFile:  os.Getenv(EnvKeyFile),
		CAFile:   os.Getenv(EnvCAFile),
	}
	if (c.CertFile == "") != (c.KeyFile == "") {
		return Config{}, fmt.Errorf("tls: %s i %s se postavljaju zajedno", EnvCertFile, EnvKeyFile)
	}
	for name, path := range map[string]string{EnvCertFile: c.CertFile, EnvKeyFile: c.KeyFile, EnvCAFile: c.CAFile} {
		if path == "" {
			continue
		}
		if _, err := os.Stat(path); err != nil {
			return Config{}, fmt.Errorf("tls: fajl iz %s ne postoji (pokreni go run ./cmd/devcert u api-gateway)", name)
		}
	}
	return c, nil
}

// ServerEnabled kaže da li server služi preko TLS-a.
func (c Config) ServerEnabled() bool { return c.CertFile != "" }

// ServerTLSConfig je TLS server: najmanje TLS 1.2, a za TLS 1.2 samo šifre sa
// forward secrecy (ECDHE) i AEAD (GCM, ChaCha20). TLS 1.3 šifre bira Go, sve su bezbedne.
func ServerTLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		CipherSuites: []uint16{
			tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
			tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
			tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
		},
	}
}

// Listen sluša na srv.Addr: preko HTTPS-a ako je sertifikat zadat, inače preko
// HTTP-a. Vraća http.ErrServerClosed posle Shutdown, kao ListenAndServe.
func (c Config) Listen(srv *http.Server, logger *slog.Logger) error {
	addr := srv.Addr
	if addr == "" {
		addr = ":http"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return c.Serve(srv, ln, logger)
}

// Serve je Listen nad već otvorenim listener-om (koristi se i u testovima).
func (c Config) Serve(srv *http.Server, ln net.Listener, logger *slog.Logger) error {
	if !c.ServerEnabled() {
		return srv.Serve(ln)
	}
	srv.TLSConfig = ServerTLSConfig()
	srv.ErrorLog = ErrorLog(logger)
	return srv.ServeTLS(ln, c.CertFile, c.KeyFile)
}

// ErrorLog vraća log za http.Server.ErrorLog: TLS greške rukovanja postaju
// zapis "neuspela TLS konekcija", ostale greške servera opšte upozorenje.
// Za servere koji sami pozivaju ListenAndServeTLS (gateway).
func ErrorLog(logger *slog.Logger) *log.Logger {
	return log.New(handshakeWriter{logger: orDefault(logger)}, "", 0)
}

// ClientTLSConfig vraća TLS podešavanje klijenta: ako je caFile zadat, veruje se
// samo tom CA (ne sistemskim), a najmanje je TLS 1.2. Za prazan caFile vraća nil,
// pa se koriste sistemski CA. Za pozivaoce koji sami prave http.Transport
// (npr. gateway, zbog sopstvenih rokova).
func ClientTLSConfig(caFile string) (*tls.Config, error) {
	if caFile == "" {
		return nil, nil
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("tls: CA fajl se ne moze procitati: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("tls: CA fajl ne sadrzi ispravan sertifikat")
	}
	return &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}, nil
}

// LogFailures obmotava transport tako da se svaka neuspela TLS konekcija
// (nepoznat CA, istekao sertifikat, pogrešno ime, server bez TLS-a) loguje kao
// "neuspela TLS konekcija". Greške mreže (odbijena konekcija, rok) se ne loguju kao TLS.
func LogFailures(next http.RoundTripper, logger *slog.Logger) http.RoundTripper {
	return loggingTransport{next: next, logger: orDefault(logger)}
}

// NewTransport vraća transport za pozive drugih servisa. Ako je caFile zadat,
// veruje se samo tom CA; neuspele TLS konekcije se loguju. Konekcije i rokovi
// su podešeni po DefaultPool (US-49). Koristi ga NewClient.
func NewTransport(caFile string, logger *slog.Logger) (http.RoundTripper, error) {
	base, err := newPooledTransport(caFile, DefaultPool)
	if err != nil {
		return nil, err
	}
	return LogFailures(base, logger), nil
}

// NewClient vraća HTTP klijent sa rokom za ceo zahtev (timeout) i transportom
// podešenim po DefaultPool. Rok važi za ceo poziv: konekciju, slanje, čekanje
// odgovora i čitanje tela. Čekanje na zaglavlja odgovora nije duže od njega, pa
// rok iz konfiguracije servisa (npr. FILES_REQUEST_TIMEOUT) važi i kad je veći
// od podrazumevanog. Pozivalac uz to svakom pozivu daje i svoj rok
// (context.WithTimeout, zahtev 2.6.2).
func NewClient(caFile string, timeout time.Duration, logger *slog.Logger) (*http.Client, error) {
	if timeout <= 0 {
		return nil, errors.New("http klijent: timeout mora biti veci od nule")
	}
	p := DefaultPool
	p.ResponseHeaderTimeout = timeout
	base, err := newPooledTransport(caFile, p)
	if err != nil {
		return nil, err
	}
	return &http.Client{Timeout: timeout, Transport: LogFailures(base, logger)}, nil
}

// ---- odlazne konekcije -------------------------------------------------------

type loggingTransport struct {
	next   http.RoundTripper
	logger *slog.Logger
}

func (t loggingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := t.next.RoundTrip(r)
	if err != nil {
		if reason, ok := tlsFailure(err); ok {
			t.logger.Warn(logMessage, "event", eventTLSFailure, "direction", "outbound", "peer", r.URL.Host, "reason", reason)
		}
	}
	return resp, err
}

// tlsFailure kaže da li je greška TLS greška (sertifikat, rukovanje, protokol)
// i koje je vrste. Greške mreže (odbijena konekcija, rok) nisu TLS greške.
func tlsFailure(err error) (string, bool) {
	var unknownAuth x509.UnknownAuthorityError
	var invalid x509.CertificateInvalidError
	var hostname x509.HostnameError
	var record tls.RecordHeaderError
	switch {
	case errors.As(err, &unknownAuth):
		return "unknown_authority", true
	case errors.As(err, &invalid):
		if invalid.Reason == x509.Expired {
			return "certificate_expired", true
		}
		return "certificate_invalid", true
	case errors.As(err, &hostname):
		return "hostname_mismatch", true
	case errors.As(err, &record):
		return "not_tls", true // server ne govori TLS (npr. https adresa ka HTTP servisu)
	}
	text := err.Error()
	if strings.Contains(text, "tls:") || strings.Contains(text, "x509:") {
		return classify(text), true
	}
	return "", false
}

// ---- dolazne konekcije -------------------------------------------------------

var handshakeRE = regexp.MustCompile(`TLS handshake error from (\S+): (.*)`)

// handshakeWriter prima poruke http.Server.ErrorLog i TLS greške rukovanja
// pretvara u strukturisan zapis; ostalo prosleđuje kao opšte upozorenje.
type handshakeWriter struct{ logger *slog.Logger }

func (w handshakeWriter) Write(p []byte) (int, error) {
	msg := strings.TrimSpace(string(p))
	if m := handshakeRE.FindStringSubmatch(msg); m != nil {
		w.logger.Warn(logMessage, "event", eventTLSFailure, "direction", "inbound", "peer", hostOnly(m[1]), "reason", classify(m[2]))
	} else {
		w.logger.Warn("greska http servera", "poruka", truncate(msg, 200))
	}
	return len(p), nil
}

func hostOnly(addr string) string {
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// classify svodi tekst TLS greške na kratku vrstu (za log, bez detalja).
func classify(text string) string {
	t := strings.ToLower(text)
	switch {
	case strings.Contains(t, "client sent an http request to an https server"):
		return "plain_http"
	case strings.Contains(t, "unknown certificate authority"), strings.Contains(t, "signed by unknown authority"):
		return "unknown_authority"
	case strings.Contains(t, "expired"):
		return "certificate_expired"
	case strings.Contains(t, "bad certificate"), strings.Contains(t, "unknown certificate"), strings.Contains(t, "certificate required"):
		return "bad_certificate"
	case strings.Contains(t, "protocol version"), strings.Contains(t, "unsupported versions"):
		return "protocol_version"
	case strings.Contains(t, "no cipher suite"):
		return "no_cipher_suite"
	case strings.Contains(t, "handshake failure"):
		return "handshake_failure"
	case strings.Contains(t, "bad record mac"):
		// TLS 1.3: klijent je prekinuo rukovanje (najčešće jer ne veruje sertifikatu
		// servera), a server vidi samo šifrovani alarm koji ne može da pročita.
		return "handshake_aborted"
	case strings.Contains(t, "eof"), strings.Contains(t, "reset by peer"), strings.Contains(t, "closed"):
		return "connection_closed"
	}
	return "other"
}

func orDefault(l *slog.Logger) *slog.Logger {
	if l == nil {
		return slog.Default()
	}
	return l
}
