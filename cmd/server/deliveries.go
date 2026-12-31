package main

import (
	"log"
	"net/http"
)

// Only signed, deliberately ignored events and issue outcomes land here.
// Accepted pull observations have their own durable inbox and retry state.
func (s *server) receipt(r *http.Request, disposition, run string) {
	if s.Store == nil {
		return
	}
	_, err := s.DB.ExecContext(r.Context(), `INSERT INTO webhook_receipts(delivery,kind,disposition,run_id)
 VALUES(left($1,128),left($2,64),$3,nullif($4,''))`, r.Header.Get("X-GitHub-Delivery"), r.Header.Get("X-GitHub-Event"), disposition, run)
	if err != nil {
		log.Printf("receipt unavailable: %v", err)
	}
}

// A delivery can address several owners, or none. A repeated observation with
// a new delivery ID links to the original inbox item for each actual target.
const deliveryHistory = `WITH recent AS (
 SELECT * FROM pull_deliveries ORDER BY seq DESC LIMIT 200
), entries AS (
 SELECT d.received,d.delivery,d.seq,d.observation->>'Kind' AS kind,
 d.observation->>'Key' AS observation,d.observation->>'SHA' AS sha,
 d.observation->>'Job' AS job,d.observation->>'Conclusion' AS conclusion,
 d.repeats,d.conflicts,i.run_id,i.first_step,i.generation,i.repair_id,
 i.input->'data'->>'head' AS head,i.reason->>'tag' AS reason,
 CASE WHEN d.error<>'' THEN d.error WHEN d.ready_at IS NOT NULL THEN 'queued'
 WHEN i.seq<>d.seq THEN 'duplicate' WHEN i.seq IS NULL THEN 'unmatched'
 ELSE coalesce(i.disposition,'pending') END AS disposition
 FROM recent d
 LEFT JOIN pull_inbox i ON i.seq=d.seq OR
   (i.run_id=ANY(d.targets) AND i.observation_id=d.observation->>'Key')
 UNION ALL
 (SELECT received,delivery,NULL,kind,NULL,NULL,NULL,NULL,0,0,run_id,NULL,NULL,NULL,NULL,NULL,disposition
 FROM webhook_receipts ORDER BY id DESC LIMIT 200)
)
SELECT coalesce(json_agg(e),'[]') FROM (
 SELECT * FROM entries ORDER BY received DESC NULLS LAST,seq DESC,run_id LIMIT 200
) e`
