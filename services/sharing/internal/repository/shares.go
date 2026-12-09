package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// Deljenje u grafu (US-37, T-37.2, design 2.2, 2.3 i 2.5):
//
//	(:User)-[:HAS_ACCESS {permission, grantedBy, grantedAt}]->(:Resource)
//	(:Group)-[:HAS_ACCESS {permission, grantedBy, grantedAt}]->(:Resource)
//
// Filter ownerId: $ownerId znaci da deli i ukida samo vlasnik resursa. Veza se
// pravi sa MERGE, pa po paru primalac-resurs postoji najvise jedna.
const (
	grantUser = `
MATCH (r:Resource {id: $resourceId, ownerId: $ownerId})
MERGE (u:User {id: $granteeId})
MERGE (u)-[a:HAS_ACCESS]->(r)
WITH a, a.permission AS before
SET a.permission = $permission, a.grantedBy = $ownerId, a.grantedAt = datetime(),
    a.email = coalesce($email, a.email)
RETURN before, a.grantedAt AS grantedAt`

	// Sa grupom deli samo vlasnik i grupe i resursa.
	grantGroup = `
MATCH (r:Resource {id: $resourceId, ownerId: $ownerId})
MATCH (g:Group {id: $granteeId, ownerId: $ownerId})
MERGE (g)-[a:HAS_ACCESS]->(r)
WITH a, g, a.permission AS before
SET a.permission = $permission, a.grantedBy = $ownerId, a.grantedAt = datetime()
WITH a, g, before
OPTIONAL MATCH (m:User)-[:MEMBER_OF]->(g)
RETURN before, a.grantedAt AS grantedAt, g.name AS groupName, collect(m.id) AS members`

	// Ukidanje vraca tip resursa i, za grupu, clanove u tom trenutku (za
	// dogadjaj share.revoked); bez reda znaci da takvog deljenja nije bilo.
	revokeUser = `
MATCH (u:User {id: $granteeId})-[a:HAS_ACCESS]->(r:Resource {id: $resourceId, ownerId: $ownerId})
WITH a, r, [u.id] AS members
DELETE a
RETURN CASE WHEN r:Folder THEN 'FOLDER' ELSE 'FILE' END AS type, members`

	revokeGroup = `
MATCH (g:Group {id: $granteeId})-[a:HAS_ACCESS]->(r:Resource {id: $resourceId, ownerId: $ownerId})
OPTIONAL MATCH (m:User)-[:MEMBER_OF]->(g)
WITH a, r, collect(m.id) AS members
DELETE a
RETURN CASE WHEN r:Folder THEN 'FOLDER' ELSE 'FILE' END AS type, members`

	// Provera prava: veza ka resursu ili bilo kom folderu iznad njega
	// (CONTAINS*0..), direktno korisniku ili grupi ciji je clan. Vazi najjace pravo.
	accessOf = `
MATCH (r:Resource {id: $resourceId})
WITH r, [(anc:Resource)-[:CONTAINS*0..]->(r) | anc] AS ancestors
WITH r, reduce(perms = [], anc IN ancestors |
  perms
  + [(:User {id: $userId})-[a:HAS_ACCESS]->(anc) | a.permission]
  + [(:User {id: $userId})-[:MEMBER_OF]->(:Group)-[a:HAS_ACCESS]->(anc) | a.permission]) AS perms
RETURN r.ownerId = $userId AS isOwner,
       CASE WHEN 'WRITE' IN perms THEN 'WRITE'
            WHEN 'READ' IN perms THEN 'READ'
            ELSE null END AS permission`

	// Podeljeno sa mnom: direktno i preko grupa ciji sam clan; za resurs
	// podeljen na vise nacina vazi najjace pravo i najnovije vreme.
	sharedWithMe = `
CALL () {
  MATCH (:User {id: $userId})-[a:HAS_ACCESS]->(r:Resource) RETURN r, a, null AS g
  UNION ALL
  MATCH (:User {id: $userId})-[:MEMBER_OF]->(g:Group)-[a:HAS_ACCESS]->(r:Resource) RETURN r, a, g
}
WITH r, collect(a.permission) AS perms, max(a.grantedAt) AS grantedAt, collect(DISTINCT g.name) AS groups
WHERE r.ownerId <> $userId
RETURN r.id AS id, r.name AS name, r.ownerId AS ownerId,
       CASE WHEN r:Folder THEN 'FOLDER' ELSE 'FILE' END AS type,
       CASE WHEN 'WRITE' IN perms THEN 'WRITE' ELSE 'READ' END AS permission,
       grantedAt, groups
ORDER BY grantedAt DESC
LIMIT $limit`

	// S kim je resurs podeljen (vlasnikov pregled), ukljucujuci prava
	// nasledjena od foldera iznad.
	sharesOf = `
MATCH (r:Resource {id: $resourceId, ownerId: $ownerId})
MATCH (anc:Resource)-[:CONTAINS*0..]->(r)
MATCH (x)-[a:HAS_ACCESS]->(anc)
WHERE x:User OR x:Group
RETURN CASE WHEN x:Group THEN 'GROUP' ELSE 'USER' END AS granteeType, x.id AS granteeId,
       x.name AS groupName, a.email AS email, a.permission AS permission, a.grantedBy AS grantedBy,
       a.grantedAt AS grantedAt, anc.id AS viaResourceId
ORDER BY grantedAt DESC`
)

// MaxSharedWithMe ogranicava listu "podeljeno sa mnom".
const MaxSharedWithMe = 500

// Grant deli resurs vlasnika ownerID sa korisnikom ili grupom (ili menja
// pravo postojecem deljenju). ok je false ako vlasnik nema taj resurs u grafu
// ili, za grupu, nema tu grupu.
func (st *Store) Grant(ctx context.Context, s model.Share) (res model.GrantResult, ok bool, err error) {
	cypher := grantUser
	switch s.GranteeType {
	case model.GranteeUser:
	case model.GranteeGroup:
		cypher = grantGroup
	default:
		return model.GrantResult{}, false, fmt.Errorf("repository: nepoznat primalac")
	}
	var email any // null: sacuvani mejl ostaje (deljenje po ID-ju)
	if s.Email != "" {
		email = s.Email
	}
	out, err := st.query(ctx, cypher, map[string]any{
		"resourceId": s.ResourceID, "ownerId": s.GrantedBy, "granteeId": s.GranteeID, "permission": s.Permission,
		"email": email,
	}, false)
	if err != nil {
		return model.GrantResult{}, false, fmt.Errorf("repository: deljenje: %w", err)
	}
	if len(out.Records) != 1 {
		return model.GrantResult{}, false, nil
	}
	rec := out.Records[0]
	before, _ := rec.Get("before") // nil kad je deljenje novo
	at, _, err := neo4j.GetRecordValue[time.Time](rec, "grantedAt")
	if err != nil {
		return model.GrantResult{}, false, fmt.Errorf("repository: deljenje: %w", err)
	}
	s.GrantedAt = at.UTC()
	result := model.GrantResult{Share: s, PreviousPermission: str(before)}
	if name, ok := rec.Get("groupName"); ok {
		result.Share.GroupName = str(name)
		members, _ := rec.Get("members")
		result.Members = strList(members)
	}
	return result, true, nil
}

// Revoke ukida deljenje i vraca tip resursa i korisnike koji su ga imali
// (primalac, ili clanovi grupe). removed je false ako takvog deljenja nije bilo
// (ili ownerID nije vlasnik resursa).
func (st *Store) Revoke(ctx context.Context, resourceID, ownerID, granteeType, granteeID string) (model.Revoked, bool, error) {
	cypher := revokeUser
	switch granteeType {
	case model.GranteeUser:
	case model.GranteeGroup:
		cypher = revokeGroup
	default:
		return model.Revoked{}, false, fmt.Errorf("repository: nepoznat primalac")
	}
	out, err := st.query(ctx, cypher, map[string]any{"resourceId": resourceID, "ownerId": ownerID, "granteeId": granteeID}, false)
	if err != nil {
		return model.Revoked{}, false, fmt.Errorf("repository: ukidanje deljenja: %w", err)
	}
	if len(out.Records) != 1 {
		return model.Revoked{}, false, nil
	}
	m := out.Records[0].AsMap()
	return model.Revoked{ResourceType: str(m["type"]), Members: strList(m["members"])}, true, nil
}

// Access vraca pravo korisnika nad resursom; found je false ako resurs nije u grafu.
func (st *Store) Access(ctx context.Context, userID, resourceID string) (model.Access, bool, error) {
	out, err := st.query(ctx, accessOf, map[string]any{"userId": userID, "resourceId": resourceID}, true)
	if err != nil {
		return model.Access{}, false, fmt.Errorf("repository: provera prava: %w", err)
	}
	if len(out.Records) == 0 {
		return model.Access{}, false, nil
	}
	rec := out.Records[0]
	isOwner, _, err := neo4j.GetRecordValue[bool](rec, "isOwner")
	if err != nil {
		return model.Access{}, false, fmt.Errorf("repository: provera prava: %w", err)
	}
	perm, _ := rec.Get("permission")
	p, _ := perm.(string)
	return model.Access{IsOwner: isOwner, Permission: p}, true, nil
}

// SharedWithMe vraca resurse koje su drugi podelili sa korisnikom, od najnovijeg.
func (st *Store) SharedWithMe(ctx context.Context, userID string) ([]model.SharedResource, error) {
	out, err := st.query(ctx, sharedWithMe, map[string]any{"userId": userID, "limit": MaxSharedWithMe}, true)
	if err != nil {
		return nil, fmt.Errorf("repository: podeljeno sa mnom: %w", err)
	}
	list := make([]model.SharedResource, 0, len(out.Records))
	for _, rec := range out.Records {
		m := rec.AsMap()
		item := model.SharedResource{
			Resource: model.Resource{
				ID: str(m["id"]), Name: str(m["name"]), OwnerID: str(m["ownerId"]), Type: str(m["type"]),
			},
			Permission: str(m["permission"]),
		}
		if t, ok := m["grantedAt"].(time.Time); ok {
			item.GrantedAt = t.UTC()
		}
		if groups, ok := m["groups"].([]any); ok {
			for _, g := range groups {
				if name := str(g); name != "" {
					item.Groups = append(item.Groups, name)
				}
			}
		}
		list = append(list, item)
	}
	return list, nil
}

// SharesOf vraca s kim je resurs vlasnika ownerID podeljen, ukljucujuci
// prava nasledjena od foldera iznad. Prazna lista ako resurs nije deljen ili
// ownerID nije vlasnik.
func (st *Store) SharesOf(ctx context.Context, resourceID, ownerID string) ([]model.Share, error) {
	out, err := st.query(ctx, sharesOf, map[string]any{"resourceId": resourceID, "ownerId": ownerID}, true)
	if err != nil {
		return nil, fmt.Errorf("repository: lista deljenja: %w", err)
	}
	list := make([]model.Share, 0, len(out.Records))
	for _, rec := range out.Records {
		m := rec.AsMap()
		s := model.Share{
			ResourceID:  resourceID,
			GranteeType: str(m["granteeType"]),
			GranteeID:   str(m["granteeId"]),
			Permission:  str(m["permission"]),
			GrantedBy:   str(m["grantedBy"]),
		}
		if s.GranteeType == model.GranteeGroup {
			s.GroupName = str(m["groupName"])
		} else {
			s.Email = str(m["email"])
		}
		if via := str(m["viaResourceId"]); via != resourceID {
			s.ViaResourceID = via
		}
		if t, ok := m["grantedAt"].(time.Time); ok {
			s.GrantedAt = t.UTC()
		}
		list = append(list, s)
	}
	return list, nil
}

// strList pretvara listu iz upita u []string (preskace prazne vrednosti).
func strList(v any) []string {
	list, _ := v.([]any)
	out := make([]string, 0, len(list))
	for _, item := range list {
		if s := str(item); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func str(v any) string {
	s, _ := v.(string)
	return s
}
