package repository

import (
	"context"
	"testing"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// TestResourcesInGraph radi samo sa pravim Neo4j-om (vidi testStore).
func TestResourcesInGraph(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	t.Cleanup(func() {
		_, _ = neo4j.ExecuteQuery(ctx, st.driver,
			`MATCH (r:Resource) WHERE r.id STARTS WITH 'it-res-' DETACH DELETE r`, nil, neo4j.EagerResultTransformer)
	})

	folder := model.Resource{ID: "it-res-folder", Type: model.ResourceFolder, OwnerID: "it-ana", Name: "Fakultet"}
	file := model.Resource{ID: "it-res-file", Type: model.ResourceFile, OwnerID: "it-ana", Name: "cv.pdf"}
	for _, r := range []model.Resource{folder, file} {
		if err := st.UpsertResource(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	// Ponovni upis sa novim imenom (preimenovanje) ne pravi duplikat.
	folder.Name = "Fakultet 2026"
	if err := st.UpsertResource(ctx, folder); err != nil {
		t.Fatal(err)
	}

	res, err := neo4j.ExecuteQuery(ctx, st.driver, `
MATCH (r:Resource) WHERE r.id STARTS WITH 'it-res-'
RETURN r.id AS id, r.name AS name, r.ownerId AS ownerId, r:Folder AS isFolder, r:File AS isFile
ORDER BY id`, nil, neo4j.EagerResultTransformer)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Records) != 2 {
		t.Fatalf("cvorova = %d, ocekivano 2", len(res.Records))
	}
	got := map[string]map[string]any{}
	for _, rec := range res.Records {
		m := rec.AsMap()
		got[m["id"].(string)] = m
	}
	if f := got["it-res-folder"]; f["name"] != "Fakultet 2026" || f["ownerId"] != "it-ana" || f["isFolder"] != true || f["isFile"] != false {
		t.Errorf("folder = %v", f)
	}
	if f := got["it-res-file"]; f["name"] != "cv.pdf" || f["isFile"] != true || f["isFolder"] != false {
		t.Errorf("datoteka = %v", f)
	}

	if err := st.UpsertResource(ctx, model.Resource{ID: "it-res-x", Type: "LINK", OwnerID: "a", Name: "x"}); err == nil {
		t.Error("nepoznat tip treba da bude odbijen")
	}
}
