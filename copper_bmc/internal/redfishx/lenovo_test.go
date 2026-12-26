package redfishx

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/stmcginnis/gofish"
	"github.com/stmcginnis/gofish/schemas"
)

func boolPtr(b bool) *bool { return &b }

func TestLenovoDetection(t *testing.T) {
	if !isLenovoServiceRoot(&gofish.Service{Vendor: "Lenovo"}) {
		t.Fatal("expected Vendor=Lenovo to match")
	}
	if !isLenovoServiceRoot(&gofish.Service{Product: "ThinkSystem SR650 V3"}) {
		t.Fatal("expected Product=ThinkSystem to match")
	}
	if !isLenovoServiceRoot(&gofish.Service{OEM: json.RawMessage(`{"Lenovo":{"XCC2Version":"1.0"}}`)}) {
		t.Fatal("expected Oem.Lenovo to match")
	}
	if isLenovoServiceRoot(&gofish.Service{Vendor: "HPE", Product: "ProLiant DL380 Gen10"}) {
		t.Fatal("HPE must not match Lenovo")
	}
	if isLenovoServiceRoot(&gofish.Service{Vendor: "Supermicro", OEM: json.RawMessage(`{"Supermicro":{}}`)}) {
		t.Fatal("Supermicro must not match Lenovo")
	}

	if !isLenovoSystem(&schemas.ComputerSystem{Manufacturer: "Lenovo"}) {
		t.Fatal("expected Manufacturer=Lenovo to match")
	}
	if !isLenovoSystem(&schemas.ComputerSystem{Model: "ThinkSystem SR650 V3"}) {
		t.Fatal("expected Model=ThinkSystem to match")
	}
	if !isLenovoSystem(&schemas.ComputerSystem{OEM: json.RawMessage(`{"Lenovo":{}}`)}) {
		t.Fatal("expected system Oem.Lenovo to match")
	}
	if isLenovoSystem(&schemas.ComputerSystem{Manufacturer: "Dell Inc.", Model: "PowerEdge R750"}) {
		t.Fatal("Dell must not match Lenovo")
	}

	if !isLenovoVirtualMediaSlots([]vmCandidate{{vm: &schemas.VirtualMedia{Entity: schemas.Entity{ID: "RDOC1"}}}}) {
		t.Fatal("RDOC1 should identify Lenovo")
	}
	if isLenovoVirtualMediaSlots([]vmCandidate{{vm: &schemas.VirtualMedia{Entity: schemas.Entity{ID: "CD1"}}}}) {
		t.Fatal("CD1 must not identify Lenovo")
	}
}

func TestOrderLenovoVirtualMediaCandidates(t *testing.T) {
	cands := []vmCandidate{
		{vm: &schemas.VirtualMedia{Entity: schemas.Entity{ID: "RDOC1", ODataID: "/redfish/v1/Managers/1/VirtualMedia/RDOC1"}, MediaTypes: []schemas.VirtualMediaType{schemas.CDVirtualMediaType}}, source: "manager:1"},
		{vm: &schemas.VirtualMedia{Entity: schemas.Entity{ID: "Remote1", ODataID: "/redfish/v1/Managers/1/VirtualMedia/Remote1"}, MediaTypes: []schemas.VirtualMediaType{schemas.CDVirtualMediaType}}, source: "manager:1"},
		{vm: &schemas.VirtualMedia{Entity: schemas.Entity{ID: "EXT2", ODataID: "/redfish/v1/Managers/1/VirtualMedia/EXT2"}, MediaTypes: []schemas.VirtualMediaType{schemas.CDVirtualMediaType}}, source: "manager:1"},
		{vm: &schemas.VirtualMedia{Entity: schemas.Entity{ID: "EXT1", ODataID: "/redfish/v1/Managers/1/VirtualMedia/EXT1"}, Inserted: boolPtr(true), MediaTypes: []schemas.VirtualMediaType{schemas.CDVirtualMediaType}}, source: "manager:1"},
		{vm: &schemas.VirtualMedia{Entity: schemas.Entity{ID: "EXT3", ODataID: "/redfish/v1/Managers/1/VirtualMedia/EXT3"}, MediaTypes: []schemas.VirtualMediaType{schemas.CDVirtualMediaType}}, source: "manager:1"},
		// Duplicate ODataID should be deduplicated.
		{vm: &schemas.VirtualMedia{Entity: schemas.Entity{ID: "EXT2", ODataID: "/redfish/v1/Managers/1/VirtualMedia/EXT2"}, MediaTypes: []schemas.VirtualMediaType{schemas.CDVirtualMediaType}}, source: "system:1"},
	}

	got := orderLenovoVirtualMediaCandidates(cands)
	var ids []string
	for _, c := range got {
		ids = append(ids, c.vm.ID)
	}
	want := []string{"EXT2", "EXT3", "EXT1", "Remote1", "RDOC1"}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("got order %v, want %v", ids, want)
	}
}

func TestBuildLenovoInsertStrategiesPrefersInsertedTrue(t *testing.T) {
	c := New()
	vm := &schemas.VirtualMedia{
		Entity:              schemas.Entity{ID: "EXT1"},
		MediaTypes:          []schemas.VirtualMediaType{schemas.CDVirtualMediaType, schemas.DVDVirtualMediaType},
		SupportsMediaInsert: false,
	}

	lenovoStrats := c.buildLenovoInsertStrategies(vm, "http://10.0.0.1/live.iso")
	if len(lenovoStrats) == 0 {
		t.Fatal("expected strategies")
	}
	if lenovoStrats[0].name != "standard-no-protocol" {
		t.Fatalf("expected standard-no-protocol first on Lenovo, got %q", lenovoStrats[0].name)
	}
	if lenovoStrats[0].params.Inserted == nil || !*lenovoStrats[0].params.Inserted {
		t.Fatal("expected Inserted=true on first Lenovo strategy")
	}
	for _, s := range lenovoStrats {
		if s.name == "image-only" {
			t.Fatal("image-only must not be included for PATCH-only Lenovo slots")
		}
	}

	// Non-Lenovo ladder must remain unchanged (image-only first for Supermicro).
	genericStrats := c.buildInsertStrategies(vm, "http://10.0.0.1/live.iso")
	if genericStrats[0].name != "image-only" {
		t.Fatalf("non-Lenovo must keep image-only first, got %q", genericStrats[0].name)
	}
}

// mockRedfishBMC simulates either a Lenovo ThinkSystem SR650 V3 (XCC2) or a
// standard non-Lenovo BMC (HPE/Supermicro) for end-to-end MountBootMedia tests.
type mockRedfishBMC struct {
	mu sync.Mutex

	// Config
	vendor                string
	omitServiceRootVendor bool
	manufacturer          string
	model                 string
	powerState            string
	rejectBootModeOnPatch bool // simulates UEFI-only SR650 V3 rejecting BootSourceOverrideMode
	ignoreCdBootOverride  bool // simulates 200 OK on Cd that leaves Target=None
	requireInsertedTrue   bool // PATCH without Inserted=true returns 200 but leaves Inserted=false
	unmountOnLogout       bool // simulates Lenovo XCC auto-unmounting VM on session DELETE

	// State
	sessionsCreated int
	sessionsDeleted int
	basicAuthCalls  int
	pendingPatched  bool
	ext1Image       string
	ext1Inserted    bool
	cd1Image        string
	cd1Inserted     bool
	bootTarget      string
	bootEnabled     string
	bootMode        string
	bootOrder       []string
	bootOrderMutated bool
	resetTypes      []string
	sysETagVer      int
}

func (m *mockRedfishBMC) handler() http.Handler {
	mux := http.NewServeMux()

	writeJSON := func(w http.ResponseWriter, status int, etag string, v any) {
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}

	trackAuth := func(r *http.Request) {
		if strings.HasPrefix(r.Header.Get("Authorization"), "Basic ") {
			m.basicAuthCalls++
		}
	}

	mux.HandleFunc("/redfish/v1/", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		trackAuth(r)
		root := map[string]any{
			"@odata.id":      "/redfish/v1/",
			"@odata.type":    "#ServiceRoot.v1_15_0.ServiceRoot",
			"Id":             "RootService",
			"Name":           "Root Service",
			"RedfishVersion": "1.20.0",
			"Systems":        map[string]any{"@odata.id": "/redfish/v1/Systems"},
			"Managers":       map[string]any{"@odata.id": "/redfish/v1/Managers"},
			"SessionService": map[string]any{"@odata.id": "/redfish/v1/SessionService"},
			"Links": map[string]any{
				"Sessions": map[string]any{"@odata.id": "/redfish/v1/SessionService/Sessions"},
			},
		}
		if !m.omitServiceRootVendor && m.vendor != "" {
			root["Vendor"] = m.vendor
			if strings.EqualFold(m.vendor, "Lenovo") {
				root["Oem"] = map[string]any{"Lenovo": map[string]any{"XCC2Version": "TNE100A"}}
			}
		}
		writeJSON(w, http.StatusOK, "", root)
	})

	mux.HandleFunc("/redfish/v1/SessionService", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, "", map[string]any{
			"@odata.id": "/redfish/v1/SessionService",
			"Sessions":  map[string]any{"@odata.id": "/redfish/v1/SessionService/Sessions"},
		})
	})

	mux.HandleFunc("/redfish/v1/SessionService/Sessions", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if r.Method == http.MethodPost {
			m.sessionsCreated++
			w.Header().Set("X-Auth-Token", "tok-1")
			w.Header().Set("Location", "/redfish/v1/SessionService/Sessions/1")
			writeJSON(w, http.StatusCreated, "", map[string]any{
				"@odata.id": "/redfish/v1/SessionService/Sessions/1",
				"Id":        "1",
			})
			return
		}
		writeJSON(w, http.StatusOK, "", map[string]any{"Members": []any{}})
	})

	mux.HandleFunc("/redfish/v1/SessionService/Sessions/1", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if r.Method == http.MethodDelete {
			m.sessionsDeleted++
			if m.unmountOnLogout {
				m.ext1Inserted = false
				m.ext1Image = ""
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.WriteHeader(http.StatusOK)
	})

	mux.HandleFunc("/redfish/v1/Managers", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		trackAuth(r)
		writeJSON(w, http.StatusOK, "", map[string]any{
			"@odata.id": "/redfish/v1/Managers",
			"Members":   []any{map[string]any{"@odata.id": "/redfish/v1/Managers/1"}},
		})
	})

	mux.HandleFunc("/redfish/v1/Managers/1", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		trackAuth(r)
		writeJSON(w, http.StatusOK, "", map[string]any{
			"@odata.id":    "/redfish/v1/Managers/1",
			"Id":           "1",
			"VirtualMedia": map[string]any{"@odata.id": "/redfish/v1/Managers/1/VirtualMedia"},
		})
	})

	mux.HandleFunc("/redfish/v1/Managers/1/VirtualMedia", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		trackAuth(r)
		var members []any
		if strings.EqualFold(m.manufacturer, "Lenovo") {
			members = []any{
				map[string]any{"@odata.id": "/redfish/v1/Managers/1/VirtualMedia/RDOC1"},
				map[string]any{"@odata.id": "/redfish/v1/Managers/1/VirtualMedia/Remote1"},
				map[string]any{"@odata.id": "/redfish/v1/Managers/1/VirtualMedia/EXT1"},
			}
		} else {
			members = []any{
				map[string]any{"@odata.id": "/redfish/v1/Managers/1/VirtualMedia/CD1"},
			}
		}
		writeJSON(w, http.StatusOK, "", map[string]any{
			"@odata.id": "/redfish/v1/Managers/1/VirtualMedia",
			"Members":   members,
		})
	})

	mux.HandleFunc("/redfish/v1/Managers/1/VirtualMedia/RDOC1", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		trackAuth(r)
		if r.Method == http.MethodPatch {
			writeJSON(w, http.StatusBadRequest, "", map[string]any{"error": map[string]any{"message": "RDOC1 does not support remote HTTP mount"}})
			return
		}
		writeJSON(w, http.StatusOK, "", map[string]any{
			"@odata.id":  "/redfish/v1/Managers/1/VirtualMedia/RDOC1",
			"Id":         "RDOC1",
			"Name":       "RDOC1",
			"MediaTypes": []string{"CD", "DVD"},
			"Inserted":   false,
		})
	})

	mux.HandleFunc("/redfish/v1/Managers/1/VirtualMedia/Remote1", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		trackAuth(r)
		if r.Method == http.MethodPatch {
			writeJSON(w, http.StatusBadRequest, "", map[string]any{"error": map[string]any{"message": "Remote1 is KVM only"}})
			return
		}
		writeJSON(w, http.StatusOK, "", map[string]any{
			"@odata.id":  "/redfish/v1/Managers/1/VirtualMedia/Remote1",
			"Id":         "Remote1",
			"Name":       "Remote1",
			"MediaTypes": []string{"CD", "DVD"},
			"Inserted":   false,
		})
	})

	mux.HandleFunc("/redfish/v1/Managers/1/VirtualMedia/EXT1", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		trackAuth(r)
		if r.Method == http.MethodPatch {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if img, ok := body["Image"].(string); ok {
				m.ext1Image = img
			}
			if ins, ok := body["Inserted"].(bool); ok {
				m.ext1Inserted = ins
			} else if !m.requireInsertedTrue && m.ext1Image != "" {
				m.ext1Inserted = true
			}
			writeJSON(w, http.StatusOK, `"ext1-etag"`, map[string]any{
				"@odata.id": "/redfish/v1/Managers/1/VirtualMedia/EXT1",
				"Id":        "EXT1",
				"Image":     m.ext1Image,
				"Inserted":  m.ext1Inserted,
			})
			return
		}
		writeJSON(w, http.StatusOK, `"ext1-etag"`, map[string]any{
			"@odata.id":  "/redfish/v1/Managers/1/VirtualMedia/EXT1",
			"Id":         "EXT1",
			"Name":       "EXT1",
			"MediaTypes": []string{"CD", "DVD", "USBStick"},
			"Image":      m.ext1Image,
			"Inserted":   m.ext1Inserted,
		})
	})

	mux.HandleFunc("/redfish/v1/Managers/1/VirtualMedia/CD1", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		trackAuth(r)
		writeJSON(w, http.StatusOK, `"cd1-etag"`, map[string]any{
			"@odata.id":  "/redfish/v1/Managers/1/VirtualMedia/CD1",
			"Id":         "CD1",
			"Name":       "CD1",
			"MediaTypes": []string{"CD", "DVD"},
			"Image":      m.cd1Image,
			"Inserted":   m.cd1Inserted,
			"Actions": map[string]any{
				"#VirtualMedia.InsertMedia": map[string]any{
					"target": "/redfish/v1/Managers/1/VirtualMedia/CD1/Actions/VirtualMedia.InsertMedia",
				},
			},
		})
	})

	mux.HandleFunc("/redfish/v1/Managers/1/VirtualMedia/CD1/Actions/VirtualMedia.InsertMedia", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		trackAuth(r)
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if img, ok := body["Image"].(string); ok {
			m.cd1Image = img
			m.cd1Inserted = true
		}
		writeJSON(w, http.StatusOK, "", map[string]any{"status": "ok"})
	})

	mux.HandleFunc("/redfish/v1/Systems", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		trackAuth(r)
		writeJSON(w, http.StatusOK, "", map[string]any{
			"@odata.id": "/redfish/v1/Systems",
			"Members":   []any{map[string]any{"@odata.id": "/redfish/v1/Systems/1"}},
		})
	})

	mux.HandleFunc("/redfish/v1/Systems/1/Pending", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		trackAuth(r)
		if r.Method == http.MethodPatch {
			m.pendingPatched = true
			// Simulate Lenovo /Pending silently returning 200 without changing active Boot!
			writeJSON(w, http.StatusOK, `"pending-etag"`, map[string]any{"@odata.id": "/redfish/v1/Systems/1/Pending"})
			return
		}
		writeJSON(w, http.StatusOK, `"pending-etag"`, map[string]any{"@odata.id": "/redfish/v1/Systems/1/Pending"})
	})

	mux.HandleFunc("/redfish/v1/Systems/1", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		trackAuth(r)
		etag := `"sys-etag-` + string(rune('0'+m.sysETagVer)) + `"`

		if r.Method == http.MethodPatch {
			var body struct {
				Boot map[string]any `json:"Boot"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if _, hasOrder := body.Boot["BootOrder"]; hasOrder {
				m.bootOrderMutated = true
			}
			if _, hasMode := body.Boot["BootSourceOverrideMode"]; hasMode && m.rejectBootModeOnPatch {
				writeJSON(w, http.StatusBadRequest, etag, map[string]any{
					"error": map[string]any{"message": "BootSourceOverrideMode is read-only on UEFI-only V3"},
				})
				return
			}
			target, _ := body.Boot["BootSourceOverrideTarget"].(string)
			enabled, _ := body.Boot["BootSourceOverrideEnabled"].(string)
			mode, _ := body.Boot["BootSourceOverrideMode"].(string)
			if m.ignoreCdBootOverride && strings.EqualFold(target, "Cd") {
				// Return 200 OK without actually applying Cd override.
				writeJSON(w, http.StatusOK, etag, map[string]any{"@odata.id": "/redfish/v1/Systems/1"})
				return
			}
			if target != "" {
				m.bootTarget = target
			}
			if enabled != "" {
				m.bootEnabled = enabled
			}
			if mode != "" {
				m.bootMode = mode
			}
			m.sysETagVer++
			newETag := `"sys-etag-` + string(rune('0'+m.sysETagVer)) + `"`
			writeJSON(w, http.StatusOK, newETag, map[string]any{"@odata.id": "/redfish/v1/Systems/1"})
			return
		}

		sys := map[string]any{
			"@odata.id":    "/redfish/v1/Systems/1",
			"@odata.etag":  etag,
			"Id":           "1",
			"Name":         "System",
			"Manufacturer": m.manufacturer,
			"Model":        m.model,
			"PowerState":   m.powerState,
			"Boot": map[string]any{
				"BootSourceOverrideTarget":                       m.bootTarget,
				"BootSourceOverrideEnabled":                      m.bootEnabled,
				"BootSourceOverrideMode":                         m.bootMode,
				"BootOrder":                                      m.bootOrder,
				"BootSourceOverrideTarget@Redfish.AllowableValues": []string{"None", "Pxe", "Cd", "Usb", "Hdd", "BiosSetup", "UefiTarget"},
			},
			"Actions": map[string]any{
				"#ComputerSystem.Reset": map[string]any{
					"target": "/redfish/v1/Systems/1/Actions/ComputerSystem.Reset",
					"ResetType@Redfish.AllowableValues": []string{
						"On", "ForceOff", "GracefulRestart", "ForceRestart",
					},
				},
			},
		}
		if strings.EqualFold(m.manufacturer, "Lenovo") {
			sys["@Redfish.Settings"] = map[string]any{
				"SettingsObject": map[string]any{"@odata.id": "/redfish/v1/Systems/1/Pending"},
			}
			sys["Oem"] = map[string]any{"Lenovo": map[string]any{}}
		}
		writeJSON(w, http.StatusOK, etag, sys)
	})

	mux.HandleFunc("/redfish/v1/Systems/1/Actions/ComputerSystem.Reset", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		trackAuth(r)
		var body struct {
			ResetType string `json:"ResetType"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.resetTypes = append(m.resetTypes, body.ResetType)
		writeJSON(w, http.StatusNoContent, "", nil)
	})

	return mux
}

func TestMountBootMedia_LenovoSR650V3(t *testing.T) {
	prevDelay := lenovoVerifyRetryDelay
	lenovoVerifyRetryDelay = 0
	defer func() { lenovoVerifyRetryDelay = prevDelay }()

	bmc := &mockRedfishBMC{
		vendor:                "Lenovo",
		manufacturer:          "Lenovo",
		model:                 "ThinkSystem SR650 V3",
		powerState:            "On",
		rejectBootModeOnPatch: true,
		requireInsertedTrue:   true,
		unmountOnLogout:       true,
		bootTarget:            "None",
		bootEnabled:           "Disabled",
		bootMode:              "UEFI",
		bootOrder:             []string{"Boot0001", "Boot0002"},
	}
	srv := httptest.NewTLSServer(bmc.handler())
	defer srv.Close()

	c := New()
	res, err := c.MountBootMedia(Target{
		Endpoint: srv.URL,
		Username: "USERID",
		Password: "secret",
		Insecure: true,
	}, MountMediaRequest{
		ImageURL: "http://192.168.10.20:8080/live.iso",
		Reboot:   true,
	})
	if err != nil {
		t.Fatalf("MountBootMedia failed: %v", err)
	}

	if bmc.sessionsCreated != 0 || bmc.sessionsDeleted != 0 {
		t.Fatalf("expected BasicAuth (no sessions), got created=%d deleted=%d", bmc.sessionsCreated, bmc.sessionsDeleted)
	}
	if bmc.basicAuthCalls == 0 {
		t.Fatal("expected HTTP BasicAuth requests")
	}
	if !bmc.ext1Inserted || bmc.ext1Image != "http://192.168.10.20:8080/live.iso" {
		t.Fatalf("expected EXT1 to stay mounted after return, got inserted=%v image=%q", bmc.ext1Inserted, bmc.ext1Image)
	}
	if bmc.pendingPatched {
		t.Fatal("must NOT patch /redfish/v1/Systems/1/Pending on Lenovo")
	}
	if bmc.bootOrderMutated {
		t.Fatal("must NOT modify persistent BootOrder")
	}
	if bmc.bootTarget != "Cd" || bmc.bootEnabled != "Once" {
		t.Fatalf("expected verified boot override Cd/Once, got target=%q enabled=%q", bmc.bootTarget, bmc.bootEnabled)
	}
	if res["boot_target"] != "Cd" || res["rebooted"] != true {
		t.Fatalf("unexpected result: %#v", res)
	}
	if !reflect.DeepEqual(bmc.resetTypes, []string{"ForceRestart"}) {
		t.Fatalf("expected ForceRestart, got %v", bmc.resetTypes)
	}
}

func TestMountBootMedia_LenovoSilentCdIgnoreFallsBackToUsb(t *testing.T) {
	prevDelay := lenovoVerifyRetryDelay
	lenovoVerifyRetryDelay = 0
	defer func() { lenovoVerifyRetryDelay = prevDelay }()

	bmc := &mockRedfishBMC{
		vendor:               "Lenovo",
		manufacturer:         "Lenovo",
		model:                "ThinkSystem SR650 V3",
		powerState:           "Off",
		ignoreCdBootOverride: true,
		requireInsertedTrue:  true,
		unmountOnLogout:      true,
		bootTarget:           "None",
		bootEnabled:          "Disabled",
		bootMode:             "UEFI",
	}
	srv := httptest.NewTLSServer(bmc.handler())
	defer srv.Close()

	c := New()
	res, err := c.MountBootMedia(Target{
		Endpoint: srv.URL,
		Username: "USERID",
		Password: "secret",
		Insecure: true,
	}, MountMediaRequest{
		ImageURL: "http://192.168.10.20:8080/live.iso",
		Reboot:   true,
	})
	if err != nil {
		t.Fatalf("MountBootMedia failed: %v", err)
	}
	if bmc.bootTarget != "Usb" || bmc.bootEnabled != "Once" {
		t.Fatalf("expected fallback to Usb/Once after Cd did not stick, got target=%q enabled=%q", bmc.bootTarget, bmc.bootEnabled)
	}
	if res["boot_target"] != "Usb" {
		t.Fatalf("expected result boot_target=Usb, got %v", res["boot_target"])
	}
	if !reflect.DeepEqual(bmc.resetTypes, []string{"On"}) {
		t.Fatalf("expected PowerState=Off to trigger On reset, got %v", bmc.resetTypes)
	}
}

func TestMountBootMedia_LenovoFallbackDetectionReconnectsBasicAuth(t *testing.T) {
	prevDelay := lenovoVerifyRetryDelay
	lenovoVerifyRetryDelay = 0
	defer func() { lenovoVerifyRetryDelay = prevDelay }()

	bmc := &mockRedfishBMC{
		vendor:                "Lenovo",
		omitServiceRootVendor: true, // /redfish/v1/ omits Vendor & Oem
		manufacturer:          "Lenovo",
		model:                 "ThinkSystem SR650 V3",
		powerState:            "On",
		requireInsertedTrue:   true,
		unmountOnLogout:       true,
		bootTarget:            "None",
		bootEnabled:           "Disabled",
		bootMode:              "UEFI",
	}
	srv := httptest.NewTLSServer(bmc.handler())
	defer srv.Close()

	c := New()
	_, err := c.MountBootMedia(Target{
		Endpoint: srv.URL,
		Username: "USERID",
		Password: "secret",
		Insecure: true,
	}, MountMediaRequest{
		ImageURL: "http://192.168.10.20:8080/live.iso",
		Reboot:   false,
	})
	if err != nil {
		t.Fatalf("MountBootMedia failed: %v", err)
	}
	// Initial session must be closed BEFORE mounting, then BasicAuth mounts EXT1 so it stays mounted!
	if bmc.sessionsCreated != 1 || bmc.sessionsDeleted != 1 {
		t.Fatalf("expected 1 initial session closed before BasicAuth reconnect, got created=%d deleted=%d",
			bmc.sessionsCreated, bmc.sessionsDeleted)
	}
	if !bmc.ext1Inserted {
		t.Fatal("EXT1 should remain mounted because mount ran on BasicAuth after reconnect")
	}
}

func TestMountBootMedia_NonLenovoUnchanged(t *testing.T) {
	bmc := &mockRedfishBMC{
		vendor:       "HPE",
		manufacturer: "HPE",
		model:        "ProLiant DL380 Gen10",
		powerState:   "On",
		bootTarget:   "None",
		bootEnabled:  "Disabled",
		bootMode:     "UEFI",
	}
	srv := httptest.NewTLSServer(bmc.handler())
	defer srv.Close()

	c := New()
	res, err := c.MountBootMedia(Target{
		Endpoint: srv.URL,
		Username: "admin",
		Password: "secret",
		Insecure: true,
	}, MountMediaRequest{
		ImageURL: "http://192.168.10.20:8080/live.iso",
		Reboot:   true,
	})
	if err != nil {
		t.Fatalf("MountBootMedia failed on non-Lenovo: %v", err)
	}
	if bmc.sessionsCreated != 1 || bmc.sessionsDeleted != 1 {
		t.Fatalf("non-Lenovo must keep session auth + Logout, got created=%d deleted=%d",
			bmc.sessionsCreated, bmc.sessionsDeleted)
	}
	if bmc.basicAuthCalls != 0 {
		t.Fatalf("non-Lenovo must not switch to BasicAuth, got %d calls", bmc.basicAuthCalls)
	}
	if !bmc.cd1Inserted || bmc.bootTarget != "Cd" || bmc.bootEnabled != "Once" {
		t.Fatalf("unexpected non-Lenovo state: inserted=%v target=%q enabled=%q",
			bmc.cd1Inserted, bmc.bootTarget, bmc.bootEnabled)
	}
	if res["boot_target"] != "Cd" || res["rebooted"] != true {
		t.Fatalf("unexpected result: %#v", res)
	}
}
