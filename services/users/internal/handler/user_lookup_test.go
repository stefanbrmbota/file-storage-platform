package handler

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stefanbrmbota/file-storage-platform/services/users/internal/service"
)

type fakeLookuper struct {
	res      service.UserLookup
	err      error
	gotEmail string
}

func (f *fakeLookuper) LookupByEmail(_ context.Context, email string) (service.UserLookup, error) {
	f.gotEmail = email
	return f.res, f.err
}

func lookup(h http.Handler, body string, headers map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/internal/users/lookup", strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestUserLookupHandler(t *testing.T) {
	f := &fakeLookuper{res: service.UserLookup{ID: "u-ana", Active: true}}
	rec := lookup(UserLookupHandler(f), `{"email":"ana@example.com"}`, nil)
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"id":"u-ana","active":true}` {
		t.Fatalf("status = %d, telo = %s", rec.Code, rec.Body)
	}
	if f.gotEmail != "ana@example.com" {
		t.Errorf("servis dobio %q", f.gotEmail)
	}
}

func TestUserLookupHandlerErrors(t *testing.T) {
	cases := map[string]struct {
		body string
		err  error
		want int
	}{
		"nije JSON":       {`email=a@b.c`, nil, http.StatusBadRequest},
		"nepoznato polje": {`{"email":"a@b.c","admin":true}`, nil, http.StatusBadRequest},
		"predugacko telo": {`{"email":"` + strings.Repeat("a", 2000) + `"}`, nil, http.StatusBadRequest},
		"neispravan mejl": {`{"email":"x"}`, service.ErrInvalidEmail, http.StatusBadRequest},
		"nepostojeci":     {`{"email":"nema@example.com"}`, service.ErrUserNotFound, http.StatusNotFound},
		"baza ne radi":    {`{"email":"a@example.com"}`, errors.New("mongo: 10.0.0.9 refused"), http.StatusServiceUnavailable},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			rec := lookup(UserLookupHandler(&fakeLookuper{err: c.err}), c.body, nil)
			if rec.Code != c.want {
				t.Fatalf("status = %d, ocekivano %d", rec.Code, c.want)
			}
			if strings.Contains(rec.Body.String(), "10.0.0.9") {
				t.Errorf("interni detalji u odgovoru: %s", rec.Body)
			}
		})
	}
}

// Ruta je iza RequireInternalToken: bez ispravnog X-Internal-Token nema odgovora.
func TestUserLookupRequiresInternalToken(t *testing.T) {
	token := strings.Repeat("t", MinInternalTokenLen)
	protect, err := RequireInternalToken(token)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeLookuper{res: service.UserLookup{ID: "u-ana", Active: true}}
	h := protect(UserLookupHandler(f))

	if rec := lookup(h, `{"email":"ana@example.com"}`, nil); rec.Code != http.StatusUnauthorized || f.gotEmail != "" {
		t.Fatalf("bez tokena: status = %d, servis pozvan = %v", rec.Code, f.gotEmail != "")
	}
	if rec := lookup(h, `{"email":"ana@example.com"}`, map[string]string{InternalTokenHeader: "pogresan"}); rec.Code != http.StatusUnauthorized {
		t.Fatalf("pogresan token: status = %d", rec.Code)
	}
	if rec := lookup(h, `{"email":"ana@example.com"}`, map[string]string{InternalTokenHeader: token}); rec.Code != http.StatusOK {
		t.Fatalf("ispravan token: status = %d", rec.Code)
	}
}
