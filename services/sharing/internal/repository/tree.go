package repository

import (
	"context"
	"fmt"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// Stablo foldera u grafu (US-37, T-37.6, design 2.6): (folder)-[:CONTAINS]->(dete).
// Sharing ga odrzava po dogadjajima iz Files servisa, pa deljenje foldera vazi
// i za sve sto je u njemu (upit za pravo ide CONTAINS*0..).
//
// Labela se ne moze zadati parametrom, pa postoji po jedan upit za folder i za
// fajl. Svi upiti su idempotentni (MERGE, brisanje postojecih veza), pa
// ponovljen dogadjaj ne menja rezultat.
const (
	// place upisuje resurs i stavlja ga pod roditelja (napravljen, otpremljen
	// ili premesten). Stara veza ka drugom roditelju se brise. Roditelj koji
	// jos nije u grafu (npr. koreni folder, za koji Files ne salje dogadjaj)
	// pravi se kao folder istog vlasnika. $name null ostavlja postojece ime.
	placeTail = `
WITH r
OPTIONAL MATCH (old:Resource)-[c:CONTAINS]->(r) WHERE old.id <> $parentId
DELETE c
WITH DISTINCT r
CALL (r) {
  WITH r WHERE $parentId <> ''
  MERGE (p:Resource {id: $parentId})
  ON CREATE SET p.ownerId = $ownerId
  SET p:Folder
  MERGE (p)-[:CONTAINS]->(r)
}
RETURN r.id AS id`

	placeFolder = `
MERGE (r:Resource {id: $id})
SET r:Folder, r.ownerId = $ownerId, r.name = coalesce($name, r.name)` + placeTail

	placeFile = `
MERGE (r:Resource {id: $id})
SET r:File, r.ownerId = $ownerId, r.name = coalesce($name, r.name)` + placeTail

	// rename menja samo ime resursa koji je vec u grafu.
	renameResource = `
MATCH (r:Resource {id: $id}) WHERE r.ownerId = $ownerId
SET r.name = $name
RETURN r.id AS id`

	// deleteSubtree brise resurs i sve sto je u njemu, zajedno sa svim vezama
	// (HAS_ACCESS i CONTAINS), pa deljenja nad obrisanim resursima nestaju.
	deleteSubtree = `
MATCH (r:Resource {id: $id}) WHERE r.ownerId = $ownerId
MATCH (r)-[:CONTAINS*0..]->(d:Resource)
WITH collect(DISTINCT d) AS nodes
UNWIND nodes AS n
DETACH DELETE n
RETURN count(*) AS deleted`
)

// PlaceResource upisuje resurs i stavlja ga pod r.ParentID (prazno: bez
// roditelja, npr. koreni folder). Prazno r.Name ne menja postojece ime
// (dogadjaj premestanja nema ime).
func (st *Store) PlaceResource(ctx context.Context, r model.Resource) error {
	var cypher string
	switch r.Type {
	case model.ResourceFolder:
		cypher = placeFolder
	case model.ResourceFile:
		cypher = placeFile
	default:
		return fmt.Errorf("repository: nepoznat tip resursa")
	}
	var name any // null: ime ostaje
	if r.Name != "" {
		name = r.Name
	}
	_, err := st.query(ctx, cypher, map[string]any{
		"id": r.ID, "ownerId": r.OwnerID, "name": name, "parentId": r.ParentID,
	}, false)
	if err != nil {
		return fmt.Errorf("repository: upis u stablo: %w", err)
	}
	return nil
}

// RenameResource menja ime resursa; resurs koji nije u grafu se preskace.
func (st *Store) RenameResource(ctx context.Context, id, ownerID, name string) error {
	_, err := st.query(ctx, renameResource, map[string]any{"id": id, "ownerId": ownerID, "name": name}, false)
	if err != nil {
		return fmt.Errorf("repository: preimenovanje resursa: %w", err)
	}
	return nil
}

// DeleteSubtree brise resurs, sve sto je u njemu i sva deljenja nad njima.
// Vraca broj obrisanih resursa (0 ako resurs nije u grafu).
func (st *Store) DeleteSubtree(ctx context.Context, id, ownerID string) (int, error) {
	res, err := st.query(ctx, deleteSubtree, map[string]any{"id": id, "ownerId": ownerID}, false)
	if err != nil {
		return 0, fmt.Errorf("repository: brisanje iz stabla: %w", err)
	}
	if len(res.Records) == 0 {
		return 0, nil
	}
	n, _, err := recordInt(res.Records[0], "deleted")
	return int(n), err
}
