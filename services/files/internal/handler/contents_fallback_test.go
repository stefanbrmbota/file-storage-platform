package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/client"
)

type contentsBody struct {
	Folder          map[string]any   `json:"folder"`
	Files           []map[string]any `json:"files"`
	Shares          []map[string]any `json:"shares"`
	SharesAvailable bool             `json:"sharesAvailable"`
}

func readContents(t *testing.T, h *Handler) contentsBody {
	t.Helper()
	rec := getContents(h, "root", "ana")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, ocekivano 200; body %s", rec.Code, rec.Body)
	}
	var b contentsBody
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	return b
}

// US-50, S7 (primer iz story-ja): Sharing ne radi ili kasni -> metapodaci
// foldera i datoteka se ipak prikazuju, bez spiska deljenja.
func TestFallback_SharingDown_ContentsWithoutShares(t *testing.T) {
	hang := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(2 * time.Second):
		case <-r.Context().Done():
		}
	}))
	defer hang.Close()
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()

	for name, url := range map[string]string{"ne radi": down.URL, "kasni": hang.URL} {
		t.Run(name, func(t *testing.T) {
			h, _ := newTestHandler(t)
			h.folders.WithShares(client.NewSharingClient(url, "token", 100*time.Millisecond))

			start := time.Now()
			b := readContents(t, h)
			if time.Since(start) > time.Second {
				t.Errorf("sadrzaj je cekao Sharing %v, rok je 100ms", time.Since(start))
			}
			if b.Folder == nil || len(b.Files) != 1 {
				t.Errorf("metapodaci nedostaju: %+v", b)
			}
			if b.SharesAvailable || b.Shares != nil {
				t.Errorf("shares = %v, sharesAvailable = %v; ocekivano null i false", b.Shares, b.SharesAvailable)
			}
		})
	}
}

func TestContents_WithSharingUp_ListsShares(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"shares":[{"granteeId":"marko","permission":"WRITE"}]}`))
	}))
	defer srv.Close()
	h, _ := newTestHandler(t)
	h.folders.WithShares(client.NewSharingClient(srv.URL, "token", time.Second))

	b := readContents(t, h)
	if !b.SharesAvailable || len(b.Shares) != 1 || b.Shares[0]["granteeId"] != "marko" {
		t.Errorf("shares = %v, sharesAvailable = %v", b.Shares, b.SharesAvailable)
	}
}

// Bez podešenog Sharing servisa (SHARING_SERVICE_URL prazno) sadržaj radi kao i ranije.
func TestContents_WithoutSharingConfigured(t *testing.T) {
	h, _ := newTestHandler(t)
	b := readContents(t, h)
	if b.SharesAvailable || len(b.Files) != 1 {
		t.Errorf("%+v", b)
	}
}
