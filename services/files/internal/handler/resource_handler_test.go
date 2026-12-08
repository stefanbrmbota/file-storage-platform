package handler

// Interna ruta za podatke o resursu (US-37, T-37.1, design 5.4 S8).

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/client"
)

func getResource(h *Handler, id, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/internal/resources/"+id, nil)
	if token != "" {
		req.Header.Set(client.InternalTokenHeader, token)
	}
	rec := httptest.NewRecorder()
	h.Routes().ServeHTTP(rec, req)
	return rec
}

func TestInternalResourceFolderAndFile(t *testing.T) {
	h, fakultet, files := newTestHandlerWithFiles(t)
	h.WithInternalToken(testInternalToken)
	cv := files.items[0]

	cases := []struct {
		id   string
		want map[string]string
	}{
		{fakultet.ID, map[string]string{"id": fakultet.ID, "type": "FOLDER", "ownerId": "ana", "name": "Fakultet", "parentId": fakultet.ParentID}},
		{cv.ID, map[string]string{"id": cv.ID, "type": "FILE", "ownerId": "ana", "name": "cv.pdf", "parentId": cv.ParentID}},
	}
	for _, c := range cases {
		rec := getResource(h, c.id, testInternalToken)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, telo %s", c.want["name"], rec.Code, rec.Body)
		}
		var got map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if len(got) != len(c.want) {
			t.Errorf("%s: polja = %v (bez ključa u MinIO-u, veličine...)", c.want["name"], got)
		}
		for k, v := range c.want {
			if got[k] != v {
				t.Errorf("%s: %s = %v, očekivano %q", c.want["name"], k, got[k], v)
			}
		}
	}
}

func TestInternalResourceRootHasNoParent(t *testing.T) {
	h, fakultet, _ := newTestHandlerWithFiles(t)
	h.WithInternalToken(testInternalToken)
	rec := getResource(h, fakultet.ParentID, testInternalToken)
	var got map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != http.StatusOK || got["type"] != "FOLDER" {
		t.Fatalf("status = %d, telo %s", rec.Code, rec.Body)
	}
	if _, ok := got["parentId"]; ok {
		t.Errorf("koren ne sme imati parentId: %v", got)
	}
}

func TestInternalResourceErrors(t *testing.T) {
	h, _ := newTestHandler(t)
	h.WithInternalToken(testInternalToken)

	cases := []struct {
		name, id string
		want     int
	}{
		{"ne postoji", "22222222-2222-4222-8222-222222222222", http.StatusNotFound},
		{"nije UUID", "nije-uuid", http.StatusBadRequest},
		{"NoSQL operator", "%7B%22%24ne%22%3A1%7D", http.StatusBadRequest},
	}
	for _, c := range cases {
		rec := getResource(h, c.id, testInternalToken)
		if rec.Code != c.want {
			t.Errorf("%s: status = %d, očekivano %d", c.name, rec.Code, c.want)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body["error"] == "" {
			t.Errorf("%s: greška nije JSON {\"error\"}: %s", c.name, rec.Body)
		}
	}
}

func TestInternalResourceNeedsToken(t *testing.T) {
	h, fakultet := newTestHandler(t)
	h.WithInternalToken(testInternalToken)
	for name, token := range map[string]string{
		"bez tokena":     "",
		"pogrešan token": "pogresan-token-koji-je-dovoljno-dugacak-1",
	} {
		rec := getResource(h, fakultet.ID, token)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, očekivano 401", name, rec.Code)
		}
		var body map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || len(body) != 1 || body["error"] != "unauthorized" {
			t.Errorf("%s: telo ne sme otkriti podatke o resursu: %s", name, rec.Body)
		}
	}
	// Bez podešene tajne ruta je uvek zatvorena (fail closed).
	h2, f2 := newTestHandler(t)
	if rec := getResource(h2, f2.ID, testInternalToken); rec.Code != http.StatusUnauthorized {
		t.Errorf("bez INTERNAL_TOKEN: status = %d", rec.Code)
	}
}
