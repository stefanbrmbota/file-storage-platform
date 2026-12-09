package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/neo4j/neo4j-go-driver/v6/neo4j"
)

// Obradjeni dogadjaji (events.ProcessedStore, design 4.4) cuvaju se u istoj
// bazi kao stablo: (:ProcessedEvent {key, at}). Jedinstvenost kljuca
// (processed_event_key) cini da od dva istovremena Claim-a uspe samo jedan.
const (
	claimEvent = `
MERGE (p:ProcessedEvent {key: $key})
ON CREATE SET p.at = datetime(), p.claimed = true
ON MATCH SET p.claimed = false
RETURN p.claimed AS first`

	releaseEvent = `MATCH (p:ProcessedEvent {key: $key}) DELETE p`

	pruneEvents = `
MATCH (p:ProcessedEvent) WHERE p.at < datetime() - duration({seconds: $seconds})
WITH p LIMIT 10000
DELETE p
RETURN count(*) AS deleted`
)

func processedKey(consumer, eventID string) string { return consumer + ":" + eventID }

// Claim belezi da potrosac obradjuje dogadjaj; false znaci da je vec obradjen.
func (st *Store) Claim(ctx context.Context, consumer, eventID string) (bool, error) {
	res, err := st.query(ctx, claimEvent, map[string]any{"key": processedKey(consumer, eventID)}, false)
	if err != nil {
		return false, fmt.Errorf("repository: claim dogadjaja: %w", err)
	}
	if len(res.Records) == 0 {
		return false, fmt.Errorf("repository: claim dogadjaja: prazan odgovor")
	}
	first, _, err := neo4j.GetRecordValue[bool](res.Records[0], "first")
	return first, err
}

// Release brise zapis kad obrada nije uspela, da ponovljena isporuka uspe.
func (st *Store) Release(ctx context.Context, consumer, eventID string) error {
	if _, err := st.query(ctx, releaseEvent, map[string]any{"key": processedKey(consumer, eventID)}, false); err != nil {
		return fmt.Errorf("repository: release dogadjaja: %w", err)
	}
	return nil
}

// PruneProcessed brise zapise starije od olderThan (broker cuva dogadjaje 7
// dana, pa stariji ne mogu ponovo stici). Vraca broj obrisanih.
func (st *Store) PruneProcessed(ctx context.Context, olderThan time.Duration) (int, error) {
	res, err := st.query(ctx, pruneEvents, map[string]any{"seconds": int64(olderThan.Seconds())}, false)
	if err != nil {
		return 0, fmt.Errorf("repository: ciscenje obradjenih dogadjaja: %w", err)
	}
	if len(res.Records) == 0 {
		return 0, nil
	}
	n, _, err := recordInt(res.Records[0], "deleted")
	return int(n), err
}

func recordInt(rec *neo4j.Record, key string) (int64, bool, error) {
	return neo4j.GetRecordValue[int64](rec, key)
}
