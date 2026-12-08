package handler

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/client"
	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/service"
)

// US-50, S3 reserve: Users ne odgovara -> otpremanje se odbija (fail closed),
// klijent dobija 503 sa Retry-After i opštom porukom, a ništa se ne upisuje.
func TestFallback_QuotaReserveDown_FailsClosedWithRetryAfter(t *testing.T) {
	s := newUploadSetup(t)
	s.quota.down = true

	body, ct := multipartBody(t, "file", "a.txt", "x")
	rec := upload(s.h, "root", body, ct, "ana")

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, ocekivano 503", rec.Code)
	}
	if got := rec.Header().Get("Retry-After"); got != quotaRetryAfter {
		t.Errorf("Retry-After = %q, ocekivano %q", got, quotaRetryAfter)
	}
	if b := rec.Body.String(); !strings.Contains(b, `"error"`) || strings.Contains(b, "users service") {
		t.Errorf("telo mora biti opsta JSON greska bez internih detalja: %s", b)
	}
	if len(s.objects.data) != 0 || len(s.saved.saved) != 0 {
		t.Error("bez rezervacije kvote nista ne sme da se upise")
	}
}

// newUploadSetupWithQuota je newUploadSetup sa zadatim klijentom kvote.
func newUploadSetupWithQuota(t *testing.T, quota service.QuotaClient) *uploadSetup {
	t.Helper()
	folders := service.NewFolderService(&memFolders{}, &memFiles{})
	if _, _, err := folders.CreateRoot(context.Background(), "ana"); err != nil {
		t.Fatal(err)
	}
	s := &uploadSetup{saved: &memCreator{}, objects: &memObjects{data: map[string]string{}}}
	s.h = New(folders, service.NewFileService(folders, s.saved, s.objects, quota), 1024)
	return s
}

// failingRelease je kvota kod koje reserve radi, a release ne (Users je pao
// između dva poziva).
type failingRelease struct{ *memQuota }

func (failingRelease) Release(context.Context, string, int64) error {
	return client.ErrUsersUnavailable
}

// US-50, S3 release: nova verzija je manja, pa se razlika vraća. Ako Users tada
// ne odgovori, korisnik i dalje dobija uspeh: release ne sme da pokvari već
// završen upis (bajtovi ostaju zauzeti i to se beleži u log).
func TestFallback_QuotaReleaseDown_DoesNotFailFinishedUpload(t *testing.T) {
	s := newUploadSetupWithQuota(t, failingRelease{&memQuota{free: 100}})

	body, ct := multipartBody(t, "file", "a.txt", "dugacak sadrzaj")
	rec := upload(s.h, "root", body, ct, "ana")
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: status = %d, body %s", rec.Code, rec.Body)
	}
	id := s.saved.saved[0].ID

	body, ct = multipartBody(t, "file", "a.txt", "kraci")
	rec = putVersion(s.h, id, body, ct, "ana")
	if rec.Code != http.StatusOK {
		t.Fatalf("nova verzija: status = %d, ocekivano 200 i kad release ne uspe; body %s", rec.Code, rec.Body)
	}
}
