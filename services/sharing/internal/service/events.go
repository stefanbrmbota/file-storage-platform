package service

import (
	"context"
	"log/slog"
	"time"

	"github.com/stefanbrmbota/file-storage-platform/pkg/events"
	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// EventPublisher salje dogadjaje na broker (natsbus.Bus, US-46).
type EventPublisher interface {
	Publish(ctx context.Context, e events.Event) error
}

// publishTimeout je najduze cekanje na potvrdu brokera za jedan dogadjaj.
const publishTimeout = 2 * time.Second

// WithEvents povezuje broker: posle deljenja i ukidanja salju se share.granted
// i share.revoked (US-37, T-37.3, design 4.2). Bez publishera se nista ne salje.
func (s *Shares) WithEvents(p EventPublisher) *Shares {
	s.events = p
	return s
}

// emitGranted salje share.granted svakom primaocu: korisniku, ili svakom
// clanu grupe. Salje se samo kad je deljenje novo ili mu je promenjeno pravo.
func (s *Shares) emitGranted(ctx context.Context, res model.Resource, g model.GrantResult) {
	if !g.Changed() {
		return
	}
	for _, grantee := range recipients(g.Share.GranteeType, g.Share.GranteeID, g.Members) {
		payload := map[string]any{
			"resourceId":   res.ID,
			"resourceType": res.Type,
			"resourceName": res.Name,
			"ownerId":      g.Share.GrantedBy,
			"granteeId":    grantee,
			"permission":   g.Share.Permission,
		}
		addGroup(payload, g.Share)
		s.emit(ctx, events.ShareGranted, g.Share.GrantedBy, payload)
	}
}

// emitRevoked salje share.revoked svakom korisniku koji je deljenje imao.
func (s *Shares) emitRevoked(ctx context.Context, ownerID, resourceID string, share model.Share, r model.Revoked) {
	for _, grantee := range recipients(share.GranteeType, share.GranteeID, r.Members) {
		payload := map[string]any{
			"resourceId":   resourceID,
			"resourceType": r.ResourceType,
			"ownerId":      ownerID,
			"granteeId":    grantee,
		}
		addGroup(payload, share)
		s.emit(ctx, events.ShareRevoked, ownerID, payload)
	}
}

// recipients su korisnici koje deljenje pogadja: primalac, ili clanovi grupe.
func recipients(granteeType, granteeID string, members []string) []string {
	if granteeType == model.GranteeGroup {
		return members
	}
	return []string{granteeID}
}

// addGroup dodaje grupu preko koje je deljeno (Notifications moze da napise
// "preko grupe ..."); za deljenje korisniku nema ovih polja.
func addGroup(payload map[string]any, share model.Share) {
	if share.GranteeType != model.GranteeGroup {
		return
	}
	payload["groupId"] = share.GranteeID
	if share.GroupName != "" {
		payload["groupName"] = share.GroupName
	}
}

// emit pravi i salje jedan dogadjaj. Deljenje je vec upisano: ako slanje ne
// uspe (broker ne radi), radnja ostaje uspesna, a u log ide
// fallback=event_not_sent sa eventId i tipom, bez payload-a (design 4.2, IB).
func (s *Shares) emit(ctx context.Context, eventType, actorID string, payload map[string]any) {
	if s.events == nil {
		return
	}
	e, err := events.New(eventType, events.SourceSharing, actorID, payload)
	if err != nil {
		slog.Error("dogadjaj nije ispravan po katalogu", "type", eventType, "err", err)
		return
	}
	pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), publishTimeout)
	defer cancel()
	if err := s.events.Publish(pctx, e); err != nil {
		slog.Warn("dogadjaj nije poslat", "fallback", "event_not_sent", "eventId", e.ID, "type", e.Type, "err", err)
	}
}
