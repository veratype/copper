package web

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"copper_control_plane/internal/store"

	"copper_dhcp"
)

func putJSON(t *testing.T, handler http.HandlerFunc, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPut, path, bytes.NewReader(raw))
	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func getJSON(t *testing.T, handler http.HandlerFunc, path string) map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	handler(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s HTTP %d: %s", path, rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode GET %s: %v", path, err)
	}
	return out
}

// Verifies that entries typed in Data DHCP "Additional allow MACs", "Deny MACs",
// and "Additional reservations" NEVER vanish across:
//  1. Initial save
//  2. Ephemeral orphan DHCP leases arriving ("Leases without inventory")
//  3. Server Redfish/live-OS inventory discovering those exact MACs
//  4. Leases expiring after lease_time
//  5. Updating an IP or deleting an entry cleanly without phantom resurrection
func TestDataDHCP_AdditionalAllowAndReservationsNeverVanishAcrossLifecycle(t *testing.T) {
	srv, st := newScenarioTestServer(t, "root")
	mgr := copper_dhcp.NewManager()
	mgr.SetLeaseBackend(st.NewDataDHCPLeaseBackend())
	srv.localDHCP = mgr

	// Use Enabled=false so tests don't require CAP_NET_BIND_SERVICE for port 67,
	// while still exercising full parse + save + payload round-trip; also verify
	// cfg.Normalize() directly with Enabled=true.
	saveBody := apiDHCPFormBody{
		Enabled:        false,
		Listen:         "0.0.0.0:67",
		ServerIP:       "10.0.0.2",
		Subnet:         "10.0.0.0/24",
		RangeStart:     "10.0.0.100",
		RangeEnd:       "10.0.0.200",
		LeaseTime:      "1h",
		AllowAll:       false,
		AllowMACsExtra: "AA:BB:CC:DD:EE:01\nFA:FB:FC:*",
		DenyMACs:       "aa:bb:cc:dd:ee:02\nfa:fb:fc:00:*",
		Reservations:   "AA:BB:CC:DD:EE:99,10.0.0.50",
	}

	rec := putJSON(t, srv.handleAPIDHCPDataSave, "/api/dhcp/data", saveBody)
	if rec.Code != http.StatusOK {
		t.Fatalf("PUT /api/dhcp/data HTTP %d: %s", rec.Code, rec.Body.String())
	}

	assertIntact := func(phase string) {
		t.Helper()
		data := getJSON(t, srv.handleAPIDHCPDataGet, "/api/dhcp/data")
		allowTxt, _ := data["allow_macs_text"].(string)
		denyTxt, _ := data["deny_macs_text"].(string)
		resTxt, _ := data["reservations_text"].(string)

		if allowTxt != "aa:bb:cc:dd:ee:01\nfa:fb:fc:*" {
			t.Fatalf("[%s] allow_macs_text = %q, want %q", phase, allowTxt, "aa:bb:cc:dd:ee:01\nfa:fb:fc:*")
		}
		if denyTxt != "aa:bb:cc:dd:ee:02\nfa:fb:fc:00:*" {
			t.Fatalf("[%s] deny_macs_text = %q, want %q", phase, denyTxt, "aa:bb:cc:dd:ee:02\nfa:fb:fc:00:*")
		}
		if resTxt != "aa:bb:cc:dd:ee:99,10.0.0.50" {
			t.Fatalf("[%s] reservations_text = %q, want %q", phase, resTxt, "aa:bb:cc:dd:ee:99,10.0.0.50")
		}

		// Confirm DHCP enforcement config works identically when enabled.
		savedCfg, err := st.GetLocalDHCPConfig()
		if err != nil {
			t.Fatalf("[%s] load saved cfg: %v", phase, err)
		}
		savedCfg.Enabled = true
		norm, err := savedCfg.Normalize()
		if err != nil {
			t.Fatalf("[%s] Normalize saved cfg: %v", phase, err)
		}
		hwRes, _ := net.ParseMAC("aa:bb:cc:dd:ee:99")
		if !norm.MACAllowed(hwRes) || norm.ReserveMAC["aa:bb:cc:dd:ee:99"].String() != "10.0.0.50" {
			t.Fatalf("[%s] reservation not active in Normalized config", phase)
		}
	}

	// Phase 1: right after save (no leases, no inventory)
	assertIntact("after-save")

	// Phase 2: orphan DHCP leases arrive for BOTH ee:01 and ee:99 ("Leases without inventory")
	mustSetDataLeases(t, st,
		copper_dhcp.Lease{MAC: "aa:bb:cc:dd:ee:01", IP: net.ParseIP("10.0.0.101"), ExpiresAt: time.Now().Add(time.Hour)},
		copper_dhcp.Lease{MAC: "aa:bb:cc:dd:ee:99", IP: net.ParseIP("10.0.0.50"), ExpiresAt: time.Now().Add(time.Hour), Reserved: true},
	)
	assertIntact("orphan-leases-active")

	// Phase 3: Redfish/live-OS inventory discovers BOTH MACs on a real server
	mustCreateServerWithInventory(t, st, "node-01", "172.16.113.10", `{
  "system": {"manufacturer": "Supermicro", "serial_number": "SN-01"},
  "network": [
    {"id": "1", "name": "ens1f0", "mac_address": "aa:bb:cc:dd:ee:01"},
    {"id": "2", "name": "ens1f1", "mac_address": "aa:bb:cc:dd:ee:99"}
  ]
}`)
	assertIntact("discovered-in-inventory")

	// Also verify ee:99 was NOT duplicated into the server accordion's inline reserve_ip box
	// (so editing/deleting it in Additional reservations has a single source of truth).
	pd := srv.dataDHCPPageData("")
	for _, g := range pd.HostServers {
		for _, nic := range g.NICs {
			if nic.MAC == "aa:bb:cc:dd:ee:99" && nic.ReserveIP != "" {
				t.Fatalf("ee:99 reservation duplicated into accordion reserve_ip=%q", nic.ReserveIP)
			}
			if nic.MAC == "aa:bb:cc:dd:ee:01" && nic.Selected {
				t.Fatalf("ee:01 allow rule duplicated into accordion checkbox")
			}
		}
	}

	// Phase 4: Leases expire and disappear
	mustSetDataLeases(t, st)
	assertIntact("after-lease-expiry")

	// Phase 5: Admin updates ee:99 IP from .50 -> .60 and removes ee:01 from Additional allow MACs.
	saveBody.AllowMACsExtra = "FA:FB:FC:*"
	saveBody.Reservations = "aa:bb:cc:dd:ee:99,10.0.0.60"
	rec2 := putJSON(t, srv.handleAPIDHCPDataSave, "/api/dhcp/data", saveBody)
	if rec2.Code != http.StatusOK {
		t.Fatalf("Phase 5 PUT HTTP %d: %s", rec2.Code, rec2.Body.String())
	}
	data5 := getJSON(t, srv.handleAPIDHCPDataGet, "/api/dhcp/data")
	if got, _ := data5["allow_macs_text"].(string); got != "fa:fb:fc:*" {
		t.Fatalf("Phase 5 allow_macs_text = %q, want %q", got, "fa:fb:fc:*")
	}
	if got, _ := data5["reservations_text"].(string); got != "aa:bb:cc:dd:ee:99,10.0.0.60" {
		t.Fatalf("Phase 5 reservations_text = %q, want %q", got, "aa:bb:cc:dd:ee:99,10.0.0.60")
	}
}

// Verifies malformed lines or invalid DHCP config return HTTP 400 with saved=false
// and NEVER wipe previously saved reservations or clobber the browser's draft.
func TestDataDHCP_ValidationErrorNeverWipesSavedConfigOrUserInput(t *testing.T) {
	srv, st := newScenarioTestServer(t, "root")
	mgr := copper_dhcp.NewManager()
	mgr.SetLeaseBackend(st.NewDataDHCPLeaseBackend())
	srv.localDHCP = mgr

	good := apiDHCPFormBody{
		Enabled:        false,
		Listen:         "0.0.0.0:67",
		ServerIP:       "10.0.0.2",
		Subnet:         "10.0.0.0/24",
		RangeStart:     "10.0.0.100",
		RangeEnd:       "10.0.0.200",
		LeaseTime:      "1h",
		AllowMACsExtra: "fa:fb:fc:*",
		Reservations:   "aa:bb:cc:dd:ee:99,10.0.0.50",
	}
	if rec := putJSON(t, srv.handleAPIDHCPDataSave, "/api/dhcp/data", good); rec.Code != http.StatusOK {
		t.Fatalf("initial save failed: %d %s", rec.Code, rec.Body.String())
	}

	badCases := []struct {
		name   string
		mutate func(*apiDHCPFormBody)
		errSub string
	}{
		{
			name:   "missing comma in reservation",
			mutate: func(b *apiDHCPFormBody) { b.Reservations = "aa:bb:cc:dd:ee:99 10.0.0.50" },
			errSub: "mac,ip",
		},
		{
			name:   "invalid reservation IP",
			mutate: func(b *apiDHCPFormBody) { b.Reservations = "aa:bb:cc:dd:ee:99,10.0.0.999" },
			errSub: "invalid IPv4",
		},
		{
			name:   "invalid wildcard in additional allow MACs",
			mutate: func(b *apiDHCPFormBody) { b.AllowMACsExtra = "fa:fb:fc:*\nzz:bb:*" },
			errSub: "additional allow MACs",
		},
		{
			name: "reservation outside subnet when enabled",
			mutate: func(b *apiDHCPFormBody) {
				b.Enabled = true
				b.Reservations = "aa:bb:cc:dd:ee:99,192.168.1.50"
			},
			errSub: "not in subnet",
		},
	}

	for _, tc := range badCases {
		b := good
		tc.mutate(&b)
		rec := putJSON(t, srv.handleAPIDHCPDataSave, "/api/dhcp/data", b)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("[%s] HTTP %d, want 400: %s", tc.name, rec.Code, rec.Body.String())
		}
		var resp map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &resp)
		if saved, _ := resp["saved"].(bool); saved {
			t.Fatalf("[%s] expected saved=false", tc.name)
		}
		if _, hasDHCP := resp["dhcp"]; hasDHCP {
			t.Fatalf("[%s] validation error must not return dhcp payload that overwrites client draft", tc.name)
		}
		errMsg, _ := resp["error"].(string)
		if !strings.Contains(errMsg, tc.errSub) {
			t.Fatalf("[%s] error = %q, want substring %q", tc.name, errMsg, tc.errSub)
		}

		// Confirm previously saved SQLite reservations & extras are untouched.
		savedCfg, err := st.GetLocalDHCPConfig()
		if err != nil {
			t.Fatal(err)
		}
		if len(savedCfg.Reservations) != 1 || savedCfg.Reservations[0].IP != "10.0.0.50" {
			t.Fatalf("[%s] SQLite reservations were corrupted: %#v", tc.name, savedCfg.Reservations)
		}
	}
}

// Verifies OOB DHCP Additional allow MACs & Reservations never vanish even when
// a BMC MAC is later synced/created in server inventory, and purge cleans extras too.
func TestOOBDHCP_AdditionalAllowAndReservationsNeverVanish(t *testing.T) {
	srv, st := newScenarioTestServer(t, "root")

	cfg, extras, err := parseDHCPAPIBody(apiDHCPFormBody{
		Enabled:        true,
		Listen:         "0.0.0.0:67",
		ServerIP:       "192.168.10.2",
		Subnet:         "192.168.10.0/24",
		RangeStart:     "192.168.10.100",
		RangeEnd:       "192.168.10.120",
		LeaseTime:      "1h",
		AllowAll:       false,
		AllowMACsExtra: "7C:C2:55:60:4C:AC\nFA:FB:FC:*",
		DenyMACs:       "FA:FB:FC:FF:*",
		Reservations:   "7C:C2:55:60:4C:AC,192.168.10.50",
	}, false)
	if err != nil {
		t.Fatalf("parseDHCPAPIBody OOB: %v", err)
	}
	if err := st.SaveAgentDHCPConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveAgentDHCPExtras(extras); err != nil {
		t.Fatal(err)
	}

	// Later, OOB sync / import adds a server with that exact BMC MAC.
	if _, err := st.CreateServer(store.Server{
		Name:     "bmc-node-01",
		Endpoint: "https://192.168.10.50",
		Username: "admin",
		Password: "secret",
		Insecure: true,
		MAC:      "7c:c2:55:60:4c:ac",
		Status:   store.StatusBound,
		Source:   store.SourceManual,
	}); err != nil {
		t.Fatal(err)
	}

	pd := pageData{DHCP: cfg}
	srv.fillDHCPFormTexts(&pd)
	if pd.AllowMACsText != "7c:c2:55:60:4c:ac\nfa:fb:fc:*" {
		t.Fatalf("OOB AllowMACsText vanished after server creation: got %q", pd.AllowMACsText)
	}
	if pd.ReservationsText != "7c:c2:55:60:4c:ac,192.168.10.50" {
		t.Fatalf("OOB ReservationsText = %q, want %q", pd.ReservationsText, "7c:c2:55:60:4c:ac,192.168.10.50")
	}

	// Invalid OOB reservation line returns 400 and does NOT overwrite SQLite.
	rec := putJSON(t, srv.handleAPIDHCPOOBSave, "/api/dhcp/oob", apiDHCPFormBody{
		Enabled:      false,
		Reservations: "bad-line-no-comma",
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("bad OOB save HTTP %d, want 400", rec.Code)
	}
	stillSaved, _ := st.GetAgentDHCPConfig()
	if len(stillSaved.Reservations) != 1 || stillSaved.Reservations[0].IP != "192.168.10.50" {
		t.Fatalf("bad OOB save corrupted saved reservations: %#v", stillSaved.Reservations)
	}

	// Purge must clean up form extras alongside DHCP configs.
	if err := st.PurgeInventoryAndDHCP(); err != nil {
		t.Fatal(err)
	}
	if ex, _ := st.GetAgentDHCPExtras(); len(ex.AllowMACs) != 0 || len(ex.Reservations) != 0 {
		t.Fatalf("purge did not clear agent DHCP extras: %#v", ex)
	}
}
