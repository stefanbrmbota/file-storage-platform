package repository

import (
	"context"
	"testing"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"

	"github.com/stefanbrmbota/file-storage-platform/services/sharing/internal/model"
)

// TestSharesInGraph radi samo sa pravim Neo4j-om (vidi testStore). Stablo:
//
//	it-sh-root ─CONTAINS─► it-sh-f1 ─CONTAINS─► it-sh-f2 ─CONTAINS─► it-sh-file
//
// sve vlasnika it-sh-ana; grupa it-sh-tim (vlasnik ana) sa clanom it-sh-jelena.
func TestSharesInGraph(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	run := func(cypher string, params map[string]any) {
		t.Helper()
		if _, err := neo4j.ExecuteQuery(ctx, st.driver, cypher, params, neo4j.EagerResultTransformer); err != nil {
			t.Fatal(err)
		}
	}
	cleanup := func() {
		run(`MATCH (n) WHERE (n:Resource OR n:User OR n:Group) AND n.id STARTS WITH 'it-sh-' DETACH DELETE n`, nil)
	}
	cleanup()
	t.Cleanup(cleanup)

	const ana, marko, jelena, zoran = "it-sh-ana", "it-sh-marko", "it-sh-jelena", "it-sh-zoran"
	for _, r := range []model.Resource{
		{ID: "it-sh-root", Type: model.ResourceFolder, OwnerID: ana, Name: "root"},
		{ID: "it-sh-f1", Type: model.ResourceFolder, OwnerID: ana, Name: "Fakultet"},
		{ID: "it-sh-f2", Type: model.ResourceFolder, OwnerID: ana, Name: "SOA"},
		{ID: "it-sh-file", Type: model.ResourceFile, OwnerID: ana, Name: "spec.pdf"},
		{ID: "it-sh-m", Type: model.ResourceFile, OwnerID: marko, Name: "markov.txt"},
	} {
		if err := st.UpsertResource(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	// Stablo foldera (inace ga pravi sinhronizacija sa Files servisom, design 2.6).
	run(`MATCH (a:Resource {id:'it-sh-root'}), (b:Resource {id:'it-sh-f1'}), (c:Resource {id:'it-sh-f2'}), (d:Resource {id:'it-sh-file'})
	     MERGE (a)-[:CONTAINS]->(b) MERGE (b)-[:CONTAINS]->(c) MERGE (c)-[:CONTAINS]->(d)`, nil)
	g, err := st.CreateGroup(ctx, ana, "it-sh-tim")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { run(`MATCH (g:Group {id: $id}) DETACH DELETE g`, map[string]any{"id": g.ID}) })
	if ok, err := st.AddMember(ctx, g.ID, ana, jelena, ""); err != nil || !ok {
		t.Fatalf("clan grupe: %v %v", ok, err)
	}

	grant := func(res, typ, grantee, perm, owner string) model.GrantResult {
		t.Helper()
		r, ok, err := st.Grant(ctx, model.Share{ResourceID: res, GranteeType: typ, GranteeID: grantee, Permission: perm, GrantedBy: owner})
		if err != nil || !ok {
			t.Fatalf("deljenje %s -> %s: ok=%v err=%v", res, grantee, ok, err)
		}
		return r
	}

	// Marko: READ na f1 (nasledjuje se na f2 i file), pa WRITE na f2.
	first := grant("it-sh-f1", model.GranteeUser, marko, "READ", ana)
	if first.PreviousPermission != "" || first.Share.GrantedAt.IsZero() {
		t.Errorf("novo deljenje: %+v", first)
	}
	again := grant("it-sh-f1", model.GranteeUser, marko, "READ", ana)
	if again.PreviousPermission != "READ" || again.Changed() {
		t.Errorf("ponovljeno deljenje: %+v", again)
	}
	grant("it-sh-f2", model.GranteeUser, marko, "WRITE", ana)
	// Grupa: READ na file.
	gr := grant("it-sh-file", model.GranteeGroup, g.ID, "READ", ana)
	if gr.Share.GroupName != "it-sh-tim" || len(gr.Members) != 1 || gr.Members[0] != jelena {
		t.Errorf("deljenje grupi: naziv %q, clanovi %v", gr.Share.GroupName, gr.Members)
	}
	if first.Members != nil {
		t.Errorf("deljenje korisniku nema clanove grupe: %v", first.Members)
	}

	// Ne-vlasnik ne moze da deli, ni tudju grupu.
	if _, ok, _ := st.Grant(ctx, model.Share{ResourceID: "it-sh-f1", GranteeType: model.GranteeUser, GranteeID: zoran, Permission: "READ", GrantedBy: marko}); ok {
		t.Error("ne-vlasnik je podelio resurs")
	}
	if _, ok, _ := st.Grant(ctx, model.Share{ResourceID: "it-sh-m", GranteeType: model.GranteeGroup, GranteeID: g.ID, Permission: "READ", GrantedBy: marko}); ok {
		t.Error("podeljeno sa tudjom grupom")
	}

	// Provera prava: nasledjivanje, najjace pravo, grupa, vlasnik, bez prava.
	checks := []struct {
		user, res string
		owner     bool
		perm      string
	}{
		{marko, "it-sh-f1", false, "READ"},
		{marko, "it-sh-f2", false, "WRITE"},   // WRITE na f2 jace od nasledjenog READ
		{marko, "it-sh-file", false, "WRITE"}, // nasledjeno od f2
		{marko, "it-sh-root", false, ""},      // deljenje ne ide navise
		{jelena, "it-sh-file", false, "READ"}, // preko grupe
		{jelena, "it-sh-f2", false, ""},
		{ana, "it-sh-file", true, ""},
		{zoran, "it-sh-f1", false, ""},
	}
	for _, c := range checks {
		a, found, err := st.Access(ctx, c.user, c.res)
		if err != nil || !found || a.IsOwner != c.owner || a.Permission != c.perm {
			t.Errorf("%s nad %s: %+v found=%v err=%v, ocekivano owner=%v perm=%q", c.user, c.res, a, found, err, c.owner, c.perm)
		}
	}
	if _, found, _ := st.Access(ctx, marko, "it-sh-nema"); found {
		t.Error("nepostojeci resurs je pronadjen")
	}

	// Podeljeno sa mnom.
	mine, err := st.SharedWithMe(ctx, marko)
	if err != nil || len(mine) != 2 {
		t.Fatalf("podeljeno sa markom: %+v, %v", mine, err)
	}
	if mine[0].ID != "it-sh-f2" || mine[0].Permission != "WRITE" || mine[0].Type != model.ResourceFolder || mine[0].Name != "SOA" {
		t.Errorf("najnovije prvo: %+v", mine[0])
	}
	jel, _ := st.SharedWithMe(ctx, jelena)
	if len(jel) != 1 || jel[0].ID != "it-sh-file" || jel[0].Type != model.ResourceFile || len(jel[0].Groups) != 1 || jel[0].Groups[0] != "it-sh-tim" {
		t.Errorf("podeljeno sa jelenom (preko grupe): %+v", jel)
	}

	// S kim je file podeljen: grupa direktno, marko preko f1 i f2.
	shares, err := st.SharesOf(ctx, "it-sh-file", ana)
	if err != nil || len(shares) != 3 {
		t.Fatalf("deljenja fajla: %+v, %v", shares, err)
	}
	via := map[string]string{}
	for _, s := range shares {
		via[s.GranteeType+":"+s.GranteeID+":"+s.ViaResourceID] = s.Permission
	}
	for k, want := range map[string]string{
		"GROUP:" + g.ID + ":":         "READ",
		"USER:" + marko + ":it-sh-f2": "WRITE",
		"USER:" + marko + ":it-sh-f1": "READ",
	} {
		if via[k] != want {
			t.Errorf("deljenje %s = %q, ocekivano %q (sva: %v)", k, via[k], want, via)
		}
	}
	if other, _ := st.SharesOf(ctx, "it-sh-file", marko); len(other) != 0 {
		t.Errorf("ne-vlasnik vidi deljenja: %+v", other)
	}

	// Ukidanje.
	if _, ok, _ := st.Revoke(ctx, "it-sh-f2", marko, model.GranteeUser, marko); ok {
		t.Error("ne-vlasnik je ukinuo deljenje")
	}
	rv, ok, err := st.Revoke(ctx, "it-sh-f2", ana, model.GranteeUser, marko)
	if err != nil || !ok || rv.ResourceType != model.ResourceFolder || len(rv.Members) != 1 || rv.Members[0] != marko {
		t.Fatalf("ukidanje: %+v %v %v", rv, ok, err)
	}
	if a, _, _ := st.Access(ctx, marko, "it-sh-file"); a.Permission != "READ" {
		t.Errorf("posle ukidanja WRITE ostaje nasledjeno READ: %+v", a)
	}
	rv, ok, _ = st.Revoke(ctx, "it-sh-file", ana, model.GranteeGroup, g.ID)
	if !ok || rv.ResourceType != model.ResourceFile || len(rv.Members) != 1 || rv.Members[0] != jelena {
		t.Errorf("ukidanje grupi: %+v %v", rv, ok)
	}
	if a, _, _ := st.Access(ctx, jelena, "it-sh-file"); a.Permission != "" {
		t.Errorf("jelena posle ukidanja grupi: %+v", a)
	}
	if _, ok, _ := st.Revoke(ctx, "it-sh-file", ana, model.GranteeGroup, g.ID); ok {
		t.Error("ponovno ukidanje")
	}
}
