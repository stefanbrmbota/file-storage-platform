package client

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/pkg/tlsutil"
)

const token = "interni-token-interni-token-interni-1"

func fakeUsers(t *testing.T, h http.HandlerFunc) *UsersClient {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return NewUsersClient(srv.URL, token, time.Second)
}

func TestLookupByEmailSendsTokenAndEmailInBody(t *testing.T) {
	var gotPath, gotToken, gotEmail, gotQuery string
	c := fakeUsers(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath, gotToken, gotQuery = r.URL.Path, r.Header.Get(InternalTokenHeader), r.URL.RawQuery
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotEmail = body["email"]
		_, _ = w.Write([]byte(`{"id":"u-ana","active":true}`))
	})

	id, err := c.LookupByEmail(t.Context(), "ana@example.com")
	if err != nil || id != "u-ana" {
		t.Fatalf("id = %q, err = %v", id, err)
	}
	if gotPath != "/internal/users/lookup" || gotToken != token || gotEmail != "ana@example.com" {
		t.Errorf("Users dobio path=%q token=%q email=%q", gotPath, gotToken, gotEmail)
	}
	if gotQuery != "" {
		t.Errorf("mejl ne sme u URL: %q", gotQuery)
	}
}

func TestInactiveAndMissingAreTheSame(t *testing.T) {
	inactive := fakeUsers(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"id":"u-marko","active":false}`))
	})
	missing := fakeUsers(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	for name, c := range map[string]*UsersClient{"neaktivan": inactive, "nepostojeci": missing} {
		if _, err := c.LookupByEmail(t.Context(), "x@example.com"); !errors.Is(err, ErrUserNotFound) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestLookupErrors(t *testing.T) {
	cases := map[string]struct {
		h    http.HandlerFunc
		want error
	}{
		"400":                {func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadRequest) }, ErrInvalidEmail},
		"401 (los token)":    {func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) }, ErrUsersUnavailable},
		"503":                {func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }, ErrUsersUnavailable},
		"neispravan odgovor": {func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(`{"active":true}`)) }, ErrUsersUnavailable},
		"spor": {func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(3 * time.Second):
			case <-r.Context().Done():
			}
		}, ErrUsersUnavailable},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := fakeUsers(t, c.h).LookupByEmail(t.Context(), "a@example.com"); !errors.Is(err, c.want) {
				t.Errorf("ocekivano %v, dobijeno %v", c.want, err)
			}
		})
	}
}

func TestUsersDown(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if _, err := NewUsersClient(url, token, time.Second).LookupByEmail(t.Context(), "a@example.com"); !errors.Is(err, ErrUsersUnavailable) {
		t.Errorf("Users ne radi: %v", err)
	}
}

// TestLookupAgainstRealUsers radi samo sa pravim Users servisom:
//
//	SHARING_TEST_USERS_URL=https://users:8081 SHARING_TEST_CA_FILE=/certs/ca.crt //	SHARING_TEST_INTERNAL_TOKEN=... SHARING_TEST_EMAIL=admin@example.com go test ./internal/client/
func TestLookupAgainstRealUsers(t *testing.T) {
	url := os.Getenv("SHARING_TEST_USERS_URL")
	if url == "" {
		t.Skip("SHARING_TEST_USERS_URL nije postavljen")
	}
	c := NewUsersClient(url, os.Getenv("SHARING_TEST_INTERNAL_TOKEN"), 5*time.Second)
	// Preko HTTPS-a (US-68): CA kojem se veruje, kao u main.go.
	if ca := os.Getenv("SHARING_TEST_CA_FILE"); ca != "" {
		h, err := tlsutil.NewClient(ca, 5*time.Second, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			t.Fatal(err)
		}
		c.WithHTTPClient(h)
	}
	if id, err := c.LookupByEmail(t.Context(), os.Getenv("SHARING_TEST_EMAIL")); err != nil || id == "" {
		t.Fatalf("postojeci mejl: id = %q, err = %v", id, err)
	}
	if _, err := c.LookupByEmail(t.Context(), "sigurno-ne-postoji@example.com"); !errors.Is(err, ErrUserNotFound) {
		t.Errorf("nepostojeci mejl: %v", err)
	}
	c.token = "pogresan-token"
	if _, err := c.LookupByEmail(t.Context(), "a@example.com"); !errors.Is(err, ErrUsersUnavailable) {
		t.Errorf("pogresan token: %v", err)
	}
}
