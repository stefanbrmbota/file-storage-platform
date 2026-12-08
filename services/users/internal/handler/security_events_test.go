package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stefanbrmbota/file-storage-platform/services/users/internal/model"
	"github.com/stefanbrmbota/file-storage-platform/services/users/internal/service"
)

// eventRecords vraca zapise sa poljem event iz loga.
func eventRecords(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		if line == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log nije JSON: %q", line)
		}
		if m["event"] != nil {
			out = append(out, m)
		}
	}
	return out
}

func oneEvent(t *testing.T, buf *bytes.Buffer, event string) map[string]any {
	t.Helper()
	recs := eventRecords(t, buf)
	if len(recs) != 1 || recs[0]["event"] != event {
		t.Fatalf("ocekivan jedan zapis %s, log: %s", event, buf.String())
	}
	return recs[0]
}

func TestInternalTokenRejectionIsLogged(t *testing.T) {
	for name, tc := range map[string]struct {
		token  string
		set    bool
		reason string
	}{
		"pogresan":  {"pogresan-token-pogresan-token-pogresan-token", true, "invalid_internal_token"},
		"nedostaje": {"", false, "missing_internal_token"},
	} {
		t.Run(name, func(t *testing.T) {
			buf := captureLog(t)
			mux := newInternalMux(t, &fakeReserver{}, &fakeReleaser{})
			if rec := postInternal(mux, "/internal/users/u1/quota/reserve?x=1", tc.token, tc.set); rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d", rec.Code)
			}
			m := oneEvent(t, buf, "token_rejected")
			if m["reason"] != tc.reason || m["path"] != "/internal/users/u1/quota/reserve" || m["method"] != "POST" || m["level"] != "WARN" {
				t.Errorf("zapis: %v", m)
			}
			if tc.set && strings.Contains(buf.String(), tc.token) || strings.Contains(buf.String(), testInternalToken) {
				t.Errorf("token je u logu: %s", buf.String())
			}
		})
	}
}

func TestValidInternalTokenLogsNoEvent(t *testing.T) {
	buf := captureLog(t)
	mux := newInternalMux(t, &fakeReserver{remaining: 90}, &fakeReleaser{})
	postInternal(mux, "/internal/users/u1/quota/reserve", testInternalToken, true)
	if len(eventRecords(t, buf)) != 0 {
		t.Errorf("uspesan interni poziv nije bezbednosni dogadjaj: %s", buf.String())
	}
}

func TestRequireRoleDenialIsLogged(t *testing.T) {
	buf := captureLog(t)
	h := RequireRole(model.RoleAdmin)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	req := httptest.NewRequest(http.MethodGet, "/admin/users", nil)
	req.Header.Set("X-User-ID", "u5")
	req = req.WithContext(ContextWithRole(req.Context(), model.RoleUser))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d", rec.Code)
	}
	m := oneEvent(t, buf, "access_denied")
	if m["reason"] != "role" || m["userId"] != "u5" || m["path"] != "/admin/users" {
		t.Errorf("zapis: %v", m)
	}
}

func TestAdminForbiddenIsLoggedAndViewsAreAdminActions(t *testing.T) {
	buf := captureLog(t)
	adminGet(AdminUsersHandler(&fakeAdminLister{err: service.ErrForbidden}), "/admin/users", "u5")
	m := oneEvent(t, buf, "access_denied")
	if m["reason"] != "not_admin" || m["userId"] != "u5" {
		t.Errorf("zapis: %v", m)
	}

	for action, h := range map[string]http.HandlerFunc{
		"list_users":          AdminUsersHandler(&fakeAdminLister{}),
		"list_quota_requests": AdminQuotaRequestsHandler(&fakeAdminLister{}),
	} {
		buf := captureLog(t)
		if rec := adminGet(h, "/admin/x", "adm1"); rec.Code != http.StatusOK {
			t.Fatalf("status = %d", rec.Code)
		}
		m := oneEvent(t, buf, "admin_action")
		if m["msg"] != "administratorska aktivnost" || m["action"] != action || m["adminId"] != "adm1" {
			t.Errorf("zapis: %v", m)
		}
	}
}

func TestQuotaDecisionForbiddenIsLogged(t *testing.T) {
	buf := captureLog(t)
	mux := http.NewServeMux()
	mux.Handle("POST /admin/quota-requests/{id}/approve", ApproveQuotaRequestHandler(&fakeDecider{err: service.ErrForbidden}))
	req := httptest.NewRequest(http.MethodPost, "/admin/quota-requests/r1/approve", nil)
	req.Header.Set("X-User-ID", "u5")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d", rec.Code)
	}
	if m := oneEvent(t, buf, "access_denied"); m["reason"] != "not_admin" || m["userId"] != "u5" {
		t.Errorf("zapis: %v", m)
	}
}

func TestLogoutRejectionsAreLogged(t *testing.T) {
	buf := captureLog(t)
	doLogout(&fakeLogouter{}, "")
	if m := oneEvent(t, buf, "token_rejected"); m["reason"] != "missing" {
		t.Errorf("zapis: %v", m)
	}

	buf = captureLog(t)
	rec := doLogout(&fakeLogouter{err: service.ErrInvalidAuthToken}, "Bearer jwt-tajni-token")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d", rec.Code)
	}
	if m := oneEvent(t, buf, "token_rejected"); m["reason"] != "invalid_token" {
		t.Errorf("zapis: %v", m)
	}
	if strings.Contains(buf.String(), "jwt-tajni-token") {
		t.Errorf("token je u logu: %s", buf.String())
	}
}

func TestPasswordChangeSecurityEventsAreLogged(t *testing.T) {
	cases := map[string]struct {
		err     error
		headers map[string]string
		event   string
		reason  string
	}{
		"nevazeci token":   {service.ErrInvalidAuthToken, authed(), "token_rejected", "invalid_token"},
		"pogresna lozinka": {service.ErrWrongPassword, authed(), "access_denied", "wrong_current_password"},
		"bez tokena":       {nil, map[string]string{"X-User-ID": "u1"}, "token_rejected", "missing"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			buf := captureLog(t)
			doChangePassword(&fakePasswordChanger{err: tc.err}, validPasswordBody, tc.headers)
			m := oneEvent(t, buf, tc.event)
			if m["reason"] != tc.reason || m["userId"] != "u1" {
				t.Errorf("zapis: %v", m)
			}
			for _, secret := range []string{"Stara-lozinka-1!", "Nova-lozinka-2@", "jwt-token"} {
				if strings.Contains(buf.String(), secret) {
					t.Errorf("osetljiva vrednost %q je u logu: %s", secret, buf.String())
				}
			}
		})
	}
}

func TestResetWithInvalidLinkIsLogged(t *testing.T) {
	buf := captureLog(t)
	body := `{"token":"tajni-link-token","newPassword":"Nova-lozinka-2@","newPasswordConfirm":"Nova-lozinka-2@"}`
	rec := post(PasswordResetConfirmHandler(&fakeResetter{err: service.ErrInvalidToken}), "/password-reset/confirm", body)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d", rec.Code)
	}
	if m := oneEvent(t, buf, "token_rejected"); m["reason"] != "invalid_reset_link" {
		t.Errorf("zapis: %v", m)
	}
	if strings.Contains(buf.String(), "tajni-link-token") || strings.Contains(buf.String(), "Nova-lozinka") {
		t.Errorf("osetljiva vrednost u logu: %s", buf.String())
	}
}

func TestLoginAttemptsCarryLoginEvent(t *testing.T) {
	buf := captureLog(t)
	LoginHandler(&fakeLogin{err: errors.New("pao")}).ServeHTTP(httptest.NewRecorder(),
		loginReq(`{"email":"a@b.rs","password":"Tajna-lozinka-1!"}`, "10.0.0.1:1", ""))
	a := attempts(t, buf)
	if len(a) != 1 || a[0]["event"] != "login_attempt" {
		t.Fatalf("zapisi: %v", a)
	}
	if strings.Contains(buf.String(), "Tajna-lozinka") {
		t.Errorf("lozinka je u logu: %s", buf.String())
	}
}
