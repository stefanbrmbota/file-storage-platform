package handler

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
)

func TestInternalTokenRejectionIsLogged(t *testing.T) {
	cases := []struct {
		name, token, reason string
		set                 bool
	}{
		{"bez zaglavlja", "", "missing_internal_token", false},
		{"pogresan token", "pogresan-token-koji-je-dovoljno-dugacak-1", "invalid_internal_token", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			prev := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
			defer slog.SetDefault(prev)

			h, _ := newTestHandler(t)
			h.WithInternalToken(testInternalToken)
			if rec := postRoot(h, c.token, c.set); rec.Code != 401 {
				t.Fatalf("status = %d", rec.Code)
			}
			var m map[string]any
			if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
				t.Fatalf("log: %q", buf.String())
			}
			if m["event"] != "token_rejected" || m["reason"] != c.reason || m["path"] != "/internal/folders/root" || m["level"] != "WARN" {
				t.Errorf("zapis: %v", m)
			}
			if c.set && strings.Contains(buf.String(), c.token) || strings.Contains(buf.String(), testInternalToken) {
				t.Errorf("token je u logu: %s", buf.String())
			}
		})
	}
}
