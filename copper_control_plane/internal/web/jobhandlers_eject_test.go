package web

import (
	"encoding/json"
	"testing"
)

func TestSummarizeEject(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"ok": true,
		"ejected": []map[string]any{
			{"id": "1", "name": "iLO Virtual CD-ROM", "was_inserted": true, "ejected": true, "method": "eject-action"},
			{"id": "2", "name": "Floppy", "was_inserted": false, "ejected": true, "method": "already-empty"},
			{"id": "RDOC1", "name": "Internal Driver Bundle", "was_inserted": true, "ejected": true, "method": "skip-internal"},
		},
	})
	got := summarizeEject(raw)
	want := "iLO Virtual CD-ROM:ejected(eject-action), Floppy:empty, Internal Driver Bundle:internal"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}
