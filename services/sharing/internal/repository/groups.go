package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// Grupe u grafu (US-36, T-36.2):
//
//	(:Group {id, name, ownerId, createdAt})
//	(:User {id})-[:MEMBER_OF {addedAt, email}]->(:Group)
//
// Vlasnik je svojstvo ownerId (kao kod resursa), ne veza. Svi upiti koriste
// parametre ($ownerId, ...), nikad spajanje stringova (zastita od Cypher injekcije).
const (
	createGroup = `
CREATE (g:Group {id: randomUUID(), name: $name, ownerId: $ownerId, createdAt: datetime()})
RETURN g.id AS id, g.name AS name, g.ownerId AS ownerId, g.createdAt AS createdAt`

	// Grupe koje korisnik poseduje ili u kojima je clan; svaka grana koristi indeks.
	listGroups = `
CALL () {
  MATCH (g:Group {ownerId: $userId}) RETURN g
  UNION
  MATCH (:User {id: $userId})-[:MEMBER_OF]->(g:Group) RETURN g
}
OPTIONAL MATCH (m:User)-[:MEMBER_OF]->(g)
WITH g, count(m) AS memberCount
RETURN g.id AS id, g.name AS name, g.ownerId AS ownerId, g.createdAt AS createdAt, memberCount
ORDER BY createdAt DESC`

	getGroup = `
MATCH (g:Group {id: $groupId})
OPTIONAL MATCH (m:User)-[r:MEMBER_OF]->(g)
WITH g, m, r ORDER BY r.addedAt
WITH g, collect(CASE WHEN m IS NULL THEN null ELSE {userId: m.id, addedAt: r.addedAt, email: r.email} END) AS members
RETURN g.id AS id, g.name AS name, g.ownerId AS ownerId, g.createdAt AS createdAt, members`

	// Filter ownerId: clana dodaje samo vlasnik; MERGE ne pravi duplikat veze.
	// email je mejl koji je vlasnik uneo (za prikaz liste clanova); kad je
	// $email null, postojeci mejl ostaje.
	addMember = `
MATCH (g:Group {id: $groupId, ownerId: $ownerId})
MERGE (u:User {id: $memberId})
MERGE (u)-[r:MEMBER_OF]->(g)
ON CREATE SET r.addedAt = datetime()
SET r.email = coalesce($email, r.email)
RETURN r.addedAt AS addedAt`

	removeMember = `
MATCH (:User {id: $memberId})-[r:MEMBER_OF]->(:Group {id: $groupId, ownerId: $ownerId})
DELETE r
RETURN count(*) AS removed`
)

// CreateGroup pravi grupu sa nazivom; ID dodeljuje baza (randomUUID).
func (st *Store) CreateGroup(ctx context.Context, ownerID, name string) (model.Group, error) {
	res, err := st.query(ctx, createGroup, map[string]any{"ownerId": ownerID, "name": name}, false)
	if err != nil {
		return model.Group{}, fmt.Errorf("repository: kreiranje grupe: %w", err)
	}
	if len(res.Records) != 1 {
		return model.Group{}, fmt.Errorf("repository: kreiranje grupe: nema rezultata")
	}
	return groupFromRecord(res.Records[0])
}

// ListGroups vraca grupe koje korisnik poseduje ili u kojima je clan, od najnovije.
func (st *Store) ListGroups(ctx context.Context, userID string) ([]model.Group, error) {
	res, err := st.query(ctx, listGroups, map[string]any{"userId": userID}, true)
	if err != nil {
		return nil, fmt.Errorf("repository: lista grupa: %w", err)
	}
	out := make([]model.Group, 0, len(res.Records))
	for _, rec := range res.Records {
		g, err := groupFromRecord(rec)
		if err != nil {
			return nil, err
		}
		n, _, err := neo4j.GetRecordValue[int64](rec, "memberCount")
		if err != nil {
			return nil, fmt.Errorf("repository: broj clanova: %w", err)
		}
		g.MemberCount = int(n)
		out = append(out, g)
	}
	return out, nil
}

// GetGroup vraca grupu sa clanovima; ok je false ako grupa ne postoji.
func (st *Store) GetGroup(ctx context.Context, groupID string) (model.GroupDetails, bool, error) {
	res, err := st.query(ctx, getGroup, map[string]any{"groupId": groupID}, true)
	if err != nil {
		return model.GroupDetails{}, false, fmt.Errorf("repository: grupa: %w", err)
	}
	if len(res.Records) == 0 {
		return model.GroupDetails{}, false, nil
	}
	rec := res.Records[0]
	g, err := groupFromRecord(rec)
	if err != nil {
		return model.GroupDetails{}, false, err
	}
	raw, _, err := neo4j.GetRecordValue[[]any](rec, "members")
	if err != nil {
		return model.GroupDetails{}, false, fmt.Errorf("repository: clanovi: %w", err)
	}
	members := make([]model.Member, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		id, _ := m["userId"].(string)
		added, _ := m["addedAt"].(time.Time)
		email, _ := m["email"].(string)
		members = append(members, model.Member{UserID: id, Email: email, AddedAt: added.UTC()})
	}
	g.MemberCount = len(members)
	return model.GroupDetails{Group: g, Members: members}, true, nil
}

// AddMember dodaje clana u grupu vlasnika ownerID i pamti mejl kojim je
// dodat (prazan email ne menja sacuvani). Vraca false ako grupa sa tim
// vlasnikom ne postoji. Ponovno dodavanje istog clana ne pravi novu vezu.
func (st *Store) AddMember(ctx context.Context, groupID, ownerID, memberID, email string) (bool, error) {
	var emailParam any
	if email != "" {
		emailParam = email
	}
	res, err := st.query(ctx, addMember, map[string]any{"groupId": groupID, "ownerId": ownerID, "memberId": memberID, "email": emailParam}, false)
	if err != nil {
		return false, fmt.Errorf("repository: dodavanje clana: %w", err)
	}
	return len(res.Records) == 1, nil
}

// RemoveMember uklanja clana iz grupe vlasnika ownerID. Vraca false ako takvo
// clanstvo nije postojalo.
func (st *Store) RemoveMember(ctx context.Context, groupID, ownerID, memberID string) (bool, error) {
	res, err := st.query(ctx, removeMember, map[string]any{"groupId": groupID, "ownerId": ownerID, "memberId": memberID}, false)
	if err != nil {
		return false, fmt.Errorf("repository: uklanjanje clana: %w", err)
	}
	if len(res.Records) != 1 {
		return false, nil
	}
	n, _, err := neo4j.GetRecordValue[int64](res.Records[0], "removed")
	return n > 0, err
}

// query izvrsava jedan parametrizovan upit sa timeout-om.
func (st *Store) query(ctx context.Context, cypher string, params map[string]any, read bool) (*neo4j.EagerResult, error) {
	ctx, cancel := context.WithTimeout(ctx, st.timeout)
	defer cancel()
	var opts []neo4j.ExecuteQueryConfigurationOption
	if read {
		opts = append(opts, neo4j.ExecuteQueryWithReadersRouting())
	}
	return neo4j.ExecuteQuery(ctx, st.driver, cypher, params, neo4j.EagerResultTransformer, opts...)
}

func groupFromRecord(rec *neo4j.Record) (model.Group, error) {
	id, _, err1 := neo4j.GetRecordValue[string](rec, "id")
	name, _, err2 := neo4j.GetRecordValue[string](rec, "name")
	owner, _, err3 := neo4j.GetRecordValue[string](rec, "ownerId")
	created, _, err4 := neo4j.GetRecordValue[time.Time](rec, "createdAt")
	for _, err := range []error{err1, err2, err3, err4} {
		if err != nil {
			return model.Group{}, fmt.Errorf("repository: citanje grupe: %w", err)
		}
	}
	return model.Group{ID: id, Name: name, OwnerID: owner, CreatedAt: created.UTC()}, nil
}
