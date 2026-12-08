package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestShares_ReadsListAndSendsTokenAndOwner(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(InternalTokenHeader) != testToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/internal/resources/f1/shares" || r.URL.Query().Get("ownerId") != "ana" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"shares":[{"granteeId":"marko","permission":"READ"}]}`))
	}))
	defer srv.Close()

	got, err := NewSharingClient(srv.URL, testToken, time.Second).Shares(context.Background(), "ana", "f1")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].GranteeID != "marko" || got[0].Permission != "READ" {
		t.Errorf("shares = %+v", got)
	}
}

func TestShares_NotSharedIsEmptyListNotNil(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"shares":null}`))
	}))
	defer srv.Close()

	got, err := NewSharingClient(srv.URL, testToken, time.Second).Shares(context.Background(), "ana", "f1")
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("got %v, %v; want empty list", got, err)
	}
}

// Svaki neuspeh (pad, pogrešan status, loš JSON, timeout) je ErrSharingUnavailable,
// pa pozivalac uvek primenjuje isti fallback.
func TestShares_EveryFailureIsUnavailable(t *testing.T) {
	answer := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(status)
			_, _ = w.Write([]byte(body))
		}
	}
	hang := func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}
	tests := []struct {
		name string
		h    http.HandlerFunc
	}{
		{"500", answer(http.StatusInternalServerError, `{"error":"x"}`)},
		{"404 (ruta jos ne postoji)", answer(http.StatusNotFound, "")},
		{"401", answer(http.StatusUnauthorized, "")},
		{"los JSON", answer(http.StatusOK, `{"shares":`)},
		{"timeout", hang},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.h)
			defer srv.Close()
			start := time.Now()
			_, err := NewSharingClient(srv.URL, testToken, 100*time.Millisecond).Shares(context.Background(), "ana", "f1")
			if !errors.Is(err, ErrSharingUnavailable) {
				t.Fatalf("err = %v, want ErrSharingUnavailable", err)
			}
			if time.Since(start) > time.Second {
				t.Errorf("poziv je cekao %v, rok je 100ms", time.Since(start))
			}
		})
	}

	srv := httptest.NewServer(answer(http.StatusOK, "{}"))
	srv.Close() // Sharing ne radi
	if _, err := NewSharingClient(srv.URL, testToken, time.Second).Shares(context.Background(), "ana", "f1"); !errors.Is(err, ErrSharingUnavailable) {
		t.Fatalf("Sharing ne radi: err = %v", err)
	}
}
