package model

// Tipovi resursa, isti kao u Files servisu (GET /internal/resources/{id}).
const (
	ResourceFolder = "FOLDER"
	ResourceFile   = "FILE"
)

// Resource je folder ili datoteka iz Files servisa: cvor (:Resource:Folder)
// ili (:Resource:File) u grafu (design 2.1). Izvor istine je Files; Sharing
// cuva samo ono sto mu treba za deljenje i listu "podeljeno sa mnom".
type Resource struct {
	ID      string `json:"id"`
	Type    string `json:"type"`
	OwnerID string `json:"ownerId"`
	Name    string `json:"name"`
	// ParentID je prazan samo za koreni folder korisnika.
	ParentID string `json:"parentId,omitempty"`
}
