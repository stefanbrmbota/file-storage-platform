// Package client su HTTP klijenti za pozive drugih servisa.
package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// InternalTokenHeader nosi zajednicku tajnu koju traze interne rute drugih
// servisa (isto zaglavlje koje proverava Users servis).
const InternalTokenHeader = "X-Internal-Token"

// maxLookupResponse ogranicava odgovor Users servisa ({"id","active"}).
const maxLookupResponse = 4 << 10

var (
	// ErrUserNotFound znaci da aktivan korisnik sa tim mejlom ne postoji.
	// Nepostojeci i neaktivan nalog daju istu gresku (design D5), da se
	// deljenjem ne moze proveriti da li neki mejl ima nalog.
	ErrUserNotFound = errors.New("client: korisnik nije pronadjen")
	// ErrInvalidEmail znaci da mejl nije ispravnog oblika.
	ErrInvalidEmail = errors.New("client: neispravan email")
	// ErrUsersUnavailable znaci da Users servis nije odgovorio na vreme ili je
	// vratio neocekivanu gresku; zahtev se tada odbija (503).
	ErrUsersUnavailable = errors.New("client: users servis nije dostupan")
)

// UsersClient poziva internu rutu Users servisa (design 5.4, S4):
//
//	POST /internal/users/lookup  {"email": "..."} -> {"id", "active"} | 404
//
// Svaki poziv salje interni token i ima svoj timeout. Mejl ide u telo, ne u
// URL, i ne loguje se.
type UsersClient struct {
	baseURL string
	token   string
	http    *http.Client
	timeout time.Duration
}

// NewUsersClient pravi klijent; timeout vazi za svaki poziv posebno.
func NewUsersClient(baseURL, internalToken string, timeout time.Duration) *UsersClient {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &UsersClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   internalToken,
		http:    &http.Client{Timeout: timeout},
		timeout: timeout,
	}
}

// WithHTTPClient menja HTTP klijent (US-68): za pozive preko TLS-a sa CA iz
// konfiguracije (tlsutil.NewClient). Klijent mora imati svoj timeout.
func (c *UsersClient) WithHTTPClient(h *http.Client) *UsersClient {
	c.http = h
	return c
}

// LookupByEmail vraca ID aktivnog korisnika sa datim mejlom.
func (c *UsersClient) LookupByEmail(ctx context.Context, email string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	body, err := json.Marshal(map[string]string{"email": email})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/internal/users/lookup", bytes.NewReader(body))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUsersUnavailable, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(InternalTokenHeader, c.token)

	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUsersUnavailable, unwrapURLError(err))
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return "", ErrUserNotFound
	case http.StatusBadRequest:
		return "", ErrInvalidEmail
	default:
		return "", fmt.Errorf("%w: status %d", ErrUsersUnavailable, resp.StatusCode)
	}

	var out struct {
		ID     string `json:"id"`
		Active bool   `json:"active"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxLookupResponse)).Decode(&out); err != nil || out.ID == "" {
		return "", fmt.Errorf("%w: neispravan odgovor", ErrUsersUnavailable)
	}
	if !out.Active {
		return "", ErrUserNotFound
	}
	return out.ID, nil
}

// unwrapURLError skida url.Error omotac, da adresa zahteva ne ide u log.
func unwrapURLError(err error) error {
	var uerr interface{ Unwrap() error }
	if errors.As(err, &uerr) {
		if inner := uerr.Unwrap(); inner != nil {
			return inner
		}
	}
	return err
}
