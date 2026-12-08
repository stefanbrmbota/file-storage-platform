package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/stefanbrmbota/file-storage-platform/pkg/events"
	"github.com/stefanbrmbota/file-storage-platform/pkg/seclog"
	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/client"
	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/model"
	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/objectstore"
	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/repository"
)

var (
	ErrInvalidSize      = errors.New("invalid file size")
	ErrQuotaExceeded    = errors.New("storage quota exceeded")
	ErrQuotaUnavailable = errors.New("quota check is temporarily unavailable, try again later")
)

// FileWriter saves and changes file metadata (repository.FileRepository).
type FileWriter interface {
	Create(ctx context.Context, f *model.File) error
	FindByID(ctx context.Context, id string) (*model.File, error)
	UpdateContent(ctx context.Context, id, objectKey string, size int64, contentType, hash string, updatedAt time.Time) error
}

// ObjectStore keeps file contents (objectstore.Store, MinIO).
type ObjectStore interface {
	Put(ctx context.Context, key string, content io.Reader, size int64, contentType string) error
	Delete(ctx context.Context, key string) error
	Get(ctx context.Context, key string) (*objectstore.Object, error)
}

// QuotaClient reserves and releases storage space (client.UsersClient).
type QuotaClient interface {
	Reserve(ctx context.Context, userID string, bytes int64) error
	Release(ctx context.Context, userID string, bytes int64) error
}

// FileService handles operations on file contents.
type FileService struct {
	folders *FolderService
	files   FileWriter
	objects ObjectStore
	quota   QuotaClient
	types   *FileTypePolicy
	events  emitter // događaji na broker (US-46)
	now     func() time.Time
}

func NewFileService(folders *FolderService, files FileWriter, objects ObjectStore, quota QuotaClient) *FileService {
	return &FileService{folders: folders, files: files, objects: objects, quota: quota, types: NewFileTypePolicy(nil), now: time.Now}
}

// WithFileTypes postavlja whitelist ekstenzija za otpremanje (US-65).
func (s *FileService) WithFileTypes(p *FileTypePolicy) *FileService {
	s.types = p
	return s
}

// UploadInput is one file the user wants to upload.
type UploadInput struct {
	OwnerID     string
	FolderID    string // "root" or empty means the user's root folder
	Name        string
	ContentType string
	Size        int64
	Content     io.Reader
}

// Upload stores a new file in one of the user's folders (US-02):
//
//  1. check the name and that the user may write to the folder (US-65)
//  2. reserve quota in the Users service (sync call, design 5.4 S3)
//  3. stream the content to MinIO and compute its SHA-256 on the way
//  4. save the metadata in MongoDB
//
// If step 3 or 4 fails, the steps before it are undone (compensation):
// the object is deleted and the reserved quota is released.
func (s *FileService) Upload(ctx context.Context, in UploadInput) (*model.File, error) {
	name := strings.TrimSpace(in.Name)
	if err := validateName(name); err != nil {
		return nil, err
	}
	// Tip datoteke po whitelisti, po ekstenziji i po sadržaju (US-65).
	// Content-Type koji je poslao klijent se ne koristi.
	contentType, content, err := s.types.Check(name, in.Content)
	if err != nil {
		return nil, err
	}
	in.ContentType, in.Content = contentType, content
	if in.Size < 0 {
		return nil, ErrInvalidSize
	}

	folder, err := s.folders.uploadTarget(ctx, in.OwnerID, in.FolderID)
	if err != nil {
		return nil, err
	}

	// Step 2: reserve space before anything is written.
	if err := s.quota.Reserve(ctx, in.OwnerID, in.Size); err != nil {
		if errors.Is(err, client.ErrQuotaExceeded) {
			return nil, ErrQuotaExceeded
		}
		return nil, errors.Join(ErrQuotaUnavailable, err)
	}

	// Step 3: content to MinIO. The hash is computed while the bytes flow
	// through, so the file is never held in memory as a whole.
	key := uuid.NewString()
	hasher := sha256.New()
	if err := s.objects.Put(ctx, key, io.TeeReader(in.Content, hasher), in.Size, in.ContentType); err != nil {
		s.releaseQuota(ctx, in.OwnerID, in.Size)
		return nil, err
	}

	// Step 4: metadata to MongoDB.
	now := s.now().UTC()
	file := &model.File{
		ID:          uuid.NewString(),
		Name:        name,
		ContentType: in.ContentType,
		Size:        in.Size,
		OwnerID:     in.OwnerID,
		ParentID:    folder.ID,
		ObjectKey:   key,
		Hash:        hex.EncodeToString(hasher.Sum(nil)),
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.files.Create(ctx, file); err != nil {
		s.deleteObject(ctx, key)
		s.releaseQuota(ctx, in.OwnerID, in.Size)
		if errors.Is(err, repository.ErrDuplicateName) {
			return nil, ErrNameTaken
		}
		return nil, err
	}
	s.events.emit(ctx, events.FileUploaded, in.OwnerID, map[string]any{
		"fileId": file.ID, "ownerId": file.OwnerID, "parentId": file.ParentID,
		"name": file.Name, "size": file.Size, "contentType": file.ContentType,
	})
	return file, nil
}

// Compensations run even if the user's request was cancelled, so they use a
// context without the request's cancellation. Their errors are only logged:
// the user already gets the original error.
//
// Fallback for quota/release (US-50): the user's answer does not depend on it,
// so a failed release never turns a success into an error. The bytes stay
// reserved and the log line (fallback=quota_release_pending, userId, bytes) is
// what is needed to give them back by hand or later by the saga (E-12).
func (s *FileService) releaseQuota(ctx context.Context, userID string, bytes int64) {
	if err := s.quota.Release(context.WithoutCancel(ctx), userID, bytes); err != nil {
		slog.Error("compensation: quota release failed",
			"event", seclog.StateAnomaly, "fallback", "quota_release_pending", "userId", userID, "bytes", bytes, "err", err)
	}
}

func (s *FileService) deleteObject(ctx context.Context, key string) {
	if err := s.objects.Delete(context.WithoutCancel(ctx), key); err != nil {
		slog.Error("compensation: object delete failed", "event", seclog.StateAnomaly, "key", key, "err", err)
	}
}
