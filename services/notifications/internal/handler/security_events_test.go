package handler

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

func TestRequestWithoutIdentityIsLogged(t *testing.T) {
	for name, tc := range map[string]struct{ user, reason string }{
		"bez zaglavlja": {"", "missing_identity"},
		"predug id":     {strings.Repeat("a", maxUserIDLen+1), "invalid_identity"},
	} {
		t.Run(name, func(t *testing.T) {
			var buf bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
			defer slog.SetDefault(prev)

			rec := do(ListNotifications(&fakeLister{}), "/notifications?limit=5", tc.user)
			if rec.Code != 401 {
				t.Fatalf("status = %d", rec.Code)
			}
			var m map[string]any
			if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
				t.Fatalf("log: %q", buf.String())
			}
			if m["event"] != "access_denied" || m["reason"] != tc.reason || m["path"] != "/notifications" || m["level"] != "WARN" {
				t.Errorf("zapis: %v", m)
			}
			if strings.Contains(buf.String(), "limit=5") || (tc.user != "" && strings.Contains(buf.String(), tc.user)) {
				t.Errorf("query ili vrednost zaglavlja u logu: %s", buf.String())
			}
		})
	}
}

func TestRequestWithIdentityLogsNoSecurityEvent(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	defer slog.SetDefault(prev)
	if rec := do(ListNotifications(&fakeLister{}), "/notifications", "u1"); rec.Code != 200 {
		t.Fatalf("status = %d", rec.Code)
	}
	if buf.Len() != 0 {
		t.Errorf("log: %s", buf.String())
	}
}
