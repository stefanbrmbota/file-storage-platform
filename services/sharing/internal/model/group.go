// Package model su entiteti Sharing servisa.
package model

import "time"

// Uloga korisnika u grupi, iz ugla onoga ko gleda.
const (
	RoleOwner  = "OWNER"
	RoleMember = "MEMBER"
)

// Group je grupa korisnika (US-36): cvor (:Group) u grafu. Vlasnik je u
// svojstvu ownerId, a clanovi su veze (:User)-[:MEMBER_OF]->(:Group).
type Group struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	OwnerID     string    `json:"ownerId"`
	CreatedAt   time.Time `json:"createdAt"`
	MemberCount int       `json:"memberCount"`
	// Role je uloga korisnika koji gleda: OWNER ili MEMBER.
	Role string `json:"role"`
}

// Member je clan grupe.
type Member struct {
	UserID string `json:"userId"`
	// Email je mejl kojim ga je vlasnik dodao; vidi ga samo vlasnik grupe.
	Email   string    `json:"email,omitempty"`
	AddedAt time.Time `json:"addedAt"`
}

// GroupDetails je grupa sa spiskom clanova.
type GroupDetails struct {
	Group
	Members []Member `json:"members"`
}
