// Program devcert pravi sertifikate za HTTPS u lokalnom razvoju (US-67, US-68).
//
// Pravi parove kljuc/sertifikat u folderu certs/ (podrazumevano ../certs,
// tj. certs/ u root-u repoa kad se pokrene iz api-gateway):
//
//   - ca.crt / ca.key: nas lokalni sertifikacioni autoritet (CA). Samo njega
//     treba jednom dodati u poverene sertifikate na racunaru; tada pretrazivac
//     veruje svakom sertifikatu koji je on potpisao. Servisi ga koriste kao
//     TLS_CA_FILE da bi proverili sertifikate drugih servisa.
//   - localhost.crt / localhost.key: sertifikat za localhost, 127.0.0.1 i ::1.
//     Koriste ga klijent (nginx) i gateway prema pretrazivacu (US-67).
//   - <servis>.crt / <servis>.key za users, files, notifications, sharing i
//     analytics (US-68): sertifikat servisa za njegovo ime u Docker mrezi i za
//     localhost, potpisan istim CA. Sertifikat jednog servisa ne vazi za drugi.
//
// Kljucevi su ECDSA P-256. Privatni kljucevi se nikad ne commituju (certs/ je
// u .gitignore). Postojeci fajlovi se ne prepisuju: ako CA vec postoji, koristi
// se on (pa ga ne treba ponovo dodavati u poverene), a prave se samo sertifikati
// koji nedostaju. Za sve nove, ukljucujuci novi CA, pokrenuti sa -force.
//
// Upotreba (iz foldera api-gateway):
//
//	go run ./cmd/devcert
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	out := flag.String("out", filepath.Join("..", "certs"), "folder za sertifikate")
	force := flag.Bool("force", false, "prepisi postojece sertifikate")
	flag.Parse()

	if err := run(*out, *force, time.Now()); err != nil {
		fmt.Fprintln(os.Stderr, "devcert:", err)
		os.Exit(1)
	}
	fmt.Println("Sertifikati su u", *out)
	fmt.Println("Jednom dodaj CA u poverene sertifikate (Windows, bez admin prava):")
	fmt.Println("  certutil -user -addstore Root", filepath.Join(*out, "ca.crt"))
}

// serviceNames su servisi koji dobijaju sopstveni sertifikat (US-68). Imena su
// ona iz docker-compose.yml, jer se servisi u Docker mrezi zovu po njima.
var serviceNames = []string{"users", "files", "notifications", "sharing", "analytics"}

// leaf opisuje jedan sertifikat servera koji se pravi.
type leaf struct {
	file string   // osnova imena fajla: <file>.crt i <file>.key
	dns  []string // imena za koja sertifikat vazi
}

func leaves() []leaf {
	out := []leaf{{file: "localhost", dns: []string{"localhost"}}}
	for _, name := range serviceNames {
		// Ime servisa za pozive u Docker mrezi, localhost za healthcheck u kontejneru.
		out = append(out, leaf{file: name, dns: []string{name, "localhost"}})
	}
	return out
}

func run(dir string, force bool, now time.Time) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	ca, caKey, newCA, err := loadOrCreateCA(dir, force, now)
	if err != nil {
		return err
	}

	// Prave se samo sertifikati koji nedostaju; -force prepisuje sve.
	made := 0
	for _, l := range leaves() {
		crt, key := filepath.Join(dir, l.file+".crt"), filepath.Join(dir, l.file+".key")
		if !force && !newCA && exists(crt) && exists(key) {
			continue
		}
		if err := issueLeaf(ca, caKey, l, crt, key, now); err != nil {
			return err
		}
		made++
		fmt.Println("napravljen:", l.file+".crt", "(vazi za "+strings.Join(l.dns, ", ")+")")
	}
	if made == 0 {
		return errors.New("sertifikati vec postoje (za nove pokreni sa -force)")
	}
	return nil
}

// loadOrCreateCA koristi postojeci CA iz ca.crt i ca.key, ako ga ima i nije
// zadat -force; inace pravi novi. newCA kaze da je CA nov (tada se svi
// sertifikati prave iznova, jer stari nisu potpisani njime).
func loadOrCreateCA(dir string, force bool, now time.Time) (*x509.Certificate, *ecdsa.PrivateKey, bool, error) {
	crtPath, keyPath := filepath.Join(dir, "ca.crt"), filepath.Join(dir, "ca.key")
	if !force && (exists(crtPath) || exists(keyPath)) {
		ca, key, err := loadCA(crtPath, keyPath)
		if err != nil {
			return nil, nil, false, fmt.Errorf("postojeci CA se ne moze ucitati (%w); za novi pokreni sa -force", err)
		}
		return ca, key, false, nil
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, false, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: "File Storage Platform - lokalni razvojni CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(2, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true, // CA potpisuje samo serverske sertifikate, ne druge CA
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, false, err
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, false, err
	}
	if err := writePEM(crtPath, "CERTIFICATE", der, 0o644); err != nil {
		return nil, nil, false, err
	}
	if err := writeKey(keyPath, key); err != nil {
		return nil, nil, false, err
	}
	return ca, key, true, nil
}

func loadCA(crtPath, keyPath string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	crtPEM, err := os.ReadFile(crtPath)
	if err != nil {
		return nil, nil, fmt.Errorf("ca.crt: %w", err)
	}
	crtBlock, _ := pem.Decode(crtPEM)
	if crtBlock == nil {
		return nil, nil, errors.New("ca.crt nije PEM")
	}
	ca, err := x509.ParseCertificate(crtBlock.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("ca.crt: %w", err)
	}

	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, nil, fmt.Errorf("ca.key: %w", err)
	}
	keyBlock, _ := pem.Decode(keyPEM)
	if keyBlock == nil {
		return nil, nil, errors.New("ca.key nije PEM")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(keyBlock.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("ca.key: %w", err)
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok {
		return nil, nil, errors.New("ca.key nije ECDSA kljuc")
	}
	return ca, key, nil
}

// issueLeaf pravi kljuc i sertifikat servera potpisan CA-om i upisuje ih u crt i key.
func issueLeaf(ca *x509.Certificate, caKey *ecdsa.PrivateKey, l leaf, crtPath, keyPath string, now time.Time) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: l.dns[0]},
		DNSNames:     l.dns,
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1"), net.IPv6loopback},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.AddDate(0, 0, 397), // pretrazivaci ne prihvataju duze od 398 dana
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		return err
	}
	if err := writePEM(crtPath, "CERTIFICATE", der, 0o644); err != nil {
		return err
	}
	return writeKey(keyPath, key)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		panic(err)
	}
	return n
}

func writeKey(path string, key *ecdsa.PrivateKey) error {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	// 0644 a ne 0600: kontejneri (nginx, gateway, servisi) rade kao drugi korisnik i
	// moraju da procitaju kljuc preko bind mount-a. Kljuc vazi samo za lokalni razvoj.
	return writePEM(path, "PRIVATE KEY", der, 0o644)
}

func writePEM(path, typ string, der []byte, mode os.FileMode) error {
	return os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), mode)
}
