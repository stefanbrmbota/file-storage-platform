package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/client"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/service"
)

// fakeGroups belezi pozive i vraca zadatu gresku.
type fakeGroups struct {
	err   error
	calls []string
}

func (f *fakeGroups) Create(_ context.Context, userID, name string) (model.Group, error) {
	f.calls = append(f.calls, "create "+userID+" "+name)
	return model.Group{ID: "g1", Name: name, OwnerID: userID, CreatedAt: time.Unix(0, 0).UTC(), Role: model.RoleOwner}, f.err
}

func (f *fakeGroups) List(_ context.Context, userID string) ([]model.Group, error) {
	f.calls = append(f.calls, "list "+userID)
	return nil, f.err
}

func (f *fakeGroups) Get(_ context.Context, userID, groupID string) (model.GroupDetails, error) {
	f.calls = append(f.calls, "get "+userID+" "+groupID)
	return model.GroupDetails{Group: model.Group{ID: groupID, OwnerID: userID}}, f.err
}

func (f *fakeGroups) AddMemberByEmail(_ context.Context, userID, groupID, email string) (string, error) {
	f.calls = append(f.calls, "add "+userID+" "+groupID+" "+email)
	return "u2", f.err
}

func (f *fakeGroups) RemoveMember(_ context.Context, userID, groupID, memberID string) error {
	f.calls = append(f.calls, "remove "+userID+" "+groupID+" "+memberID)
	return f.err
}

func serve(t *testing.T, s GroupService, method, path, body, userID string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	RegisterGroups(mux, s)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if userID != "" {
		req.Header.Set(headerUserID, userID)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestGroupRoutesPassIdentityFromHeader(t *testing.T) {
	cases := []struct {
		method, path, body string
		status             int
		call               string
	}{
		{"POST", "/groups", `{"name":"Tim"}`, http.StatusCreated, "create ana Tim"},
		{"GET", "/groups", "", http.StatusOK, "list ana"},
		{"GET", "/groups/g1", "", http.StatusOK, "get ana g1"},
		{"POST", "/groups/g1/members", `{"email":"marko@example.com"}`, http.StatusCreated, "add ana g1 marko@example.com"},
		{"DELETE", "/groups/g1/members/u2", "", http.StatusNoContent, "remove ana g1 u2"},
	}
	for _, c := range cases {
		f := &fakeGroups{}
		rec := serve(t, f, c.method, c.path, c.body, "ana")
		if rec.Code != c.status {
			t.Errorf("%s %s: status = %d, ocekivano %d (%s)", c.method, c.path, rec.Code, c.status, rec.Body.String())
		}
		if len(f.calls) != 1 || f.calls[0] != c.call {
			t.Errorf("%s %s: pozivi = %v", c.method, c.path, f.calls)
		}
		if c.status != http.StatusNoContent && rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s: nedostaje Cache-Control: no-store", c.method, c.path)
		}
	}
}

func TestGroupResponses(t *testing.T) {
	rec := serve(t, &fakeGroups{}, "GET", "/groups", "", "ana")
	if strings.TrimSpace(rec.Body.String()) != `{"groups":[]}` {
		t.Errorf("prazna lista = %s", rec.Body.String())
	}
	rec = serve(t, &fakeGroups{}, "GET", "/groups/g1", "", "ana")
	var d model.GroupDetails
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil || d.Members == nil || !strings.Contains(rec.Body.String(), `"members":[]`) {
		t.Errorf("detalji = %s", rec.Body.String())
	}
	rec = serve(t, &fakeGroups{}, "POST", "/groups/g1/members", `{"email":"marko@example.com"}`, "ana")
	if strings.TrimSpace(rec.Body.String()) != `{"userId":"u2"}` {
		t.Errorf("dodat clan = %s", rec.Body.String())
	}
}

func TestGroupRoutesRequireUser(t *testing.T) {
	for _, userID := range []string{"", "   ", strings.Repeat("x", 129)} {
		f := &fakeGroups{}
		rec := serve(t, f, "GET", "/groups", "", userID)
		if rec.Code != http.StatusUnauthorized || len(f.calls) != 0 {
			t.Errorf("X-User-ID %q: status = %d, pozivi = %v", userID, rec.Code, f.calls)
		}
	}
}

func TestGroupBadBody(t *testing.T) {
	for _, body := range []string{"", "nije json", `{"name":"Tim","ownerId":"marko"}`, `{"name":"` + strings.Repeat("a", 2000) + `"}`} {
		f := &fakeGroups{}
		rec := serve(t, f, "POST", "/groups", body, "ana")
		if rec.Code != http.StatusBadRequest || len(f.calls) != 0 {
			t.Errorf("telo %.30q: status = %d, pozivi = %v", body, rec.Code, f.calls)
		}
	}
}

func TestGroupErrorMapping(t *testing.T) {
	cases := []struct {
		err    error
		status int
	}{
		{service.ErrMissingUser, http.StatusUnauthorized},
		{service.ErrInvalidName, http.StatusBadRequest},
		{service.ErrInvalidMember, http.StatusBadRequest},
		{client.ErrInvalidEmail, http.StatusBadRequest},
		{service.ErrForbidden, http.StatusForbidden},
		{service.ErrNotFound, http.StatusNotFound},
		{service.ErrMemberNotFound, http.StatusNotFound},
		{client.ErrUserNotFound, http.StatusNotFound},
		{fmt.Errorf("%w: dial tcp 10.0.0.9:8081", client.ErrUsersUnavailable), http.StatusServiceUnavailable},
		{errors.New("neo4j: bolt://10.0.0.7:7687 pao"), http.StatusInternalServerError},
	}
	for _, c := range cases {
		rec := serve(t, &fakeGroups{err: c.err}, "POST", "/groups/g1/members", `{"email":"marko@example.com"}`, "ana")
		if rec.Code != c.status {
			t.Errorf("%v: status = %d, ocekivano %d", c.err, rec.Code, c.status)
		}
		body := rec.Body.String()
		if !strings.Contains(body, `"error"`) || strings.Contains(body, "10.0.0.") || strings.Contains(body, "marko@") {
			t.Errorf("%v: telo %q otkriva interne detalje ili nije JSON greska", c.err, body)
		}
	}
}

// Gost (nije clan ni vlasnik) dobija isti odgovor kao za nepostojecu grupu.
func TestForeignGroupLooksLikeMissing(t *testing.T) {
	missing := serve(t, &fakeGroups{err: service.ErrNotFound}, "GET", "/groups/nepostoji", "", "petar")
	foreign := serve(t, &fakeGroups{err: service.ErrNotFound}, "GET", "/groups/g1", "", "petar")
	if missing.Code != foreign.Code || missing.Body.String() != foreign.Body.String() {
		t.Errorf("odgovori se razlikuju: %d %q / %d %q", missing.Code, missing.Body, foreign.Code, foreign.Body)
	}
}
