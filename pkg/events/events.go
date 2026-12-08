// Package events je zajednički format i katalog događaja koje servisi
// razmenjuju preko message brokera (US-46, docs/design.md 4.1, 4.2 i 5.5).
//
// Svaki događaj ima isti omotač (Event). Tip kaže šta se desilo
// (<entitet>.<radnja>, prošlo vreme), a Payload nosi podatke tog tipa. Katalog
// (Catalog) je jedino mesto gde se tipovi definišu: događaj koji nije u
// katalogu ne može da se pošalje.
//
// Šta nikad ne ide u događaj (IB, design 4.2): lozinke i heševi, tokeni, OTP,
// JWT, sadržaj datoteka, objectKey i mejl adrese. Validate odbija payload sa
// takvim poljem.
package events

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Version je trenutna verzija šeme payload-a za sve tipove.
const Version = 1

// Izvori događaja (servis koji ga emituje). Svaki izvor ima svoju temu.
const (
	SourceUsers   = "users"
	SourceFiles   = "files"
	SourceSharing = "sharing"
)

// Tipovi događaja (katalog, design 4.2).
const (
	UserActivated         = "user.activated"
	UserLoggedIn          = "user.logged_in"
	UserDeleted           = "user.deleted"
	QuotaThresholdReached = "quota.threshold_reached"

	FolderCreated = "folder.created"
	FolderRenamed = "folder.renamed"
	FolderMoved   = "folder.moved"
	FolderDeleted = "folder.deleted"

	FileUploaded        = "file.uploaded"
	FileVersionUploaded = "file.version_uploaded"
	FileDownloaded      = "file.downloaded"
	FileRenamed         = "file.renamed"
	FileMoved           = "file.moved"
	FileDeleted         = "file.deleted"

	ShareGranted = "share.granted"
	ShareRevoked = "share.revoked"
)

// Definition opisuje jedan tip događaja: ko ga emituje, ko ga sluša i koja
// polja payload mora da ima.
type Definition struct {
	Source    string
	Consumers []string
	Fields    []string
}

// Catalog su svi dozvoljeni tipovi događaja (design 4.2).
var Catalog = map[string]Definition{
	UserActivated:         {SourceUsers, []string{"analytics"}, []string{"userId"}},
	UserLoggedIn:          {SourceUsers, []string{"analytics"}, []string{"userId"}},
	UserDeleted:           {SourceUsers, []string{"files", "sharing", "notifications", "analytics"}, []string{"userId"}},
	QuotaThresholdReached: {SourceUsers, []string{"notifications"}, []string{"userId", "usedBytes", "quotaBytes", "percent"}},

	FolderCreated: {SourceFiles, []string{"sharing", "analytics"}, []string{"folderId", "ownerId", "parentId", "name"}},
	FolderRenamed: {SourceFiles, []string{"sharing"}, []string{"folderId", "ownerId", "name"}},
	FolderMoved:   {SourceFiles, []string{"sharing"}, []string{"folderId", "ownerId", "oldParentId", "newParentId"}},
	FolderDeleted: {SourceFiles, []string{"sharing", "analytics"}, []string{"folderId", "ownerId"}},

	FileUploaded:        {SourceFiles, []string{"sharing", "notifications", "analytics"}, []string{"fileId", "ownerId", "parentId", "name", "size", "contentType"}},
	FileVersionUploaded: {SourceFiles, []string{"notifications", "analytics"}, []string{"fileId", "ownerId", "parentId", "size", "contentType"}},
	FileDownloaded:      {SourceFiles, []string{"analytics"}, []string{"fileId", "ownerId"}},
	FileRenamed:         {SourceFiles, []string{"sharing"}, []string{"fileId", "ownerId", "name"}},
	FileMoved:           {SourceFiles, []string{"sharing"}, []string{"fileId", "ownerId", "oldParentId", "newParentId"}},
	FileDeleted:         {SourceFiles, []string{"sharing", "analytics"}, []string{"fileId", "ownerId", "size"}},

	ShareGranted: {SourceSharing, []string{"notifications", "analytics"}, []string{"resourceId", "resourceType", "resourceName", "ownerId", "granteeId", "permission"}},
	ShareRevoked: {SourceSharing, []string{"notifications", "analytics"}, []string{"resourceId", "resourceType", "ownerId", "granteeId"}},
}

// Event je omotač svakog događaja na brokeru (design 4.1).
type Event struct {
	ID         string          `json:"eventId"`
	Type       string          `json:"type"`
	Version    int             `json:"version"`
	OccurredAt time.Time       `json:"occurredAt"`
	Source     string          `json:"source"`
	ActorID    string          `json:"actorId"`
	Payload    json.RawMessage `json:"payload"`
}

// Greške validacije.
var (
	ErrUnknownType     = errors.New("events: tip nije u katalogu")
	ErrWrongSource     = errors.New("events: servis ne sme da emituje ovaj tip")
	ErrMissingField    = errors.New("events: payload nema obavezno polje")
	ErrForbiddenField  = errors.New("events: payload sadrzi zabranjeno polje")
	ErrInvalidEnvelope = errors.New("events: neispravan omotac")
)

// forbidden su delovi imena polja koja nikad ne smeju u događaj (IB).
var forbidden = []string{"password", "hash", "token", "otp", "jwt", "secret", "email", "objectkey", "content"}

// allowedDespiteForbidden su polja čije ime sadrži zabranjenu reč, ali nisu
// tajna (contentType je MIME tip, ne sadržaj).
var allowedDespiteForbidden = map[string]bool{"contentType": true}

// New pravi događaj: novi eventId (UUID v4), trenutno vreme u UTC-u i payload
// pretvoren u JSON. Vraća grešku ako događaj nije ispravan po katalogu.
func New(eventType, source, actorID string, payload any) (Event, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return Event{}, fmt.Errorf("events: payload: %w", err)
	}
	e := Event{
		ID:         newUUID(),
		Type:       eventType,
		Version:    Version,
		OccurredAt: time.Now().UTC(),
		Source:     source,
		ActorID:    actorID,
		Payload:    raw,
	}
	if err := e.Validate(); err != nil {
		return Event{}, err
	}
	return e, nil
}

// Validate proverava omotač i payload po katalogu.
func (e Event) Validate() error {
	if e.ID == "" || e.Version < 1 || e.OccurredAt.IsZero() {
		return ErrInvalidEnvelope
	}
	def, ok := Catalog[e.Type]
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownType, e.Type)
	}
	if e.Source != def.Source {
		return fmt.Errorf("%w: %s emituje %s", ErrWrongSource, def.Source, e.Type)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(e.Payload, &fields); err != nil {
		return fmt.Errorf("%w: payload nije JSON objekat", ErrInvalidEnvelope)
	}
	for name := range fields {
		if isForbidden(name) {
			return fmt.Errorf("%w: %q", ErrForbiddenField, name)
		}
	}
	for _, f := range def.Fields {
		if _, ok := fields[f]; !ok {
			return fmt.Errorf("%w: %s nema %q", ErrMissingField, e.Type, f)
		}
	}
	return nil
}

// Decode čita payload u v.
func (e Event) Decode(v any) error {
	return json.Unmarshal(e.Payload, v)
}

// Subject je tema na brokeru: <izvor>.events.<tip>, npr. files.events.file.uploaded.
// Potrošač se pretplaćuje na <izvor>.events.> i dobija sve tipove tog izvora.
func (e Event) Subject() string {
	return SubjectPrefix(e.Source) + e.Type
}

// SubjectPrefix je početak teme jednog izvora (design 5.5: users.events, files.events, sharing.events).
func SubjectPrefix(source string) string {
	return source + ".events."
}

func isForbidden(field string) bool {
	if allowedDespiteForbidden[field] {
		return false
	}
	f := strings.ToLower(field)
	for _, bad := range forbidden {
		if strings.Contains(f, bad) {
			return true
		}
	}
	return false
}

// newUUID vraća slučajan UUID v4 (bez spoljne biblioteke).
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
