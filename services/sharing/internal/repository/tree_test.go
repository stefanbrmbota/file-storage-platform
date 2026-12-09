package repository

import (
	"context"
	"testing"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// TestTreeInGraph radi samo sa pravim Neo4j-om (vidi testStore). Stablo se
// pravi kao iz Files dogadjaja, redom kako stizu; koreni folder nema svoj
// dogadjaj, pa ga pravi prvi folder u njemu.
//
//	it-tr-root ─► it-tr-f1 ─► it-tr-f2 ─► it-tr-file
//	           └► it-tr-other
func TestTreeInGraph(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	run := func(cypher string, params map[string]any) *neo4j.EagerResult {
		t.Helper()
		res, err := neo4j.ExecuteQuery(ctx, st.driver, cypher, params, neo4j.EagerResultTransformer)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	cleanup := func() {
		run(`MATCH (n) WHERE (n:Resource OR n:User) AND n.id STARTS WITH 'it-tr-' DETACH DELETE n`, nil)
		run(`MATCH (p:ProcessedEvent) WHERE p.key STARTS WITH 'it-tr-' DELETE p`, nil)
	}
	cleanup()
	t.Cleanup(cleanup)

	const ana, marko = "it-tr-ana", "it-tr-marko"
	place := func(id, typ, name, parent string) {
		t.Helper()
		if err := st.PlaceResource(ctx, model.Resource{ID: id, Type: typ, OwnerID: ana, Name: name, ParentID: parent}); err != nil {
			t.Fatal(err)
		}
	}
	place("it-tr-f1", model.ResourceFolder, "Fakultet", "it-tr-root")
	place("it-tr-f2", model.ResourceFolder, "SOA", "it-tr-f1")
	place("it-tr-file", model.ResourceFile, "spec.pdf", "it-tr-f2")
	place("it-tr-other", model.ResourceFolder, "Privatno", "it-tr-root")
	place("it-tr-file", model.ResourceFile, "spec.pdf", "it-tr-f2") // ponovljen dogadjaj

	parentOf := func(id string) []string {
		t.Helper()
		res := run(`MATCH (p:Resource)-[:CONTAINS]->(:Resource {id: $id}) RETURN p.id AS id`, map[string]any{"id": id})
		var out []string
		for _, r := range res.Records {
			v, _ := r.Get("id")
			out = append(out, v.(string))
		}
		return out
	}
	if p := parentOf("it-tr-file"); len(p) != 1 || p[0] != "it-tr-f2" {
		t.Fatalf("roditelj fajla = %v (ponovljen dogadjaj ne sme da napravi drugu vezu)", p)
	}
	root := run(`MATCH (r:Resource:Folder {id: 'it-tr-root'}) RETURN r.ownerId AS o`, nil)
	if len(root.Records) != 1 {
		t.Fatal("koreni folder nije napravljen kao folder")
	}

	// Deljenje foldera f1 vazi i za fajl dva nivoa ispod, i za fajl dodat posle.
	if _, ok, err := st.Grant(ctx, model.Share{ResourceID: "it-tr-f1", GranteeType: model.GranteeUser, GranteeID: marko, Permission: model.PermissionRead, GrantedBy: ana}); err != nil || !ok {
		t.Fatalf("deljenje: %v %v", ok, err)
	}
	access := func(id string) string {
		t.Helper()
		a, _, err := st.Access(ctx, marko, id)
		if err != nil {
			t.Fatal(err)
		}
		return a.Permission
	}
	if access("it-tr-file") != model.PermissionRead {
		t.Error("Marko nema pravo na fajl u podeljenom folderu")
	}
	place("it-tr-new", model.ResourceFile, "novo.txt", "it-tr-f2")
	if access("it-tr-new") != model.PermissionRead {
		t.Error("Marko nema pravo na fajl dodat posle deljenja")
	}
	if access("it-tr-other") != "" {
		t.Error("Marko ima pravo na folder van podeljenog")
	}

	// Premestanje: fajl izlazi iz podeljenog foldera, ime ostaje.
	if err := st.PlaceResource(ctx, model.Resource{ID: "it-tr-file", Type: model.ResourceFile, OwnerID: ana, ParentID: "it-tr-other"}); err != nil {
		t.Fatal(err)
	}
	if p := parentOf("it-tr-file"); len(p) != 1 || p[0] != "it-tr-other" {
		t.Errorf("posle premestanja roditelj = %v", p)
	}
	if access("it-tr-file") != "" {
		t.Error("posle premestanja van podeljenog foldera pravo treba da nestane")
	}
	name := run(`MATCH (r:Resource {id: 'it-tr-file'}) RETURN r.name AS n`, nil)
	if v, _ := name.Records[0].Get("n"); v != "spec.pdf" {
		t.Errorf("premestanje je promenilo ime: %v", v)
	}

	// Preimenovanje: samo vlasnik iz dogadjaja, nepoznat resurs se preskace.
	if err := st.RenameResource(ctx, "it-tr-f1", ana, "Faks"); err != nil {
		t.Fatal(err)
	}
	_ = st.RenameResource(ctx, "it-tr-f1", marko, "Tudje")
	if err := st.RenameResource(ctx, "it-tr-nema", ana, "x"); err != nil {
		t.Errorf("nepoznat resurs: %v", err)
	}
	name = run(`MATCH (r:Resource {id: 'it-tr-f1'}) RETURN r.name AS n`, nil)
	if v, _ := name.Records[0].Get("n"); v != "Faks" {
		t.Errorf("ime posle preimenovanja = %v", v)
	}
	if len(run(`MATCH (r:Resource {id: 'it-tr-nema'}) RETURN r`, nil).Records) != 0 {
		t.Error("preimenovanje nepoznatog resursa je napravilo cvor")
	}

	// Brisanje foldera f1: nestaju f1, f2, novo.txt i deljenje; ostalo ostaje.
	if n, _ := st.DeleteSubtree(ctx, "it-tr-f1", marko); n != 0 {
		t.Errorf("tudji vlasnik je obrisao %d resursa", n)
	}
	n, err := st.DeleteSubtree(ctx, "it-tr-f1", ana)
	if err != nil || n != 3 {
		t.Fatalf("obrisano %d, err = %v (ocekivano 3)", n, err)
	}
	left := run(`MATCH (r:Resource) WHERE r.id STARTS WITH 'it-tr-' RETURN collect(r.id) AS ids`, nil)
	ids, _ := left.Records[0].Get("ids")
	if got := ids.([]any); len(got) != 3 {
		t.Errorf("ostalo %v, ocekivano root, other, file", got)
	}
	if len(run(`MATCH (:User {id: $m})-[a:HAS_ACCESS]->() RETURN a`, map[string]any{"m": marko}).Records) != 0 {
		t.Error("deljenje obrisanog foldera je ostalo")
	}
	if n, err := st.DeleteSubtree(ctx, "it-tr-f1", ana); err != nil || n != 0 {
		t.Errorf("ponovljeno brisanje: %d %v", n, err)
	}
	if n, _ := st.DeleteSubtree(ctx, "it-tr-file", ana); n != 1 {
		t.Errorf("brisanje fajla: %d", n)
	}
}

func TestProcessedEventsInGraph(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	t.Cleanup(func() {
		_, _ = neo4j.ExecuteQuery(ctx, st.driver, `MATCH (p:ProcessedEvent) WHERE p.key STARTS WITH 'it-tr-' DELETE p`, nil, neo4j.EagerResultTransformer)
	})
	const c = "it-tr-consumer"
	if first, err := st.Claim(ctx, c, "e1"); err != nil || !first {
		t.Fatalf("prvi claim: %v %v", first, err)
	}
	if first, _ := st.Claim(ctx, c, "e1"); first {
		t.Error("drugi claim istog dogadjaja je uspeo")
	}
	if first, _ := st.Claim(ctx, "it-tr-drugi", "e1"); !first {
		t.Error("drugi potrosac treba da dobije isti dogadjaj")
	}
	if err := st.Release(ctx, c, "e1"); err != nil {
		t.Fatal(err)
	}
	if first, _ := st.Claim(ctx, c, "e1"); !first {
		t.Error("posle Release dogadjaj treba ponovo da se obradi")
	}
	// Istovremeni claim-ovi: tacno jedan uspeva.
	results := make(chan bool, 8)
	for range 8 {
		go func() {
			first, err := st.Claim(ctx, c, "e-paralelno")
			results <- err == nil && first
		}()
	}
	won := 0
	for range 8 {
		if <-results {
			won++
		}
	}
	if won != 1 {
		t.Errorf("istovremeno uspelo %d claim-ova, ocekivan 1", won)
	}
	if _, err := st.PruneProcessed(ctx, time.Hour); err != nil {
		t.Errorf("ciscenje: %v", err)
	}
	if first, _ := st.Claim(ctx, c, "e-paralelno"); first {
		t.Error("ciscenje je obrisalo svez zapis")
	}
}
