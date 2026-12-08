package repository

import (
	"context"
	"testing"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

// TestGroupsInGraph radi samo sa pravim Neo4j-om (vidi testStore). Koristi
// jedinstvene ID-jeve korisnika i na kraju brise sve sto je napravio.
func TestGroupsInGraph(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	owner, member, other := "it-ana", "it-marko", "it-zoran"
	t.Cleanup(func() {
		_, _ = neo4j.ExecuteQuery(ctx, st.driver,
			`MATCH (n) WHERE (n:Group AND n.ownerId STARTS WITH 'it-') OR (n:User AND n.id STARTS WITH 'it-') DETACH DELETE n`,
			nil, neo4j.EagerResultTransformer)
	})

	g, err := st.CreateGroup(ctx, owner, "Tim za projekat")
	if err != nil {
		t.Fatal(err)
	}
	if g.ID == "" || g.Name != "Tim za projekat" || g.OwnerID != owner || g.CreatedAt.IsZero() {
		t.Fatalf("grupa = %+v", g)
	}

	// Dodavanje: samo sa ispravnim vlasnikom, i bez duplikata.
	if ok, err := st.AddMember(ctx, g.ID, owner, member, "marko@example.com"); err != nil || !ok {
		t.Fatalf("dodavanje: ok=%v err=%v", ok, err)
	}
	// Ponovno dodavanje bez mejla: nema duplikata i sacuvani mejl ostaje.
	if ok, _ := st.AddMember(ctx, g.ID, owner, member, ""); !ok {
		t.Fatal("ponovno dodavanje treba da uspe bez duplikata")
	}
	if ok, _ := st.AddMember(ctx, g.ID, other, other, ""); ok {
		t.Fatal("korisnik koji nije vlasnik je dodao clana")
	}

	d, found, err := st.GetGroup(ctx, g.ID)
	if err != nil || !found {
		t.Fatalf("grupa: found=%v err=%v", found, err)
	}
	if len(d.Members) != 1 || d.Members[0].UserID != member || d.Members[0].AddedAt.IsZero() ||
		d.Members[0].Email != "marko@example.com" {
		t.Fatalf("clanovi = %+v", d.Members)
	}

	// Lista: vlasnik i clan vide grupu, a treci ne.
	for user, want := range map[string]int{owner: 1, member: 1, other: 0} {
		groups, err := st.ListGroups(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		if len(groups) != want {
			t.Errorf("%s vidi %d grupa, ocekivano %d", user, len(groups), want)
		}
		if want == 1 && groups[0].MemberCount != 1 {
			t.Errorf("%s: broj clanova = %d", user, groups[0].MemberCount)
		}
	}

	// Uklanjanje: tudji vlasnik ne moze, pravi moze, drugi put nema sta.
	if ok, _ := st.RemoveMember(ctx, g.ID, other, member); ok {
		t.Fatal("korisnik koji nije vlasnik je uklonio clana")
	}
	if ok, err := st.RemoveMember(ctx, g.ID, owner, member); err != nil || !ok {
		t.Fatalf("uklanjanje: ok=%v err=%v", ok, err)
	}
	if ok, _ := st.RemoveMember(ctx, g.ID, owner, member); ok {
		t.Fatal("drugo uklanjanje istog clana treba da vrati false")
	}

	if _, found, _ := st.GetGroup(ctx, "nepostojeca-grupa"); found {
		t.Fatal("nepostojeca grupa je pronadjena")
	}
}
