package repository

import (
	"context"
	"fmt"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// Resursi u grafu (US-37, T-37.1): (:Resource:Folder) i (:Resource:File) sa
// svojstvima {id, ownerId, name}. Labela se ne moze zadati parametrom, pa
// postoji po jedan upit za svaki tip; vrednosti su uvek parametri.
const (
	upsertFolder = `
MERGE (r:Resource {id: $id})
SET r:Folder, r.ownerId = $ownerId, r.name = $name
RETURN r.id AS id`

	upsertFile = `
MERGE (r:Resource {id: $id})
SET r:File, r.ownerId = $ownerId, r.name = $name
RETURN r.id AS id`
)

// UpsertResource upisuje resurs u graf ili osvezava vlasnika i ime postojeceg
// (npr. posle preimenovanja u Files servisu). Ponovni poziv ne pravi duplikat.
func (st *Store) UpsertResource(ctx context.Context, r model.Resource) error {
	var cypher string
	switch r.Type {
	case model.ResourceFolder:
		cypher = upsertFolder
	case model.ResourceFile:
		cypher = upsertFile
	default:
		return fmt.Errorf("repository: nepoznat tip resursa")
	}
	_, err := st.query(ctx, cypher, map[string]any{"id": r.ID, "ownerId": r.OwnerID, "name": r.Name}, false)
	if err != nil {
		return fmt.Errorf("repository: upis resursa: %w", err)
	}
	return nil
}
