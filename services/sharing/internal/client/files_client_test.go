package client

import (
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/pkg/tlsutil"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

const folderID = "11111111-1111-4111-8111-111111111111"

func fakeFiles(t *testing.T, h http.HandlerFunc) *FilesClient {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return NewFilesClient(srv.URL+"/", token, time.Second)
}

func TestResourceSendsTokenAndReturnsResource(t *testing.T) {
	var gotPath, gotToken, gotMethod string
	c := fakeFiles(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotToken = r.Method, r.URL.Path, r.Header.Get(InternalTokenHeader)
		_, _ = io.WriteString(w, `{"id":"`+folderID+`","type":"FOLDER","ownerId":"ana","name":"Fakultet","parentId":"p1"}`)
	})
	r, err := c.Resource(t.Context(), folderID)
	if err != nil {
		t.Fatal(err)
	}
	want := model.Resource{ID: folderID, Type: model.ResourceFolder, OwnerID: "ana", Name: "Fakultet", ParentID: "p1"}
	if r != want {
		t.Errorf("resurs = %+v", r)
	}
	if gotMethod != http.MethodGet || gotPath != "/internal/resources/"+folderID || gotToken != token {
		t.Errorf("zahtev: %s %s token=%q", gotMethod, gotPath, gotToken)
	}
}

func TestResourceIDIsEscapedInPath(t *testing.T) {
	var gotRawPath string
	c := fakeFiles(t, func(w http.ResponseWriter, r *http.Request) {
		gotRawPath = r.URL.EscapedPath()
		w.WriteHeader(http.StatusBadRequest)
	})
	if _, err := c.Resource(t.Context(), "../folders/root?x=1"); !errors.Is(err, ErrResourceNotFound) {
		t.Errorf("err = %v", err)
	}
	if gotRawPath != "/internal/resources/..%2Ffolders%2Froot%3Fx=1" {
		t.Errorf("putanja = %q", gotRawPath)
	}
}

func TestResourceErrors(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"ne postoji", http.StatusNotFound, `{"error":"resource not found"}`, ErrResourceNotFound},
		{"neispravan ID", http.StatusBadRequest, `{"error":"invalid id"}`, ErrResourceNotFound},
		{"pogresan token", http.StatusUnauthorized, `{"error":"unauthorized"}`, ErrFilesUnavailable},
		{"greska servisa", http.StatusInternalServerError, ``, ErrFilesUnavailable},
		{"nije JSON", http.StatusOK, `<html>`, ErrFilesUnavailable},
		{"drugi resurs", http.StatusOK, `{"id":"drugi","type":"FILE","ownerId":"ana","name":"x"}`, ErrFilesUnavailable},
		{"nepoznat tip", http.StatusOK, `{"id":"` + folderID + `","type":"LINK","ownerId":"ana","name":"x"}`, ErrFilesUnavailable},
		{"bez vlasnika", http.StatusOK, `{"id":"` + folderID + `","type":"FILE","name":"x"}`, ErrFilesUnavailable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fc := fakeFiles(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(c.status)
				_, _ = io.WriteString(w, c.body)
			})
			if _, err := fc.Resource(t.Context(), folderID); !errors.Is(err, c.want) {
				t.Errorf("err = %v, ocekivano %v", err, c.want)
			}
		})
	}
}

func TestFilesDownOrSlow(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
	}))
	defer srv.Close()
	slow := NewFilesClient(srv.URL, token, 50*time.Millisecond)
	start := time.Now()
	if _, err := slow.Resource(t.Context(), folderID); !errors.Is(err, ErrFilesUnavailable) {
		t.Errorf("spor servis: %v", err)
	}
	if time.Since(start) > 250*time.Millisecond {
		t.Errorf("timeout nije postovan: %v", time.Since(start))
	}

	down := NewFilesClient("http://127.0.0.1:1", token, time.Second)
	if _, err := down.Resource(t.Context(), folderID); !errors.Is(err, ErrFilesUnavailable) {
		t.Errorf("servis ne radi: %v", err)
	}
}

// TestResourceAgainstRealFiles radi samo uz pravi Files servis (Docker), npr.
// SHARING_TEST_FILES_URL=https://files:8082 i SHARING_TEST_RESOURCE_ID.
func TestResourceAgainstRealFiles(t *testing.T) {
	url := os.Getenv("SHARING_TEST_FILES_URL")
	if url == "" {
		t.Skip("SHARING_TEST_FILES_URL nije postavljen")
	}
	c := NewFilesClient(url, os.Getenv("SHARING_TEST_INTERNAL_TOKEN"), 5*time.Second)
	if ca := os.Getenv("SHARING_TEST_CA_FILE"); ca != "" {
		h, err := tlsutil.NewClient(ca, 5*time.Second, slog.New(slog.NewTextHandler(io.Discard, nil)))
		if err != nil {
			t.Fatal(err)
		}
		c.WithHTTPClient(h)
	}
	id := os.Getenv("SHARING_TEST_RESOURCE_ID")
	r, err := c.Resource(t.Context(), id)
	if err != nil || r.OwnerID == "" || r.Name == "" {
		t.Fatalf("postojeci resurs: %+v, err = %v", r, err)
	}
	t.Logf("resurs: tip=%s ime=%q", r.Type, r.Name)
	if _, err := c.Resource(t.Context(), "22222222-2222-4222-8222-222222222222"); !errors.Is(err, ErrResourceNotFound) {
		t.Errorf("nepostojeci resurs: %v", err)
	}
	c.token = "pogresan-token"
	if _, err := c.Resource(t.Context(), id); !errors.Is(err, ErrFilesUnavailable) {
		t.Errorf("pogresan token: %v", err)
	}
}
