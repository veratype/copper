package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAPILabelDeleteRemovesFromAllServers(t *testing.T) {
	srv, st := newScenarioTestServer(t, "root")

	s1 := mustCreateServerWithInventory(t, st, "srv-a", "172.16.10.1", "")
	s2 := mustCreateServerWithInventory(t, st, "srv-b", "172.16.10.2", "")
	s3 := mustCreateServerWithInventory(t, st, "srv-c", "172.16.10.3", "")

	if err := st.SetServerLabels(s1.ID, []string{"test", "prod"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetServerLabels(s2.ID, []string{"test"}); err != nil {
		t.Fatal(err)
	}
	if err := st.SetServerLabels(s3.ID, []string{"prod"}); err != nil {
		t.Fatal(err)
	}

	// Delete "test" via DELETE /api/labels.
	body, _ := json.Marshal(map[string]string{"name": "test"})
	req := httptest.NewRequest(http.MethodDelete, "/api/labels", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.handleAPILabelDelete(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("DELETE /api/labels HTTP %d: %s", rec.Code, rec.Body.String())
	}

	var resp struct {
		OK                 bool     `json:"ok"`
		Label              string   `json:"label"`
		RemovedFromServers int64    `json:"removed_from_servers"`
		AllLabels          []string `json:"all_labels"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !resp.OK || resp.Label != "test" || resp.RemovedFromServers != 2 {
		t.Fatalf("unexpected response: %+v", resp)
	}
	if len(resp.AllLabels) != 1 || resp.AllLabels[0] != "prod" {
		t.Fatalf("all_labels = %v, want [prod]", resp.AllLabels)
	}

	// Verify every server in DB had "test" stripped while keeping "prod".
	for _, tc := range []struct {
		id   int64
		want []string
	}{
		{s1.ID, []string{"prod"}},
		{s2.ID, []string{}},
		{s3.ID, []string{"prod"}},
	} {
		got, err := st.GetServer(tc.id)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Labels) != len(tc.want) {
			t.Fatalf("server %d labels = %v, want %v", tc.id, got.Labels, tc.want)
		}
		for i := range tc.want {
			if got.Labels[i] != tc.want[i] {
				t.Fatalf("server %d labels = %v, want %v", tc.id, got.Labels, tc.want)
			}
		}
	}

	// Deleting again returns 404.
	req2 := httptest.NewRequest(http.MethodDelete, "/api/labels", bytes.NewReader(body))
	rec2 := httptest.NewRecorder()
	srv.handleAPILabelDelete(rec2, req2)
	if rec2.Code != http.StatusNotFound {
		t.Fatalf("second delete HTTP %d, want 404: %s", rec2.Code, rec2.Body.String())
	}

	// Invalid / empty name returns 400.
	badBody, _ := json.Marshal(map[string]string{"name": "   "})
	req3 := httptest.NewRequest(http.MethodDelete, "/api/labels", bytes.NewReader(badBody))
	rec3 := httptest.NewRecorder()
	srv.handleAPILabelDelete(rec3, req3)
	if rec3.Code != http.StatusBadRequest {
		t.Fatalf("empty label delete HTTP %d, want 400", rec3.Code)
	}
}
