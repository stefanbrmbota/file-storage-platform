package model

// Share is one user a folder or file is shared with, as the Sharing service
// knows it (design 5.4, S7). Files only shows it; Sharing is the owner of
// this data.
type Share struct {
	GranteeID  string `json:"granteeId"`
	Permission string `json:"permission"` // READ ili WRITE
}
