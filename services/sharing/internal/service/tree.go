package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/stefanbrmbota/file-storage-platform/pkg/events"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// TreeConsumer je ime trajnog potrosaca Sharing-a na toku FILES_EVENTS.
const TreeConsumer = "sharing-tree"

// maxResourceNameLen je granica za ime iz dogadjaja (Files dozvoljava manje).
const maxResourceNameLen = 1024

// ErrInvalidEvent znaci da payload nema ispravan ID; takav dogadjaj nikad
// nece uspeti, pa ga broker posle poslednjeg pokusaja salje u dead letter.
var ErrInvalidEvent = errors.New("neispravan dogadjaj iz Files servisa")

// TreeRepository je upis stabla foldera u graf (repository.Store).
type TreeRepository interface {
	PlaceResource(ctx context.Context, r model.Resource) error
	RenameResource(ctx context.Context, id, ownerID, name string) error
	DeleteSubtree(ctx context.Context, id, ownerID string) (int, error)
}

// Tree odrzava stablo foldera u Sharing grafu po dogadjajima Files servisa
// (US-37, T-37.6, design 2.6 i 4.2). Zato deljenje foldera vazi i za sve
// sto je u njemu, i za ono sto se doda kasnije, a brisanjem foldera nestaju
// i deljenja nad njim i nad svim sto je u njemu.
type Tree struct {
	repo   TreeRepository
	logger *slog.Logger
}

// NewTree pravi obradu dogadjaja za stablo.
func NewTree(repo TreeRepository, logger *slog.Logger) *Tree {
	return &Tree{repo: repo, logger: logger}
}

// treePayload su polja Files dogadjaja koja Sharing koristi (katalog u pkg/events).
type treePayload struct {
	FolderID    string `json:"folderId"`
	FileID      string `json:"fileId"`
	OwnerID     string `json:"ownerId"`
	ParentID    string `json:"parentId"`
	NewParentID string `json:"newParentId"`
	Name        string `json:"name"`
}

// Handle obradjuje jedan dogadjaj (events.Handler). Potrosac ga omota sa
// events.Idempotent. Tipovi koji ne menjaju stablo (npr. file.downloaded) se
// preskacu. Greska znaci da broker dogadjaj salje ponovo.
func (t *Tree) Handle(ctx context.Context, e events.Event) error {
	var resType string
	switch e.Type {
	case events.FolderCreated, events.FolderMoved, events.FolderRenamed, events.FolderDeleted:
		resType = model.ResourceFolder
	case events.FileUploaded, events.FileMoved, events.FileRenamed, events.FileDeleted:
		resType = model.ResourceFile
	default:
		return nil
	}
	var p treePayload
	if err := e.Decode(&p); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalidEvent, e.Type)
	}
	id := p.FolderID
	if resType == model.ResourceFile {
		id = p.FileID
	}
	id, err1 := checkID(id, ErrInvalidEvent)
	owner, err2 := checkID(p.OwnerID, ErrInvalidEvent)
	if err1 != nil || err2 != nil {
		return fmt.Errorf("%w: %s", ErrInvalidEvent, e.Type)
	}

	switch e.Type {
	case events.FolderCreated, events.FileUploaded:
		parent, err := optionalID(p.ParentID)
		if err != nil {
			return fmt.Errorf("%w: %s", ErrInvalidEvent, e.Type)
		}
		return t.repo.PlaceResource(ctx, model.Resource{ID: id, Type: resType, OwnerID: owner, Name: cleanName(p.Name), ParentID: parent})
	case events.FolderMoved, events.FileMoved:
		parent, err := checkID(p.NewParentID, ErrInvalidEvent)
		if err != nil {
			return fmt.Errorf("%w: %s", ErrInvalidEvent, e.Type)
		}
		return t.repo.PlaceResource(ctx, model.Resource{ID: id, Type: resType, OwnerID: owner, ParentID: parent})
	case events.FolderRenamed, events.FileRenamed:
		name := cleanName(p.Name)
		if name == "" {
			return fmt.Errorf("%w: %s", ErrInvalidEvent, e.Type)
		}
		return t.repo.RenameResource(ctx, id, owner, name)
	default: // obrisan folder ili fajl
		n, err := t.repo.DeleteSubtree(ctx, id, owner)
		if err == nil && n > 0 {
			t.logger.Info("resurs uklonjen iz grafa deljenja", "eventId", e.ID, "type", e.Type, "resources", n)
		}
		return err
	}
}

// optionalID proverava ID koji sme biti prazan (roditelj korenog foldera).
func optionalID(id string) (string, error) {
	id = strings.TrimSpace(id)
	if len(id) > maxIDLen {
		return "", ErrInvalidEvent
	}
	return id, nil
}

// cleanName vraca ime bez razmaka na krajevima, ili prazno ako je neispravno.
func cleanName(name string) string {
	name = strings.TrimSpace(name)
	if !utf8.ValidString(name) || len(name) > maxResourceNameLen {
		return ""
	}
	return name
}
