package main

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCertificatesAreValidForLocalhost(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	if err := run(dir, false, now); err != nil {
		t.Fatal(err)
	}

	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, "localhost.crt"), filepath.Join(dir, "localhost.key"))
	if err != nil {
		t.Fatalf("kljuc i sertifikat se ne slazu: %v", err)
	}
	leaf, _ := x509.ParseCertificate(pair.Certificate[0])

	caPEM, _ := os.ReadFile(filepath.Join(dir, "ca.crt"))
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatal("ca.crt nije ispravan")
	}
	for _, host := range []string{"localhost", "127.0.0.1", "::1"} {
		if _, err := leaf.Verify(x509.VerifyOptions{DNSName: host, Roots: roots, CurrentTime: now}); err != nil {
			t.Errorf("%s: %v", host, err)
		}
	}
	if _, err := leaf.Verify(x509.VerifyOptions{DNSName: "example.com", Roots: roots, CurrentTime: now}); err == nil {
		t.Error("sertifikat ne sme da vazi za druge domene")
	}
	if leaf.NotAfter.Sub(now) > 398*24*time.Hour {
		t.Errorf("sertifikat vazi predugo: %v", leaf.NotAfter)
	}
}

func TestDoesNotOverwriteWithoutForce(t *testing.T) {
	dir := t.TempDir()
	if err := run(dir, false, time.Now()); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(dir, "localhost.key"))
	if err := run(dir, false, time.Now()); err == nil {
		t.Fatal("ocekivana greska kad sertifikati vec postoje")
	}
	after, _ := os.ReadFile(filepath.Join(dir, "localhost.key"))
	if string(before) != string(after) {
		t.Fatal("kljuc je prepisan bez -force")
	}
	if err := run(dir, true, time.Now()); err != nil {
		t.Fatalf("-force: %v", err)
	}
}

// verifyFor proverava da sertifikat <name>.crt iz dir vazi za dnsName, kroz CA iz dir.
func verifyFor(t *testing.T, dir, name, dnsName string, now time.Time) error {
	t.Helper()
	pair, err := tls.LoadX509KeyPair(filepath.Join(dir, name+".crt"), filepath.Join(dir, name+".key"))
	if err != nil {
		t.Fatalf("%s: kljuc i sertifikat se ne slazu: %v", name, err)
	}
	leaf, _ := x509.ParseCertificate(pair.Certificate[0])
	caPEM, _ := os.ReadFile(filepath.Join(dir, "ca.crt"))
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(caPEM)
	_, err = leaf.Verify(x509.VerifyOptions{DNSName: dnsName, Roots: roots, CurrentTime: now, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}})
	return err
}

func TestServiceCertificatesAreValidForOwnNameAndLocalhostOnly(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	if err := run(dir, false, now); err != nil {
		t.Fatal(err)
	}

	for _, name := range serviceNames {
		for _, host := range []string{name, "localhost", "127.0.0.1"} {
			if err := verifyFor(t, dir, name, host, now); err != nil {
				t.Errorf("%s.crt za %s: %v", name, host, err)
			}
		}
		for _, other := range serviceNames {
			if other == name {
				continue
			}
			if err := verifyFor(t, dir, name, other, now); err == nil {
				t.Errorf("%s.crt ne sme da vazi za servis %s", name, other)
			}
		}
	}
}

func TestExistingCAIsReusedAndExistingFilesKept(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	if err := run(dir, false, now); err != nil {
		t.Fatal(err)
	}
	read := func(name string) []byte {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	caBefore, localhostBefore, filesBefore := read("ca.crt"), read("localhost.key"), read("files.key")

	// Stanje posle US-67: postoje CA i localhost, a sertifikata servisa nema (ovde brisemo samo users).
	for _, f := range []string{"users.crt", "users.key"} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil {
			t.Fatal(err)
		}
	}
	if err := run(dir, false, now); err != nil {
		t.Fatalf("nedostajuci sertifikat se pravi: %v", err)
	}

	if !bytes.Equal(caBefore, read("ca.crt")) {
		t.Error("CA mora ostati isti, da ga ne treba ponovo dodavati u poverene")
	}
	if !bytes.Equal(localhostBefore, read("localhost.key")) || !bytes.Equal(filesBefore, read("files.key")) {
		t.Error("postojeci sertifikati se ne prepisuju")
	}
	if err := verifyFor(t, dir, "users", "users", now); err != nil {
		t.Errorf("novi users.crt mora biti potpisan postojecim CA: %v", err)
	}
}

func TestForceCreatesNewCAAndAllCertificates(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	_ = run(dir, false, now)
	caBefore, _ := os.ReadFile(filepath.Join(dir, "ca.crt"))
	usersBefore, _ := os.ReadFile(filepath.Join(dir, "users.key"))

	if err := run(dir, true, now); err != nil {
		t.Fatal(err)
	}
	caAfter, _ := os.ReadFile(filepath.Join(dir, "ca.crt"))
	usersAfter, _ := os.ReadFile(filepath.Join(dir, "users.key"))
	if bytes.Equal(caBefore, caAfter) || bytes.Equal(usersBefore, usersAfter) {
		t.Error("-force pravi novi CA i sve sertifikate iznova")
	}
	if err := verifyFor(t, dir, "users", "users", now); err != nil {
		t.Errorf("posle -force sve mora da se slaze: %v", err)
	}
}

func TestMissingCAKeyIsReportedNotReplaced(t *testing.T) {
	dir := t.TempDir()
	_ = run(dir, false, time.Now())
	caBefore, _ := os.ReadFile(filepath.Join(dir, "ca.crt"))
	_ = os.Remove(filepath.Join(dir, "ca.key"))
	_ = os.Remove(filepath.Join(dir, "users.crt"))

	err := run(dir, false, time.Now())
	if err == nil || !bytes.Contains([]byte(err.Error()), []byte("-force")) {
		t.Fatalf("err = %v, ocekivana greska sa uputom za -force", err)
	}
	caAfter, _ := os.ReadFile(filepath.Join(dir, "ca.crt"))
	if !bytes.Equal(caBefore, caAfter) {
		t.Error("CA se ne sme tiho zameniti")
	}
}
