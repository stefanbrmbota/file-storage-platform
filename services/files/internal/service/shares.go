package service

import (
	"context"
	"log/slog"

	"github.com/stefanbrmbota/file-storage-platform/services/files/internal/model"
)

// ShareLister reads who a resource is shared with (client.SharingClient, S7).
type ShareLister interface {
	Shares(ctx context.Context, ownerID, resourceID string) ([]model.Share, error)
}

// WithShares connects the Sharing service. Without it folder contents are
// shown without the share list.
func (s *FolderService) WithShares(l ShareLister) *FolderService {
	s.shares = l
	return s
}

// sharesOf returns the share list of a resource, or ok=false when it cannot be
// read. Fallback (US-50): the share list only adds to the folder view, so when
// Sharing does not answer the user still gets the metadata, marked
// sharesAvailable=false, instead of an error.
func (s *FolderService) sharesOf(ctx context.Context, ownerID, resourceID string) ([]model.Share, bool) {
	if s.shares == nil {
		return nil, false
	}
	list, err := s.shares.Shares(ctx, ownerID, resourceID)
	if err != nil {
		slog.Warn("share list unavailable, showing contents without it",
			"fallback", "without_shares", "resourceId", resourceID, "err", err)
		return nil, false
	}
	return list, true
}
