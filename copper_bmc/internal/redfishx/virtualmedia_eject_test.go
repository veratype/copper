package redfishx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func withFastEjectTimers(t *testing.T) {
	t.Helper()
	origVerify := ejectVerifyRetryDelay
	origRetry := ejectSlotRetryDelay
	ejectVerifyRetryDelay = time.Millisecond
	ejectSlotRetryDelay = time.Millisecond
	t.Cleanup(func() {
		ejectVerifyRetryDelay = origVerify
		ejectSlotRetryDelay = origRetry
	})
}

type mockEjectBMC struct {
	mu sync.Mutex

	isLenovo              bool
	duplicateUnderSystem  bool
	includeRDOC           bool
	requireETagOnPatch    bool
	lie200OnNullPatch     bool // returns 200 on Image:null without clearing Inserted
	lie200Always          bool // returns 200 on everything while Inserted stays true
	failEjectAction       bool
	failFirstPassBusy     bool
	errorOnSecondEject    bool

	slotID       string
	slotImage    string
	slotInserted bool
	slotETag     string

	ejectActionCalls int
	patchCalls       int
	rdocTouched      int
	busyAttempts     int
}

func (m *mockEjectBMC) handler() http.Handler {
	mux := http.NewServeMux()
	writeJSON := func(w http.ResponseWriter, code int, etag string, v any) {
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}

	mux.HandleFunc("/redfish/v1/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/redfish/v1/" && r.URL.Path != "/redfish/v1" {
			http.NotFound(w, r)
			return
		}
		root := map[string]any{
			"@odata.id": "/redfish/v1/",
			"Id":        "RootService",
			"Managers":  map[string]any{"@odata.id": "/redfish/v1/Managers"},
			"Systems":   map[string]any{"@odata.id": "/redfish/v1/Systems"},
		}
		if m.isLenovo {
			root["Vendor"] = "Lenovo"
			root["Product"] = "ThinkSystem SR650 V3"
		} else {
			root["Vendor"] = "Supermicro"
			root["Links"] = map[string]any{
				"Sessions": map[string]any{"@odata.id": "/redfish/v1/SessionService/Sessions"},
			}
		}
		writeJSON(w, http.StatusOK, "", root)
	})

	mux.HandleFunc("/redfish/v1/SessionService/Sessions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("X-Auth-Token", "tok-eject-test")
			w.Header().Set("Location", "/redfish/v1/SessionService/Sessions/1")
			writeJSON(w, http.StatusCreated, "", map[string]any{"@odata.id": "/redfish/v1/SessionService/Sessions/1", "Id": "1"})
			return
		}
		writeJSON(w, http.StatusOK, "", map[string]any{"Members": []any{}})
	})
	mux.HandleFunc("/redfish/v1/SessionService/Sessions/1", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})

	mux.HandleFunc("/redfish/v1/Managers", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, "", map[string]any{
			"Members": []map[string]any{{"@odata.id": "/redfish/v1/Managers/1"}},
		})
	})
	mux.HandleFunc("/redfish/v1/Managers/1", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, "", map[string]any{
			"@odata.id":    "/redfish/v1/Managers/1",
			"Id":           "1",
			"VirtualMedia": map[string]any{"@odata.id": "/redfish/v1/Managers/1/VirtualMedia"},
		})
	})

	mux.HandleFunc("/redfish/v1/Systems", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, "", map[string]any{
			"Members": []map[string]any{{"@odata.id": "/redfish/v1/Systems/1"}},
		})
	})
	mux.HandleFunc("/redfish/v1/Systems/1", func(w http.ResponseWriter, _ *http.Request) {
		sys := map[string]any{"@odata.id": "/redfish/v1/Systems/1", "Id": "1"}
		if m.duplicateUnderSystem {
			sys["VirtualMedia"] = map[string]any{"@odata.id": "/redfish/v1/Systems/1/VirtualMedia"}
		}
		writeJSON(w, http.StatusOK, "", sys)
	})

	vmCollection := func(w http.ResponseWriter, _ *http.Request) {
		m.mu.Lock()
		members := []map[string]any{
			{"@odata.id": "/redfish/v1/Managers/1/VirtualMedia/" + m.slotID},
		}
		if m.includeRDOC {
			members = append(members, map[string]any{"@odata.id": "/redfish/v1/Managers/1/VirtualMedia/RDOC1"})
		}
		m.mu.Unlock()
		writeJSON(w, http.StatusOK, "", map[string]any{"Members": members})
	}
	mux.HandleFunc("/redfish/v1/Managers/1/VirtualMedia", vmCollection)
	mux.HandleFunc("/redfish/v1/Systems/1/VirtualMedia", vmCollection)

	// Internal Lenovo RDOC1 slot: read-only, Inserted=true, any mutation returns 405.
	mux.HandleFunc("/redfish/v1/Managers/1/VirtualMedia/RDOC1", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			m.mu.Lock()
			m.rdocTouched++
			m.mu.Unlock()
			writeJSON(w, http.StatusMethodNotAllowed, "", map[string]any{"error": map[string]any{"message": "RDOC is read-only"}})
			return
		}
		writeJSON(w, http.StatusOK, `"etag-rdoc"`, map[string]any{
			"@odata.id":  "/redfish/v1/Managers/1/VirtualMedia/RDOC1",
			"Id":         "RDOC1",
			"Name":       "Internal Driver Bundle",
			"Image":      "internal://drivers.img",
			"Inserted":   true,
			"MediaTypes": []string{"CD"},
		})
	})
	mux.HandleFunc("/redfish/v1/Managers/1/VirtualMedia/RDOC1/Actions/VirtualMedia.EjectMedia", func(w http.ResponseWriter, _ *http.Request) {
		m.mu.Lock()
		m.rdocTouched++
		m.mu.Unlock()
		writeJSON(w, http.StatusMethodNotAllowed, "", map[string]any{"error": map[string]any{"message": "RDOC cannot be ejected"}})
	})

	// Primary virtual media slot (EXT1 / CD1).
	slotPath := "/redfish/v1/Managers/1/VirtualMedia/" + m.slotID
	mux.HandleFunc(slotPath, func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()

		if r.Method == http.MethodGet {
			resp := map[string]any{
				"@odata.id":   slotPath,
				"@odata.etag": m.slotETag,
				"Id":          m.slotID,
				"Name":        "Virtual CD",
				"Image":       m.slotImage,
				"Inserted":    m.slotInserted,
				"MediaTypes":  []string{"CD", "DVD"},
			}
			if !m.failEjectAction {
				resp["Actions"] = map[string]any{
					"#VirtualMedia.EjectMedia": map[string]any{
						"target": slotPath + "/Actions/VirtualMedia.EjectMedia",
					},
				}
			}
			writeJSON(w, http.StatusOK, m.slotETag, resp)
			return
		}

		if r.Method == http.MethodPatch {
			m.patchCalls++
			if m.requireETagOnPatch && r.Header.Get("If-Match") != m.slotETag {
				writeJSON(w, http.StatusPreconditionRequired, m.slotETag, map[string]any{
					"error": map[string]any{"message": "428 Precondition Required: missing If-Match ETag"},
				})
				return
			}
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if m.lie200Always {
				writeJSON(w, http.StatusOK, m.slotETag, map[string]any{"Inserted": m.slotInserted})
				return
			}
			// Simulate BMC that ignores/lies on Image:null and only unmounts on Image:"".
			if m.lie200OnNullPatch {
				imgVal, hasImg := body["Image"]
				if !hasImg || imgVal == nil {
					writeJSON(w, http.StatusOK, m.slotETag, map[string]any{"Inserted": m.slotInserted})
					return
				}
				if s, ok := imgVal.(string); ok && s == "" {
					m.slotInserted = false
					m.slotImage = ""
					writeJSON(w, http.StatusOK, m.slotETag, map[string]any{"Inserted": false, "Image": ""})
					return
				}
			}
			m.slotInserted = false
			m.slotImage = ""
			writeJSON(w, http.StatusOK, m.slotETag, map[string]any{"Inserted": false})
			return
		}

		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	})

	mux.HandleFunc(slotPath+"/Actions/VirtualMedia.EjectMedia", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.ejectActionCalls++

		if m.failEjectAction {
			writeJSON(w, http.StatusMethodNotAllowed, "", map[string]any{"error": map[string]any{"message": "EjectMedia not supported"}})
			return
		}
		if m.failFirstPassBusy && m.busyAttempts == 0 {
			m.busyAttempts++
			writeJSON(w, http.StatusConflict, "", map[string]any{"error": map[string]any{"message": "medium locked by host"}})
			return
		}
		if m.errorOnSecondEject && !m.slotInserted {
			writeJSON(w, http.StatusBadRequest, "", map[string]any{"error": map[string]any{"message": "already ejected"}})
			return
		}
		if m.lie200Always {
			writeJSON(w, http.StatusOK, "", map[string]any{})
			return
		}
		m.slotInserted = false
		m.slotImage = ""
		writeJSON(w, http.StatusNoContent, "", nil)
	})

	return mux
}

func TestEjectAllVirtualMedia_LenovoXCC2_SkipsRDOC_ETag428_Silent200NullPatch(t *testing.T) {
	withFastEjectTimers(t)
	bmc := &mockEjectBMC{
		isLenovo:             true,
		duplicateUnderSystem: true,
		includeRDOC:          true,
		requireETagOnPatch:   true,
		lie200OnNullPatch:    true,
		failEjectAction:      true,
		slotID:               "EXT1",
		slotImage:            "http://192.168.10.2:8080/copper-live.iso",
		slotInserted:         true,
		slotETag:             `"etag-ext1-v1"`,
	}
	ts := httptest.NewServer(bmc.handler())
	defer ts.Close()

	c := New()
	out, err := c.EjectAllVirtualMedia(Target{Endpoint: ts.URL, Username: "admin", Password: "secret", Insecure: true})
	if err != nil {
		t.Fatalf("EjectAllVirtualMedia failed: %v (out=%#v)", err, out)
	}
	if bmc.slotInserted {
		t.Fatal("EXT1 is still Inserted=true after EjectAllVirtualMedia returned ok")
	}
	if bmc.rdocTouched != 0 {
		t.Fatalf("RDOC1 internal slot was touched %d times, want 0", bmc.rdocTouched)
	}
	results, _ := out["ejected"].([]EjectResult)
	if len(results) != 2 {
		t.Fatalf("expected 2 deduped slots (EXT1 + RDOC1), got %d: %#v", len(results), results)
	}
	seenEXT1, seenRDOC := false, false
	for _, r := range results {
		if r.ID == "EXT1" {
			seenEXT1 = true
			if !r.Ejected || r.Method != "patch-clear" {
				t.Fatalf("EXT1 result = %+v, want ejected via patch-clear", r)
			}
		}
		if r.ID == "RDOC1" {
			seenRDOC = true
			if !r.Ejected || r.Method != "skip-internal" {
				t.Fatalf("RDOC1 result = %+v, want skip-internal", r)
			}
		}
	}
	if !seenEXT1 || !seenRDOC {
		t.Fatalf("missing expected slots in %#v", results)
	}
}

func TestEjectAllVirtualMedia_DuplicateManagerAndSystemSlotEjectedOnce(t *testing.T) {
	withFastEjectTimers(t)
	bmc := &mockEjectBMC{
		duplicateUnderSystem: true,
		errorOnSecondEject:   true,
		slotID:               "CD1",
		slotImage:            "http://192.168.10.2:8080/live.iso",
		slotInserted:         true,
		slotETag:             `"etag-cd1"`,
	}
	ts := httptest.NewServer(bmc.handler())
	defer ts.Close()

	c := New()
	out, err := c.EjectAllVirtualMedia(Target{Endpoint: ts.URL, Username: "admin", Password: "secret", Insecure: true})
	if err != nil {
		t.Fatalf("EjectAllVirtualMedia failed on duplicate ODataID slot: %v", err)
	}
	if bmc.ejectActionCalls != 1 {
		t.Fatalf("expected EjectMedia called exactly once after ODataID dedupe, got %d", bmc.ejectActionCalls)
	}
	results, _ := out["ejected"].([]EjectResult)
	if len(results) != 1 || results[0].Method != "eject-action" {
		t.Fatalf("unexpected results: %#v", results)
	}
}

func TestEjectAllVirtualMedia_TransientHostLockRetriesAndSucceeds(t *testing.T) {
	withFastEjectTimers(t)
	bmc := &mockEjectBMC{
		failFirstPassBusy: true,
		lie200OnNullPatch: false,
		// Make PATCH also fail during first pass by requiring ETag that mismatches? Simpler:
		// First pass EjectMedia returns 409; PATCH falls through & succeeds or fails.
		// To test slot-level retry specifically, fail PATCH with 428 until EjectMedia succeeds on retry 2.
		requireETagOnPatch: false,
		slotID:             "CD1",
		slotImage:          "http://192.168.10.2:8080/live.iso",
		slotInserted:       true,
		slotETag:           `"etag-cd1"`,
	}
	// First pass: EjectMedia 409, PATCH lies 200 -> triggers retry #2 where EjectMedia succeeds!
	bmc.lie200OnNullPatch = false
	// Custom handler wrapper: reject PATCH with 409 on pass 1 only so pass 2 EjectMedia runs.
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPatch {
			bmc.mu.Lock()
			busy := bmc.ejectActionCalls <= 1
			bmc.mu.Unlock()
			if busy {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":{"message":"medium locked by host"}}`))
				return
			}
		}
		bmc.handler().ServeHTTP(w, r)
	}))
	defer ts.Close()

	c := New()
	out, err := c.EjectAllVirtualMedia(Target{Endpoint: ts.URL, Username: "admin", Password: "secret", Insecure: true})
	if err != nil {
		t.Fatalf("expected transient busy lock to succeed on retry: %v (out=%#v)", err, out)
	}
	if bmc.slotInserted {
		t.Fatal("CD1 should be ejected after retry")
	}
	if bmc.ejectActionCalls != 2 {
		t.Fatalf("expected 2 EjectMedia attempts (1 busy + 1 ok), got %d", bmc.ejectActionCalls)
	}
}

func TestEjectAllVirtualMedia_FailsLoudlyWhenBMCLies200AndStaysInserted(t *testing.T) {
	withFastEjectTimers(t)
	bmc := &mockEjectBMC{
		lie200Always: true,
		slotID:       "CD1",
		slotImage:    "http://192.168.10.2:8080/live.iso",
		slotInserted: true,
		slotETag:     `"etag-cd1"`,
	}
	ts := httptest.NewServer(bmc.handler())
	defer ts.Close()

	c := New()
	out, err := c.EjectAllVirtualMedia(Target{Endpoint: ts.URL, Username: "admin", Password: "secret", Insecure: true})
	if err == nil {
		t.Fatalf("expected error when BMC returns 200 but Inserted stays true, got ok: %#v", out)
	}
	if ok, _ := out["ok"].(bool); ok {
		t.Fatalf("expected out[ok]=false when eject did not stick: %#v", out)
	}
	if !strings.Contains(err.Error(), "still look busy") {
		t.Fatalf("unexpected error: %v", err)
	}
}
