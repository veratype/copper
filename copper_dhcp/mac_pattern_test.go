package copper_dhcp

import (
	"net"
	"path/filepath"
	"testing"
)

func mustMAC(t *testing.T, s string) net.HardwareAddr {
	t.Helper()
	hw, err := net.ParseMAC(s)
	if err != nil {
		t.Fatalf("parse mac %q: %v", s, err)
	}
	return hw
}

func TestMACPatternMatchAndCanonicalize(t *testing.T) {
	tests := []struct {
		rule    string
		canon   string
		matches []string
		rejects []string
	}{
		{
			rule:    "FA:FB:FC:*",
			canon:   "fa:fb:fc:*",
			matches: []string{"fa:fb:fc:00:00:00", "fa:fb:fc:12:34:56", "fa:fb:fc:ff:ff:ff"},
			rejects: []string{"fa:fb:fd:00:00:00", "00:fa:fb:fc:00:01"},
		},
		{
			rule:    "FA-FB-FC-*",
			canon:   "fa:fb:fc:*",
			matches: []string{"fa:fb:fc:aa:bb:cc"},
			rejects: []string{"fa:fb:00:aa:bb:cc"},
		},
		{
			rule:    "FA:FB:FC:*:*:*",
			canon:   "fa:fb:fc:*:*:*",
			matches: []string{"fa:fb:fc:01:02:03"},
			rejects: []string{"fa:fb:00:01:02:03"},
		},
		{
			rule:    "FA:*",
			canon:   "fa:*",
			matches: []string{"fa:00:00:00:00:01", "fa:ff:ee:dd:cc:bb"},
			rejects: []string{"fb:00:00:00:00:01"},
		},
		{
			rule:    "fa:fb:fc:dd:ee:*",
			canon:   "fa:fb:fc:dd:ee:*",
			matches: []string{"fa:fb:fc:dd:ee:00", "fa:fb:fc:dd:ee:ff"},
			rejects: []string{"fa:fb:fc:dd:ef:00"},
		},
		{
			rule:    "FA:FB:FC:1*",
			canon:   "fa:fb:fc:1*",
			matches: []string{"fa:fb:fc:10:00:00", "fa:fb:fc:1f:aa:bb"},
			rejects: []string{"fa:fb:fc:20:00:00", "fa:fb:fc:01:00:00"},
		},
		{
			rule:    "fa:fb:*:01",
			canon:   "fa:fb:*:01",
			matches: []string{"fa:fb:cc:dd:ee:01", "fa:fb:00:00:00:01"},
			rejects: []string{"fa:fb:cc:dd:ee:02", "fa:fc:cc:dd:ee:01"},
		},
		{
			rule:    "*:dd:ee:01",
			canon:   "*:dd:ee:01",
			matches: []string{"aa:bb:cc:dd:ee:01", "00:11:22:dd:ee:01"},
			rejects: []string{"aa:bb:cc:dd:ee:02"},
		},
		{
			rule:    "FA:FB:FC:??:??:01",
			canon:   "fa:fb:fc:??:??:01",
			matches: []string{"fa:fb:fc:12:34:01", "fa:fb:fc:aa:bb:01"},
			rejects: []string{"fa:fb:fc:12:34:02", "fa:fb:fd:12:34:01"},
		},
	}

	for _, tc := range tests {
		canon, isWild, err := NormalizeMACRule(tc.rule)
		if err != nil {
			t.Fatalf("NormalizeMACRule(%q) unexpected err: %v", tc.rule, err)
		}
		if !isWild {
			t.Fatalf("NormalizeMACRule(%q) isWild=false, want true", tc.rule)
		}
		if canon != tc.canon {
			t.Fatalf("NormalizeMACRule(%q) canon=%q, want %q", tc.rule, canon, tc.canon)
		}
		for _, m := range tc.matches {
			if !MatchMACPattern(tc.rule, mustMAC(t, m)) {
				t.Errorf("rule %q should match %s", tc.rule, m)
			}
		}
		for _, m := range tc.rejects {
			if MatchMACPattern(tc.rule, mustMAC(t, m)) {
				t.Errorf("rule %q should NOT match %s", tc.rule, m)
			}
		}
	}
}

func TestMACPatternInvalidRejected(t *testing.T) {
	bad := []string{
		"",
		"*",
		"*:*:*:*:*:*",
		"??:??:??:??:??:??",
		"zz:bb:cc:*",
		"fa::*",
		":fa:fb:*",
		"fa:fb:c:*",
		"fafb:*",
		"fa:fb:fc:dd:ee:ff:00:*",
		"fa:fb:??",
		"fa:1*:cc:dd",
		"not-a-mac",
	}
	for _, s := range bad {
		if _, _, err := NormalizeMACRule(s); err == nil {
			t.Errorf("NormalizeMACRule(%q) should have failed", s)
		}
	}
}

func TestConfigWildcardAllowAndDenyPrecedence(t *testing.T) {
	// Allow only vendor OUI FA:FB:FC:* (with AllowAll=false and no exact MACs),
	// but deny the sub-range FA:FB:FC:00:* and a specific MAC.
	cfg := Config{
		Enabled:    true,
		ServerIP:   "10.10.96.1",
		SubnetCIDR: "10.10.96.0/24",
		RangeStart: "10.10.96.100",
		RangeEnd:   "10.10.96.120",
		AllowAll:   false,
		AllowMACs:  []string{"FA:FB:FC:*", "3C-EC-EF-*"},
		DenyMACs:   []string{"FA:FB:FC:00:*", "3c:ec:ef:99:88:77"},
	}

	n, err := cfg.Normalize()
	if err != nil {
		t.Fatalf("Normalize with wildcard-only allow_macs failed: %v", err)
	}

	// Matching allow wildcards
	for _, m := range []string{"fa:fb:fc:12:34:56", "fa:fb:fc:01:00:01", "3c:ec:ef:11:22:33"} {
		if !n.MACAllowed(mustMAC(t, m)) {
			t.Errorf("expected %s to be allowed", m)
		}
	}
	// Denied by wildcard or exact deny (overrides allow wildcard)
	for _, m := range []string{"fa:fb:fc:00:00:01", "fa:fb:fc:00:ff:ff", "3c:ec:ef:99:88:77"} {
		if n.MACAllowed(mustMAC(t, m)) {
			t.Errorf("expected %s to be denied", m)
		}
	}
	// Unlisted vendor OUI denied because AllowAll=false
	if n.MACAllowed(mustMAC(t, "aa:bb:cc:dd:ee:01")) {
		t.Error("unlisted MAC should be denied when AllowAll=false")
	}

	// Verify pool allocation actually works for wildcard-allowed MAC.
	st := NewStore(n)
	ip, err := st.Allocate(mustMAC(t, "fa:fb:fc:12:34:56"), nil)
	if err != nil || !ip.Equal(net.ParseIP("10.10.96.100")) {
		t.Fatalf("Allocate for wildcard MAC = (%v, %v), want 10.10.96.100", ip, err)
	}

	// Verify Deny wildcard also overrides AllowAll=true and Reservations.
	cfg2 := Config{
		Enabled:    true,
		ServerIP:   "10.10.96.1",
		SubnetCIDR: "10.10.96.0/24",
		RangeStart: "10.10.96.100",
		RangeEnd:   "10.10.96.120",
		AllowAll:   true,
		DenyMACs:   []string{"FA:FB:FC:*"},
		Reservations: []Reservation{
			{MAC: "fa:fb:fc:00:00:05", IP: "10.10.96.50"},
		},
	}
	n2, err := cfg2.Normalize()
	if err != nil {
		t.Fatalf("Normalize cfg2: %v", err)
	}
	if n2.MACAllowed(mustMAC(t, "fa:fb:fc:00:00:05")) {
		t.Error("deny wildcard must override AllowAll and reservation")
	}
	if !n2.MACAllowed(mustMAC(t, "98:03:9b:11:22:33")) {
		t.Error("non-denied MAC should be allowed when AllowAll=true")
	}

	// Verify config file persistence preserves wildcard rules.
	cfgFile := filepath.Join(t.TempDir(), "dhcp.json")
	if err := SaveConfigFile(cfgFile, cfg); err != nil {
		t.Fatalf("SaveConfigFile: %v", err)
	}
	loaded, ok, err := LoadConfigFile(cfgFile)
	if err != nil || !ok {
		t.Fatalf("LoadConfigFile: ok=%v err=%v", ok, err)
	}
	nLoaded, err := loaded.Normalize()
	if err != nil {
		t.Fatalf("Normalize loaded config: %v", err)
	}
	if !nLoaded.MACAllowed(mustMAC(t, "fa:fb:fc:aa:bb:cc")) || nLoaded.MACAllowed(mustMAC(t, "fa:fb:fc:00:11:22")) {
		t.Fatal("loaded wildcard config did not preserve allow/deny behavior")
	}
}
