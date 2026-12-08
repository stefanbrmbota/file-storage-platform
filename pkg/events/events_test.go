package events

import (
	"errors"
	"regexp"
	"testing"
)

func TestNew_ValidEvent(t *testing.T) {
	e, err := New(FileUploaded, SourceFiles, "ana", map[string]any{
		"fileId": "f1", "ownerId": "ana", "parentId": "p1", "name": "cv.pdf", "size": 10, "contentType": "application/pdf",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(e.ID) {
		t.Errorf("eventId nije UUID v4: %s", e.ID)
	}
	if e.Version != Version || e.OccurredAt.Location().String() != "UTC" {
		t.Errorf("verzija %d, vreme %v", e.Version, e.OccurredAt)
	}
	if e.Subject() != "files.events.file.uploaded" {
		t.Errorf("subject = %s", e.Subject())
	}
}

func TestNew_RejectsInvalidEvents(t *testing.T) {
	tests := []struct {
		name    string
		typ     string
		source  string
		payload any
		want    error
	}{
		{"nepoznat tip", "file.exploded", SourceFiles, map[string]any{}, ErrUnknownType},
		{"pogresan izvor", FileUploaded, SourceUsers, map[string]any{}, ErrWrongSource},
		{"nedostaje polje", FolderCreated, SourceFiles, map[string]any{"folderId": "x", "ownerId": "a", "name": "n"}, ErrMissingField},
		{"mejl", UserActivated, SourceUsers, map[string]any{"userId": "a", "email": "a@b.c"}, ErrForbiddenField},
		{"lozinka", UserActivated, SourceUsers, map[string]any{"userId": "a", "passwordHash": "x"}, ErrForbiddenField},
		{"token", UserLoggedIn, SourceUsers, map[string]any{"userId": "a", "accessToken": "x"}, ErrForbiddenField},
		{"objectKey", FileDeleted, SourceFiles, map[string]any{"fileId": "f", "ownerId": "a", "size": 1, "objectKey": "k"}, ErrForbiddenField},
		{"payload nije objekat", UserActivated, SourceUsers, []string{"a"}, ErrInvalidEnvelope},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(tc.typ, tc.source, "a", tc.payload); !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, ocekivano %v", err, tc.want)
			}
		})
	}
}

// Katalog pokriva sve što story traži: kreirana, preimenovana i obrisana
// datoteka ili folder, nova verzija, deljenje, opoziv deljenja, aktivnost korisnika.
func TestCatalog_CoversStory(t *testing.T) {
	for _, typ := range []string{
		FolderCreated, FolderRenamed, FolderDeleted, FileUploaded, FileRenamed, FileDeleted,
		FileVersionUploaded, ShareGranted, ShareRevoked, UserActivated, UserLoggedIn, FileDownloaded,
	} {
		def, ok := Catalog[typ]
		if !ok {
			t.Errorf("%s nije u katalogu", typ)
			continue
		}
		if def.Source == "" || len(def.Consumers) == 0 || len(def.Fields) == 0 {
			t.Errorf("%s: nepotpuna definicija %+v", typ, def)
		}
		for _, f := range def.Fields {
			if isForbidden(f) {
				t.Errorf("%s: obavezno polje %q je zabranjeno", typ, f)
			}
		}
	}
}
