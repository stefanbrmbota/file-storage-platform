// Program healthcheck proverava da li Go servis u istom kontejneru odgovara
// na GET /health (US-33, T-33.3).
//
// Image-i servisa su distroless (bez shell-a i curl-a), pa docker compose ne
// moze da pozove /health obicnom komandom. Zato se ovaj program gradi u build
// stage-u svakog Dockerfile-a i kopira kao /app/healthcheck:
//
//	healthcheck: ["CMD", "/app/healthcheck", "8081"]
//
// Kad je servis podešen za TLS (US-68, postavljen TLS_CERT_FILE), healthcheck ga
// zove preko https i proverava sertifikat prema CA iz TLS_CA_FILE (ime
// "localhost", koje je u sertifikatu svakog servisa); bez TLS_CERT_FILE zove http.
//
// Izlazni kod je 0 ako servis vrati 200, inace 1.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"time"
)

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "upotreba: healthcheck <port>")
		return 1
	}
	port, err := strconv.Atoi(args[0])
	if err != nil || port < 1 || port > 65535 {
		fmt.Fprintln(os.Stderr, "healthcheck: neispravan port")
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	scheme, client, err := clientFromEnv()
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck:", err)
		return 1
	}
	url := fmt.Sprintf("%s://127.0.0.1:%d/health", scheme, port)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck:", err)
		return 1
	}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, "healthcheck: servis ne odgovara")
		return 1
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "healthcheck: status", resp.StatusCode)
		return 1
	}
	return 0
}

// clientFromEnv bira http ili https prema tome da li je servis podešen za TLS.
// Za https se veruje samo CA iz TLS_CA_FILE, a ime u sertifikatu je "localhost";
// provera sertifikata se nikad ne isključuje.
func clientFromEnv() (string, *http.Client, error) {
	if os.Getenv("TLS_CERT_FILE") == "" {
		return "http", http.DefaultClient, nil
	}
	caFile := os.Getenv("TLS_CA_FILE")
	if caFile == "" {
		return "", nil, errors.New("TLS_CERT_FILE je postavljen, a TLS_CA_FILE nije")
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return "", nil, errors.New("TLS_CA_FILE se ne moze procitati")
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return "", nil, errors.New("TLS_CA_FILE ne sadrzi ispravan sertifikat")
	}
	return "https", &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "localhost", MinVersion: tls.VersionTLS12},
	}}, nil
}
