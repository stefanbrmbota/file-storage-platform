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

// fakeShares belezi pozive i vraca zadatu gresku.
type fakeShares struct {
	err      error
	previous string // PreviousPermission za Grant
	calls    []string
	shares   []model.Share
}

func (f *fakeShares) Grant(_ context.Context, ownerID, resourceID string, to service.Target, permission string) (model.GrantResult, error) {
	f.calls = append(f.calls, fmt.Sprintf("grant %s %s email=%s group=%s user=%s %s", ownerID, resourceID, to.Email, to.GroupID, to.UserID, permission))
	share := model.Share{ResourceID: resourceID, GranteeType: model.GranteeUser, GranteeID: "u2", Permission: permission, GrantedBy: ownerID, GrantedAt: time.Unix(0, 0).UTC()}
	return model.GrantResult{Share: share, PreviousPermission: f.previous}, f.err
}

func (f *fakeShares) Revoke(_ context.Context, ownerID, resourceID, granteeType, granteeID string) error {
	f.calls = append(f.calls, "revoke "+ownerID+" "+resourceID+" "+granteeType+" "+granteeID)
	return f.err
}

func (f *fakeShares) SharedWithMe(_ context.Context, userID string) ([]model.SharedResource, error) {
	f.calls = append(f.calls, "with-me "+userID)
	return nil, f.err
}

func (f *fakeShares) SharesOf(_ context.Context, ownerID, resourceID string) ([]model.Share, error) {
	f.calls = append(f.calls, "of "+ownerID+" "+resourceID)
	return f.shares, f.err
}

func (f *fakeShares) ListShares(_ context.Context, userID, resourceID string) ([]model.Share, error) {
	f.calls = append(f.calls, "list "+userID+" "+resourceID)
	return f.shares, f.err
}

func serveShares(t *testing.T, s ShareService, method, path, body, userID string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	RegisterShares(mux, s)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if userID != "" {
		req.Header.Set(headerUserID, userID)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func TestShareRoutesCallService(t *testing.T) {
	cases := []struct {
		method, path, body string
		status             int
		call               string
	}{
		{"POST", "/shares", `{"resourceId":"r1","email":"marko@example.com","permission":"READ"}`, 201, "grant ana r1 email=marko@example.com group= user= READ"},
		{"POST", "/shares", `{"resourceId":"r1","groupId":"g1","permission":"WRITE"}`, 201, "grant ana r1 email= group=g1 user= WRITE"},
		{"DELETE", "/shares/r1/users/u2", "", 204, "revoke ana r1 USER u2"},
		{"DELETE", "/shares/r1/groups/g1", "", 204, "revoke ana r1 GROUP g1"},
		{"GET", "/shares/with-me", "", 200, "with-me ana"},
		{"GET", "/shares/r1", "", 200, "list ana r1"},
	}
	for _, c := range cases {
		t.Run(c.method+" "+c.path, func(t *testing.T) {
			f := &fakeShares{}
			rec := serveShares(t, f, c.method, c.path, c.body, "ana")
			if rec.Code != c.status {
				t.Fatalf("status = %d, ocekivano %d, telo %s", rec.Code, c.status, rec.Body)
			}
			if len(f.calls) != 1 || f.calls[0] != c.call {
				t.Errorf("pozivi = %v, ocekivano %q", f.calls, c.call)
			}
			if c.status != 204 && rec.Header().Get("Cache-Control") != "no-store" {
				t.Error("odgovor treba da ima Cache-Control: no-store")
			}
		})
	}
}

func TestGrantStatusNewOrChanged(t *testing.T) {
	f := &fakeShares{previous: "READ"}
	rec := serveShares(t, f, "POST", "/shares", `{"resourceId":"r1","email":"m@example.com","permission":"WRITE"}`, "ana")
	if rec.Code != http.StatusOK {
		t.Errorf("izmena postojeceg deljenja: status = %d, ocekivano 200", rec.Code)
	}
	var got map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got["permission"] != "WRITE" || got["granteeType"] != "USER" || got["resourceId"] != "r1" {
		t.Errorf("telo = %v", got)
	}
}

func TestEmptyListsAreArrays(t *testing.T) {
	f := &fakeShares{}
	if body := serveShares(t, f, "GET", "/shares/with-me", "", "ana").Body.String(); body != "{\"items\":[]}\n" {
		t.Errorf("podeljeno sa mnom = %q", body)
	}
	if body := serveShares(t, f, "GET", "/shares/r1", "", "ana").Body.String(); body != "{\"shares\":[]}\n" {
		t.Errorf("deljenja = %q", body)
	}
}

func TestShareRoutesNeedUser(t *testing.T) {
	for _, c := range [][2]string{{"POST", "/shares"}, {"DELETE", "/shares/r1/users/u2"}, {"GET", "/shares/with-me"}, {"GET", "/shares/r1"}} {
		f := &fakeShares{}
		rec := serveShares(t, f, c[0], c[1], `{}`, "")
		if rec.Code != http.StatusUnauthorized || len(f.calls) != 0 {
			t.Errorf("%s %s bez korisnika: status %d, pozivi %v", c[0], c[1], rec.Code, f.calls)
		}
	}
}

func TestGrantRejectsBadBody(t *testing.T) {
	for name, body := range map[string]string{
		"nije JSON":       `nije json`,
		"nepoznato polje": `{"resourceId":"r1","userId":"u2","permission":"READ"}`,
		"preveliko":       `{"resourceId":"` + strings.Repeat("x", 2000) + `"}`,
	} {
		f := &fakeShares{}
		rec := serveShares(t, f, "POST", "/shares", body, "ana")
		if rec.Code != http.StatusBadRequest || len(f.calls) != 0 {
			t.Errorf("%s: status %d, pozivi %v", name, rec.Code, f.calls)
		}
	}
}

func TestShareErrorMapping(t *testing.T) {
	cases := []struct {
		err    error
		status int
		msg    string
	}{
		{service.ErrInvalidPermission, 400, "pravo mora biti READ ili WRITE"},
		{service.ErrInvalidGrantee, 400, "zadaj tacno jedno"},
		{service.ErrCannotShareRoot, 400, "koreni folder se ne deli"},
		{client.ErrInvalidEmail, 400, "neispravan email"},
		{service.ErrNotOwner, 403, "to moze samo vlasnik resursa"},
		{service.ErrResourceNotFound, 404, "resurs nije pronadjen"},
		{service.ErrGroupNotFound, 404, "grupa nije pronadjena"},
		{client.ErrUserNotFound, 404, "korisnik nije pronadjen"},
		{service.ErrShareNotFound, 404, "deljenje nije pronadjeno"},
		{fmt.Errorf("%w: status 500", client.ErrFilesUnavailable), 503, "servis trenutno nije dostupan"},
		{fmt.Errorf("%w: timeout", client.ErrUsersUnavailable), 503, "servis trenutno nije dostupan"},
		{errors.New("neo4j: connection refused bolt://neo4j:7687"), 500, "interna greska"},
	}
	for _, c := range cases {
		f := &fakeShares{err: c.err}
		rec := serveShares(t, f, "POST", "/shares", `{"resourceId":"r1","email":"m@example.com","permission":"READ"}`, "ana")
		var body map[string]string
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		if rec.Code != c.status || !strings.Contains(body["error"], c.msg) {
			t.Errorf("%v: status %d, telo %s", c.err, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "neo4j") || strings.Contains(rec.Body.String(), "bolt") {
			t.Errorf("interni detalji u odgovoru: %s", rec.Body)
		}
	}
}

func serveInternal(t *testing.T, s ShareLister, path, token string) *httptest.ResponseRecorder {
	t.Helper()
	mux := http.NewServeMux()
	RegisterInternal(mux, s, testToken)
	req := httptest.NewRequest("GET", path, nil)
	if token != "" {
		req.Header.Set(client.InternalTokenHeader, token)
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

const testToken = "interni-token-interni-token-interni-1"

func TestInternalSharesForFiles(t *testing.T) {
	f := &fakeShares{shares: []model.Share{
		{GranteeType: model.GranteeUser, GranteeID: "u2", Email: "m@example.com", Permission: "READ"},
		{GranteeType: model.GranteeGroup, GranteeID: "g1", GroupName: "Tim", Permission: "WRITE"},
	}}
	rec := serveInternal(t, f, "/internal/resources/r1/shares?ownerId=ana", testToken)
	if rec.Code != http.StatusOK || len(f.calls) != 1 || f.calls[0] != "of ana r1" {
		t.Fatalf("status %d, pozivi %v", rec.Code, f.calls)
	}
	var got struct {
		Shares []map[string]any `json:"shares"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.Shares) != 2 {
		t.Fatalf("telo = %s", rec.Body)
	}
	if got.Shares[0]["granteeId"] != "u2" || got.Shares[0]["permission"] != "READ" || got.Shares[1]["groupName"] != "Tim" {
		t.Errorf("deljenja = %v", got.Shares)
	}
	if strings.Contains(rec.Body.String(), "example.com") {
		t.Errorf("interna ruta ne vraca mejlove: %s", rec.Body)
	}
}

func TestInternalSharesNeedsTokenAndOwner(t *testing.T) {
	f := &fakeShares{}
	for name, token := range map[string]string{"bez tokena": "", "pogresan": "pogresan-token-koji-je-dovoljno-dugacak-1"} {
		if rec := serveInternal(t, f, "/internal/resources/r1/shares?ownerId=ana", token); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status %d", name, rec.Code)
		}
	}
	if rec := serveInternal(t, f, "/internal/resources/r1/shares", testToken); rec.Code != http.StatusBadRequest {
		t.Errorf("bez ownerId: status %d", rec.Code)
	}
	if len(f.calls) != 0 {
		t.Errorf("servis pozvan: %v", f.calls)
	}
	// Prekratka tajna u konfiguraciji: ruta je uvek zatvorena.
	mux := http.NewServeMux()
	RegisterInternal(mux, f, "kratko")
	req := httptest.NewRequest("GET", "/internal/resources/r1/shares?ownerId=ana", nil)
	req.Header.Set(client.InternalTokenHeader, "kratko")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("prekratka tajna: status %d", rec.Code)
	}
}
