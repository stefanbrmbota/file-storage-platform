package model

import "time"

// Prava pristupa (design 2.3): WRITE je jace od READ.
const (
	PermissionRead  = "READ"
	PermissionWrite = "WRITE"
)

// Kome je resurs podeljen: korisniku ili grupi (US-37).
const (
	GranteeUser  = "USER"
	GranteeGroup = "GROUP"
)

// Share je jedno deljenje: veza (:User|:Group)-[:HAS_ACCESS]->(:Resource).
type Share struct {
	ResourceID  string `json:"resourceId"`
	GranteeType string `json:"granteeType"`
	GranteeID   string `json:"granteeId"`
	// Email je mejl kojim je vlasnik podelio resurs korisniku (samo za
	// prikaz vlasniku; nikad ne ide u dogadjaj).
	Email      string    `json:"email,omitempty"`
	Permission string    `json:"permission"`
	GrantedBy  string    `json:"grantedBy"`
	GrantedAt  time.Time `json:"grantedAt"`
	// GroupName je naziv grupe kad je deljeno sa grupom.
	GroupName string `json:"groupName,omitempty"`
	// ViaResourceID je folder iznad resursa preko kog je pravo nasledjeno;
	// prazno kad je deljen bas ovaj resurs.
	ViaResourceID string `json:"viaResourceId,omitempty"`
}

// GrantResult je ishod deljenja: deljenje i pravo koje je postojalo pre
// (prazno kad je deljenje novo). Po tome se zna da li je nesto promenjeno.
type GrantResult struct {
	Share              Share
	PreviousPermission string
	// Members su clanovi grupe u trenutku deljenja (samo za deljenje grupi).
	Members []string
}

// Revoked je ishod ukidanja deljenja: tip resursa i korisnici koji su
// deljenje imali (primalac, ili clanovi grupe u tom trenutku).
type Revoked struct {
	ResourceType string
	Members      []string
}

// Changed je true kad je deljenje novo ili mu je promenjeno pravo.
func (g GrantResult) Changed() bool { return g.PreviousPermission != g.Share.Permission }

// Access je pravo korisnika nad resursom (provera prava, design 2.5, S2).
type Access struct {
	IsOwner bool `json:"isOwner"`
	// Permission je najjace pravo (direktno, preko grupe ili nasledjeno od
	// foldera iznad); prazno kad korisnik nema pristup.
	Permission string `json:"permission,omitempty"`
}

// SharedResource je resurs koji je neko podelio sa korisnikom (lista
// "podeljeno sa mnom"), direktno ili preko grupe.
type SharedResource struct {
	Resource
	Permission string    `json:"permission"`
	GrantedAt  time.Time `json:"grantedAt"`
	// Groups su nazivi grupa preko kojih je resurs podeljen (prazno: direktno).
	Groups []string `json:"groups,omitempty"`
}
