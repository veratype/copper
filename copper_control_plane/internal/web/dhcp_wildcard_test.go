package web

import (
	"net"
	"strings"
	"testing"

	"copper_control_plane/internal/store"
)

func TestDataDHCP_WildcardAllowAndDenyRoundTrip(t *testing.T) {
	srv, st := newScenarioTestServer(t, "root")

	// Inventory server with known host NIC MAC.
	mustCreateServerWithInventory(t, st, "node-01", "172.16.113.10", `{
  "system": {"manufacturer": "Supermicro", "serial_number": "SN-1"},
  "network": [{"id": "1", "name": "ens1f0", "mac_address": "90:5a:08:11:22:33"}]
}`)

	body := apiDHCPFormBody{
		Enabled:        true,
		Listen:         "0.0.0.0:67",
		ServerIP:       "10.10.96.1",
		Subnet:         "10.10.96.0/24",
		RangeStart:     "10.10.96.100",
		RangeEnd:       "10.10.96.200",
		LeaseTime:      "1h",
		AllowAll:       false,
		AllowMACKnown:  []string{"90:5a:08:11:22:33"},
		AllowMACsExtra: "FA:FB:FC:*\n3C-EC-EF-*\naa:bb:cc:dd:ee:01\nfa:fb:fc:*",
		DenyMACs:       "FA:FB:FC:00:*\n11:22:33:44:55:66",
	}

	cfg := dhcpConfigFromAPIBody(body, true)
	if err := st.SaveLocalDHCPConfig(cfg); err != nil {
		t.Fatalf("save local dhcp config: %v", err)
	}

	// Normalize must accept the saved config and enforce wildcard allow/deny rules.
	norm, err := cfg.Normalize()
	if err != nil {
		t.Fatalf("Normalize saved Data DHCP config failed: %v", err)
	}
	mustParse := func(s string) net.HardwareAddr {
		hw, err := net.ParseMAC(s)
		if err != nil {
			t.Fatal(err)
		}
		return hw
	}
	if !norm.MACAllowed(mustParse("fa:fb:fc:12:34:56")) {
		t.Fatal("FA:FB:FC:* wildcard should allow fa:fb:fc:12:34:56")
	}
	if !norm.MACAllowed(mustParse("3c:ec:ef:aa:bb:cc")) {
		t.Fatal("3C-EC-EF-* wildcard should allow 3c:ec:ef:aa:bb:cc")
	}
	if !norm.MACAllowed(mustParse("90:5a:08:11:22:33")) {
		t.Fatal("inventory checkbox MAC should be allowed")
	}
	if norm.MACAllowed(mustParse("fa:fb:fc:00:00:09")) {
		t.Fatal("FA:FB:FC:00:* deny wildcard must override FA:FB:FC:* allow")
	}
	if norm.MACAllowed(mustParse("de:ad:be:ef:00:01")) {
		t.Fatal("unmatched MAC must be rejected when allow_all=false")
	}

	// Re-rendering Data DHCP page data must preserve wildcard rules in AllowMACsText and DenyMACsText
	// while keeping known inventory MAC out of AllowMACsText.
	pd := srv.dataDHCPPageData("")
	for _, want := range []string{"fa:fb:fc:*", "3c:ec:ef:*", "aa:bb:cc:dd:ee:01"} {
		if !strings.Contains(pd.AllowMACsText, want) {
			t.Fatalf("AllowMACsText missing %q; got:\n%s", want, pd.AllowMACsText)
		}
	}
	if strings.Contains(pd.AllowMACsText, "90:5a:08:11:22:33") {
		t.Fatalf("known inventory MAC should stay in checkboxes, not AllowMACsText:\n%s", pd.AllowMACsText)
	}
	// Deduped: fa:fb:fc:* should appear only once.
	if strings.Count(pd.AllowMACsText, "fa:fb:fc:*") != 1 {
		t.Fatalf("expected fa:fb:fc:* deduped, got:\n%s", pd.AllowMACsText)
	}
	if !strings.Contains(pd.DenyMACsText, "fa:fb:fc:00:*") {
		t.Fatalf("DenyMACsText missing wildcard; got:\n%s", pd.DenyMACsText)
	}
}

func TestOOBDHCP_WildcardAllowAndDenyRoundTripAndInvalidSurfaced(t *testing.T) {
	srv, st := newScenarioTestServer(t, "root")

	// Inventory server with a known BMC MAC.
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

	body := apiDHCPFormBody{
		Enabled:        true,
		Listen:         "0.0.0.0:67",
		ServerIP:       "192.168.10.2",
		Subnet:         "192.168.10.0/24",
		RangeStart:     "192.168.10.100",
		RangeEnd:       "192.168.10.120",
		LeaseTime:      "1h",
		AllowAll:       false,
		AllowMACKnown:  []string{"7c:c2:55:60:4c:ac"},
		AllowMACsExtra: "FA:FB:FC:*",
		DenyMACs:       "FA:FB:FC:FF:*",
	}

	cfg := dhcpConfigFromAPIBody(body, false)
	if err := st.SaveAgentDHCPConfig(cfg); err != nil {
		t.Fatalf("save agent dhcp config: %v", err)
	}

	norm, err := cfg.Normalize()
	if err != nil {
		t.Fatalf("Normalize OOB DHCP config failed: %v", err)
	}
	hwOK, _ := net.ParseMAC("fa:fb:fc:10:20:30")
	hwDenied, _ := net.ParseMAC("fa:fb:fc:ff:00:01")
	if !norm.MACAllowed(hwOK) {
		t.Fatal("OOB wildcard FA:FB:FC:* should allow fa:fb:fc:10:20:30")
	}
	if norm.MACAllowed(hwDenied) {
		t.Fatal("OOB deny wildcard FA:FB:FC:FF:* should deny fa:fb:fc:ff:00:01")
	}

	pd := pageData{DHCP: cfg}
	srv.fillDHCPFormTexts(&pd)
	if pd.AllowMACsText != "fa:fb:fc:*" {
		t.Fatalf("OOB AllowMACsText = %q, want %q", pd.AllowMACsText, "fa:fb:fc:*")
	}
	if pd.DenyMACsText != "fa:fb:fc:ff:*" {
		t.Fatalf("OOB DenyMACsText = %q, want %q", pd.DenyMACsText, "fa:fb:fc:ff:*")
	}

	// Invalid wildcard typo must NOT be silently dropped — Normalize must return an error.
	badBody := body
	badBody.AllowMACsExtra = "FA:FB:FC:*\nzz:bb:cc:*"
	badCfg := dhcpConfigFromAPIBody(badBody, false)
	if _, err := badCfg.Normalize(); err == nil {
		t.Fatal("expected invalid wildcard zz:bb:cc:* to produce a Normalize error instead of being silently dropped")
	}
}
