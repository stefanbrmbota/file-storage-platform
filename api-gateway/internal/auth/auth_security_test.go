package auth

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/stefanbrmbota/file-storage-platform/pkg/seclog"
)

// newLoggedAuth pravi Authenticator ciji se zapisi hvataju u bafer.
func newLoggedAuth(t *testing.T, users http.Handler) (*Authenticator, *bytes.Buffer) {
	t.Helper()
	srv := httptest.NewServer(users)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	var buf bytes.Buffer
	return New(secret, u, time.Second, seclog.NewLogger(&buf)), &buf
}

func lastRecord(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	var m map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &m); err != nil {
		t.Fatalf("zapis nije JSON: %q", buf.String())
	}
	return m
}

func TestRejectedTokensAreLoggedWithReason(t *testing.T) {
	other := []byte("druga-tajna-druga-tajna-druga-tajna")
	cases := []struct {
		name, authz, reason string
		userID              string
	}{
		{"missing", "", "missing", ""},
		{"prazan bearer", "Bearer ", "missing", ""},
		{"malformed", "Bearer abc.def.ghi", "malformed", ""},
		{"bez sub", "Bearer " + makeToken(t, tokenOpts{role: RoleUser, jti: "j"}), "malformed", ""},
		{"bad_signature", "Bearer " + makeToken(t, tokenOpts{sub: "u1", role: RoleUser, jti: "j", key: other}), "bad_signature", ""},
		{"alg none", "Bearer " + makeToken(t, tokenOpts{sub: "u1", role: RoleUser, jti: "j", method: jwt.SigningMethodNone, key: jwt.UnsafeAllowNoneSignatureType}), "bad_signature", ""},
		{"HS512", "Bearer " + makeToken(t, tokenOpts{sub: "u1", role: RoleUser, jti: "j", method: jwt.SigningMethodHS512}), "bad_signature", ""},
		{"expired", "Bearer " + makeToken(t, tokenOpts{sub: "u7", role: RoleUser, jti: "j", exp: -time.Minute}), "expired", "u7"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, logs := newLoggedAuth(t, &fakeUsers{})
			rec, _ := serve(a.Require, tc.authz)
			if rec.Code != http.StatusUnauthorized || errMsg(t, rec) != "unauthorized" {
				t.Fatalf("klijent mora dobiti opsti 401, dobio %d", rec.Code)
			}
			m := lastRecord(t, logs)
			if m["event"] != "token_rejected" || m["reason"] != tc.reason || m["level"] != "WARN" {
				t.Errorf("zapis: %v", m)
			}
			if m["method"] != "GET" || m["path"] != "/api/folders/x/contents" || m["ip"] == nil || m["ip"] == "" {
				t.Errorf("nedostaju ip/method/path: %v", m)
			}
			if tc.userID == "" && m["userId"] != nil {
				t.Errorf("userId se ne loguje bez provere potpisa: %v", m)
			}
			if tc.userID != "" && m["userId"] != tc.userID {
				t.Errorf("userId = %v", m["userId"])
			}
			if tok := strings.TrimPrefix(tc.authz, "Bearer "); tok != "" && strings.Contains(logs.String(), tok) {
				t.Errorf("token je u logu: %s", logs.String())
			}
		})
	}
}

func TestRevokedTokenIsLogged(t *testing.T) {
	a, logs := newLoggedAuth(t, &fakeUsers{revoked: map[string]bool{"jti-1": true}})
	tok := validToken(t, RoleUser)
	rec, _ := serve(a.Require, "Bearer "+tok)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
	m := lastRecord(t, logs)
	if m["event"] != "token_rejected" || m["reason"] != "revoked" || m["userId"] != "u1" {
		t.Errorf("zapis: %v", m)
	}
	if strings.Contains(logs.String(), tok) || strings.Contains(logs.String(), "jti-1") {
		t.Errorf("token/jti u logu: %s", logs.String())
	}
}

func TestPathInLogHasNoQuery(t *testing.T) {
	a, logs := newLoggedAuth(t, &fakeUsers{})
	req := httptest.NewRequest(http.MethodGet, "/api/search?q=tajna&token=abc", nil)
	rec := httptest.NewRecorder()
	a.Require(http.NotFoundHandler()).ServeHTTP(rec, req)
	if m := lastRecord(t, logs); m["path"] != "/api/search" {
		t.Errorf("path = %v", m["path"])
	}
	if strings.Contains(logs.String(), "tajna") || strings.Contains(logs.String(), "token=abc") {
		t.Errorf("query je u logu: %s", logs.String())
	}
}

func TestWrongRoleIsLoggedAsAccessDenied(t *testing.T) {
	a, logs := newLoggedAuth(t, &fakeUsers{})
	rec, _ := serve(a.RequireAdmin, "Bearer "+validToken(t, RoleUser))
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d", rec.Code)
	}
	m := lastRecord(t, logs)
	if m["event"] != "access_denied" || m["reason"] != "role" || m["userId"] != "u1" ||
		m["role"] != "USER" || m["requiredRole"] != "ADMIN" || m["path"] != "/api/folders/x/contents" {
		t.Errorf("zapis: %v", m)
	}
}

func TestValidTokenLogsNothing(t *testing.T) {
	a, logs := newLoggedAuth(t, &fakeUsers{})
	if rec, _ := serve(a.Require, "Bearer "+validToken(t, RoleUser)); rec.Code != http.StatusOK {
		t.Fatalf("status = %d", rec.Code)
	}
	if logs.Len() != 0 {
		t.Errorf("uspesan zahtev ne ostavlja bezbednosni zapis: %s", logs.String())
	}
}

