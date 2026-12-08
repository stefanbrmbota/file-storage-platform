package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/model"
)

// jsonLog preusmerava podrazumevani logger u JSON bafer dok traje test.
func jsonLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// eventsOf vraca zapise sa datim event poljem.
func eventsOf(t *testing.T, buf *bytes.Buffer, event string) []map[string]any {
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
		if m["event"] == event {
			out = append(out, m)
		}
	}
	return out
}

func wantDenied(t *testing.T, buf *bytes.Buffer, action, resourceType, resourceID, user string) {
	t.Helper()
	recs := eventsOf(t, buf, "access_denied")
	if len(recs) != 1 {
		t.Fatalf("ocekivan jedan zapis access_denied, log: %s", buf.String())
	}
	m := recs[0]
	if m["action"] != action || m["resourceType"] != resourceType || m["resourceId"] != resourceID ||
		m["userId"] != user || m["reason"] != "not_owner" || m["level"] != "WARN" {
		t.Errorf("zapis: %v", m)
	}
}

func TestForeignAccessIsLoggedForEveryAction(t *testing.T) {
	ctx := context.Background()

	t.Run("citanje foldera", func(t *testing.T) {
		svc, root := setup(t)
		buf := jsonLog(t)
		if _, err := svc.Contents(ctx, "marko", root.ID); !errors.Is(err, ErrFolderNotFound) {
			t.Fatalf("err = %v", err)
		}
		wantDenied(t, buf, "read", "folder", root.ID, "marko")
	})

	t.Run("pravljenje foldera u tudjem", func(t *testing.T) {
		svc, root := setup(t)
		buf := jsonLog(t)
		if _, err := svc.Create(ctx, "marko", "X", root.ID); !errors.Is(err, ErrParentNotFound) {
			t.Fatalf("err = %v", err)
		}
		wantDenied(t, buf, "create", "folder", root.ID, "marko")
	})

	t.Run("izmena naziva foldera", func(t *testing.T) {
		svc, root := setup(t)
		sub, err := svc.Create(ctx, "ana", "Sub", root.ID)
		if err != nil {
			t.Fatal(err)
		}
		buf := jsonLog(t)
		if _, err := svc.RenameFolder(ctx, "marko", sub.ID, "Moje"); !errors.Is(err, ErrFolderNotFound) {
			t.Fatalf("err = %v", err)
		}
		wantDenied(t, buf, "rename", "folder", sub.ID, "marko")
	})

	t.Run("izmena naziva datoteke", func(t *testing.T) {
		svc, root := setup(t)
		id := "11111111-1111-4111-8111-111111111111"
		svc.files.(*fakeFileStore).files = []model.File{{ID: id, Name: "cv.pdf", OwnerID: "ana", ParentID: root.ID}}
		buf := jsonLog(t)
		if _, err := svc.RenameFile(ctx, "marko", id, "moje.pdf"); !errors.Is(err, ErrFileNotFound) {
			t.Fatalf("err = %v", err)
		}
		wantDenied(t, buf, "rename", "file", id, "marko")
	})

	t.Run("preuzimanje", func(t *testing.T) {
		env := newUploadEnv(t)
		f := uploadFirst(t, env, "abc")
		buf := jsonLog(t)
		if _, err := env.svc.Download(ctx, "marko", f.ID); !errors.Is(err, ErrFileNotFound) {
			t.Fatalf("err = %v", err)
		}
		wantDenied(t, buf, "download", "file", f.ID, "marko")
	})

	t.Run("otpremanje", func(t *testing.T) {
		env := newUploadEnv(t)
		env.quota.free["marko"] = 100
		buf := jsonLog(t)
		in := input("a.txt", "abc")
		in.OwnerID, in.FolderID = "marko", env.root.ID
		if _, err := env.svc.Upload(ctx, in); !errors.Is(err, ErrFolderNotFound) {
			t.Fatalf("err = %v", err)
		}
		wantDenied(t, buf, "upload", "folder", env.root.ID, "marko")
	})

	t.Run("nova verzija", func(t *testing.T) {
		env := newUploadEnv(t)
		old := uploadFirst(t, env, "0123456789")
		buf := jsonLog(t)
		in := version(old.ID, "tudja verzija")
		in.OwnerID = "marko"
		if _, err := env.svc.UploadNewVersion(ctx, in); !errors.Is(err, ErrFileNotFound) {
			t.Fatalf("err = %v", err)
		}
		wantDenied(t, buf, "new_version", "file", old.ID, "marko")
	})
}

func TestOwnAccessAndMissingResourcesAreNotDenied(t *testing.T) {
	ctx := context.Background()
	env := newUploadEnv(t)
	f := uploadFirst(t, env, "abc")
	buf := jsonLog(t)

	if _, err := env.svc.folders.Contents(ctx, "ana", RootFolderID); err != nil {
		t.Fatal(err)
	}
	d, err := env.svc.Download(ctx, "ana", f.ID)
	if err != nil {
		t.Fatal(err)
	}
	_ = d.Close()
	// Nepostojeci resurs nije pokusaj pristupa tudjem.
	_, _ = env.svc.Download(ctx, "ana", "nepostojeci")

	if recs := eventsOf(t, buf, "access_denied"); len(recs) != 0 {
		t.Errorf("neocekivan access_denied: %v", recs)
	}
}

func TestIntegrityFailuresAreStateAnomalies(t *testing.T) {
	ctx := context.Background()
	env := newUploadEnv(t)
	f := uploadFirst(t, env, "originalni sadrzaj")
	buf := jsonLog(t)

	env.objects.data[f.ObjectKey] = "izmenjeni sadrzaj"
	if _, err := env.svc.Download(ctx, "ana", f.ID); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("err = %v", err)
	}
	recs := eventsOf(t, buf, "state_anomaly")
	if len(recs) != 1 || recs[0]["reason"] != "hash_mismatch" || recs[0]["fileId"] != f.ID || recs[0]["level"] != "ERROR" {
		t.Fatalf("hash_mismatch: %s", buf.String())
	}

	buf = jsonLog(t)
	delete(env.objects.data, f.ObjectKey)
	if _, err := env.svc.Download(ctx, "ana", f.ID); !errors.Is(err, ErrIntegrity) {
		t.Fatalf("err = %v", err)
	}
	recs = eventsOf(t, buf, "state_anomaly")
	if len(recs) != 1 || recs[0]["reason"] != "object_missing" {
		t.Fatalf("object_missing: %s", buf.String())
	}
}

type failingCompensation struct{ fakeObjects }

func (o *failingCompensation) Delete(context.Context, string) error { return errors.New("minio pao") }

type failingRelease struct{ fakeQuota }

func (q *failingRelease) Release(context.Context, string, int64) error {
	return errors.New("users pao")
}

func TestFailedCompensationIsStateAnomaly(t *testing.T) {
	env := newUploadEnv(t)
	buf := jsonLog(t)

	env.svc.quota = &failingRelease{}
	env.svc.releaseQuota(context.Background(), "ana", 10)
	env.svc.objects = &failingCompensation{}
	env.svc.deleteObject(context.Background(), "kljuc")

	recs := eventsOf(t, buf, "state_anomaly")
	if len(recs) != 2 {
		t.Fatalf("ocekivana 2 zapisa state_anomaly: %s", buf.String())
	}
}
