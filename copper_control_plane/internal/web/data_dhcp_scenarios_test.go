package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"copper_control_plane/internal/activity"
	"copper_control_plane/internal/jobs"
	"copper_control_plane/internal/storage"
	"copper_control_plane/internal/store"

	"copper_dhcp"
)

// newScenarioTestServer creates a real SQLite-backed Server with a jobs.Registry
// and configured live-OS SSH credentials for realistic end-to-end Data DHCP tests.
func newScenarioTestServer(t *testing.T, sshUser string) (*Server, *store.Store) {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "cp.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if err := st.SaveLiveOSSSH(store.LiveOSSSH{
		Username: sshUser,
		Password: "live-secret",
		Port:     22,
	}); err != nil {
		t.Fatalf("save live os ssh: %v", err)
	}

	act := activity.New(0)
	reg := jobs.New(st, act)
	srv := &Server{
		store:    st,
		localAct: act,
		jobs:     reg,
	}
	return srv, st
}

// withLiveClaimHooks temporarily swaps SSH/NIC/sleep/clock hooks and restores
// them automatically on test cleanup.
func withLiveClaimHooks(
	t *testing.T,
	runSSH func(context.Context, string, storage.Creds, string) (string, error),
	listNICs func(context.Context, storage.Host) ([]storage.NICInfo, error),
	sleepFn func(context.Context, time.Duration) error,
	nowFn func() time.Time,
) {
	t.Helper()
	origSSH := liveClaimRunSSH
	origNICs := liveClaimListNICs
	origSleep := liveClaimSleep
	origNow := liveClaimNow
	origInit := liveOSClaimInitialDelay
	origPoll := liveOSClaimPollInterval
	origMax := liveOSClaimMaxWait
	origRetry := liveOSClaimResolveRetry

	if runSSH != nil {
		liveClaimRunSSH = runSSH
	}
	if listNICs != nil {
		liveClaimListNICs = listNICs
	}
	if sleepFn != nil {
		liveClaimSleep = sleepFn
	}
	if nowFn != nil {
		liveClaimNow = nowFn
	}
	t.Cleanup(func() {
		liveClaimRunSSH = origSSH
		liveClaimListNICs = origNICs
		liveClaimSleep = origSleep
		liveClaimNow = origNow
		liveOSClaimInitialDelay = origInit
		liveOSClaimPollInterval = origPoll
		liveOSClaimMaxWait = origMax
		liveOSClaimResolveRetry = origRetry
	})
}

func mustCreateServerWithInventory(t *testing.T, st *store.Store, name, bmcIP, invJSON string) *store.Server {
	t.Helper()
	id, err := st.CreateServer(store.Server{
		Name:     name,
		Endpoint: "https://" + bmcIP,
		Username: "admin",
		Password: "secret",
		Insecure: true,
		Status:   store.StatusBound,
		Source:   store.SourceManual,
	})
	if err != nil {
		t.Fatalf("create server %s: %v", name, err)
	}
	if invJSON != "" {
		if err := st.SaveSnapshot(id, "inventory", invJSON); err != nil {
			t.Fatalf("save inventory %s: %v", name, err)
		}
	}
	srv, err := st.GetServer(id)
	if err != nil || srv == nil {
		t.Fatalf("get server %s: %v", name, err)
	}
	return srv
}

func mustSetDataLeases(t *testing.T, st *store.Store, leases ...copper_dhcp.Lease) {
	t.Helper()
	if err := st.ReplaceDataDHCPLeases(leases); err != nil {
		t.Fatalf("replace data dhcp leases: %v", err)
	}
}

// Scenario 1: Real-world non-root SSH live OS resolving an orphan add-in NIC lease.
// Verifies:
//  1. readLiveOSDMI uses sudo -n for non-root SSH and surfaces a clear error if sudo is missing.
//  2. With passwordless sudo, Resolve matches the right server via DMI, ignores USB/BMC/virtual NICs
//     and SAS WWNs in storage[], persists inventory + lease binding, and surfaces the real NIC name
//     ("ens3f0") in Data DHCP lease enrichment instead of hardcoding "manual".
func TestScenario_NonRootSSH_OrphanLeaseResolve_SudoAndNICFiltering(t *testing.T) {
	srv, st := newScenarioTestServer(t, "ubuntu")
	liveOSClaimResolveRetry = time.Millisecond

	hpeInv := `{
  "system": {"manufacturer": "HPE", "model": "ProLiant DL380 Gen10", "serial_number": "CZ210901AB", "uuid": "38393638-3435-4e43-3731-31303235464d"},
  "chassis": [{"id": "1", "serial_number": "CZ210901AB"}],
  "storage": [{"id": "Disk.Bay.0", "serial_number": "50:00:c5:00:a1:b2:c3:d4"}],
  "network": [{"id": "1", "name": "Embedded LOM 1", "mac_address": "ec:eb:b8:11:22:01", "source": "system_ethernet"}],
  "bmc": [{"id": "1", "mac_addresses": ["b4:7a:f1:60:71:86"]}],
  "counts": {"network": 1}
}`
	smInv := `{
  "system": {"manufacturer": "Supermicro", "model": "SYS-221H-TNR", "serial_number": "E497867X4901901", "uuid": "1b734000-432a-11ef-8000-7cc255604cac"},
  "chassis": [{"id": "1", "serial_number": "CLA26FN29BH1101", "board_serial": "UM246S004707"}],
  "storage": [{"id": "NVMe0", "serial_number": "50:00:c5:00:de:ad:be:ef"}],
  "network": [{"id": "1", "name": "Onboard1", "mac_address": "90:5a:08:11:b6:fe", "source": "system_ethernet"}],
  "bmc": [{"id": "1", "mac_addresses": ["7c:c2:55:60:4c:ac", "be:3a:f2:b6:05:9f"]}],
  "counts": {"network": 1}
}`
	hpe := mustCreateServerWithInventory(t, st, "hpe-node-01", "172.16.113.201", hpeInv)
	sm := mustCreateServerWithInventory(t, st, "sm-node-02", "172.16.113.211", smInv)

	// Verify SAS WWNs in storage[] and BMC MACs are NEVER harvested as host NICs.
	if macs := collectHostMACsFromJSON(hpeInv); len(macs) != 1 || macs[0] != "ec:eb:b8:11:22:01" {
		t.Fatalf("hpe host MACs polluted: %#v", macs)
	}
	if macs := collectHostMACsFromJSON(smInv); len(macs) != 1 || macs[0] != "90:5a:08:11:b6:fe" {
		t.Fatalf("supermicro host MACs polluted: %#v", macs)
	}

	// Supermicro boots live OS and gets an orphan Data DHCP lease on an add-in ConnectX-6 NIC
	// that Redfish did not expose.
	mustSetDataLeases(t, st, copper_dhcp.Lease{
		MAC:       "98:03:9b:aa:bb:01",
		IP:        net.ParseIP("10.10.96.105"),
		ExpiresAt: time.Now().Add(time.Hour),
	})

	liveNICs := []storage.NICInfo{
		{Name: "ens3f0", MAC: "98:03:9b:aa:bb:01", Addresses: []string{"10.10.96.105/24"}, State: "up", Type: "ether", Bus: "pci", Driver: "mlx5_core"},
		{Name: "ens3f1", MAC: "98:03:9b:aa:bb:02", State: "down", Type: "ether", Bus: "pci", Driver: "mlx5_core"},
		{Name: "usb0", MAC: "be:3a:f2:b6:05:9f", State: "up", Type: "ether", Bus: "usb", Driver: "cdc_ether"}, // Supermicro BMC link
		{Name: "docker0", MAC: "02:42:ac:11:00:01", State: "down", Type: "ether", Virtual: true},              // virtual bridge
		{Name: "ib0", MAC: "80:00:02:08:fe:80:00:00:00:00:00:00:00:02:c9:03:00:01:02:03", Type: "other"},     // InfiniBand
	}

	// --- Sub-case 1A: non-root SSH user WITHOUT passwordless sudo ---
	sudoEnabled := false
	dmiAttempts := 0
	withLiveClaimHooks(t,
		func(_ context.Context, ip string, creds storage.Creds, cmd string) (string, error) {
			if ip != "10.10.96.105" {
				return "", fmt.Errorf("unexpected ip %s", ip)
			}
			if strings.Contains(cmd, "echo copper-ok") {
				return "copper-ok\n", nil
			}
			if strings.Contains(cmd, "/sys/class/dmi/id/") {
				dmiAttempts++
				if !strings.Contains(cmd, "sudo -n") {
					t.Errorf("readLiveOSDMI command must elevate with sudo -n for non-root users; got: %s", cmd)
				}
				if creds.Username != "root" && !sudoEnabled {
					return "COPPER_DMI_NEED_SUDO\n", errors.New("exit status 13")
				}
				// Realistic Supermicro output: only board_serial & chassis_serial returned
				return "\n\nCLA26FN29BH1101\nUM246S004707\n", nil
			}
			return "", fmt.Errorf("unexpected ssh command: %s", cmd)
		},
		func(_ context.Context, h storage.Host) ([]storage.NICInfo, error) {
			return liveNICs, nil
		},
		func(_ context.Context, _ time.Duration) error { return nil },
		time.Now,
	)

	_, err := srv.claimNICsFromLeaseIP(context.Background(), "10.10.96.105", "98:03:9b:aa:bb:01", nil)
	if err == nil {
		t.Fatal("expected Resolve to fail when non-root SSH lacks passwordless sudo and MACs are unknown")
	}
	if !strings.Contains(err.Error(), "passwordless sudo") {
		t.Fatalf("expected error to explain missing sudo for 0400 DMI files, got: %v", err)
	}
	if dmiAttempts < liveOSClaimSSHTries {
		t.Fatalf("expected Resolve to retry failed DMI reads (%d tries), got %d", liveOSClaimSSHTries, dmiAttempts)
	}

	// --- Sub-case 1B: enable passwordless sudo on the live OS ---
	sudoEnabled = true
	res, err := srv.claimNICsFromLeaseIP(context.Background(), "10.10.96.105", "98:03:9b:aa:bb:01", nil)
	if err != nil {
		t.Fatalf("Resolve with sudo failed: %v", err)
	}
	if res.ServerID != sm.ID || res.ServerName != sm.Name {
		t.Fatalf("matched wrong server: got %+v, want %s (#%d)", res, sm.Name, sm.ID)
	}
	// Only ens3f0 + ens3f1 should have been added (NOT usb0, docker0, or ib0).
	if res.Added != 2 {
		t.Fatalf("added=%d, want 2 (ens3f0 + ens3f1 only)", res.Added)
	}

	// Confirm filtered inventory MACs on Supermicro.
	snap, err := st.GetSnapshot(sm.ID, "inventory")
	if err != nil || snap == nil {
		t.Fatalf("load updated inventory: %v", err)
	}
	smMACs := inventoryMACSet(snap.Payload)
	for _, want := range []string{"90:5a:08:11:b6:fe", "98:03:9b:aa:bb:01", "98:03:9b:aa:bb:02"} {
		if _, ok := smMACs[want]; !ok {
			t.Fatalf("missing expected MAC %s in %#v", want, smMACs)
		}
	}
	for _, forbidden := range []string{"be:3a:f2:b6:05:9f", "02:42:ac:11:00:01"} {
		if _, ok := smMACs[forbidden]; ok {
			t.Fatalf("forbidden BMC/virtual MAC %s leaked into inventory: %#v", forbidden, smMACs)
		}
	}

	// dataIPForServer must now resolve sm-node-02 to 10.10.96.105, and hpe-node-01 must NOT get an IP.
	gotIP, gotMAC, err := srv.dataIPForServer(sm)
	if err != nil || gotIP != "10.10.96.105" || gotMAC != "98:03:9b:aa:bb:01" {
		t.Fatalf("dataIPForServer(sm) = (%q, %q, %v), want (10.10.96.105, 98:03:9b:aa:bb:01, nil)", gotIP, gotMAC, err)
	}
	if ip, _, err := srv.dataIPForServer(hpe); err == nil {
		t.Fatalf("hpe-node-01 should have no data IP, got %q", ip)
	}

	// Lease enrichment should show the real discovered NIC name ("ens3f0"), not hardcoded "manual".
	pd := pageData{Leases: []leaseRow{{MAC: "98:03:9b:aa:bb:01", IP: "10.10.96.105"}}}
	srv.enrichDataLeasesWith(srv.listInventoryHostNICs(), &pd)
	if pd.Leases[0].ServerID != sm.ID || pd.Leases[0].NIC != "ens3f0" {
		t.Fatalf("enriched lease = %+v, want server_id=%d nic=ens3f0", pd.Leases[0], sm.ID)
	}
}

// Scenario 2: Two identical baremetals with OEM placeholder serials ("0123456789",
// "To Be Filled By OEM"), a shared USB-to-BMC MAC ("02:00:00:be:ef:01"), and SMBIOS
// mixed-endian vs RFC 4122 big-endian UUID byte-order difference.
// Verifies neither placeholder FRUs nor shared USB virtual NIC MACs cause cross-matching
// or false ambiguity, and SMBIOS byte-swapped UUIDs match the right baremetal.
func TestScenario_IdenticalVendors_PlaceholderDMI_SharedUSBNIC_SMBIOSUUIDEndianness(t *testing.T) {
	srv, st := newScenarioTestServer(t, "root")
	liveOSClaimResolveRetry = time.Millisecond

	// Both servers ship with unprogrammed chassis serial "0123456789" and "To Be Filled By OEM".
	// Redfish reports RFC 4122 big-endian UUID; Linux DMI reports SMBIOS 2.6+ mixed-endian UUID.
	s1Inv := `{
  "system": {"manufacturer": "Supermicro", "serial_number": "To Be Filled By OEM", "uuid": "00112233-4455-6677-8899-aabbccddeeff"},
  "chassis": [{"id": "1", "serial_number": "0123456789", "board_serial": "BOARD-AAA-001"}],
  "network": [],
  "counts": {"network": 0}
}`
	s2Inv := `{
  "system": {"manufacturer": "Supermicro", "serial_number": "0000000000", "uuid": "10203040-5060-7080-90a0-b0c0d0e0f001"},
  "chassis": [{"id": "1", "serial_number": "0123456789", "board_serial": "00000000"}],
  "network": [],
  "counts": {"network": 0}
}`
	node1 := mustCreateServerWithInventory(t, st, "rack1-sm-01", "172.16.113.101", s1Inv)
	node2 := mustCreateServerWithInventory(t, st, "rack1-sm-02", "172.16.113.102", s2Inv)

	mustSetDataLeases(t, st,
		copper_dhcp.Lease{MAC: "40:a6:b7:01:01:01", IP: net.ParseIP("10.10.96.101"), ExpiresAt: time.Now().Add(time.Hour)},
		copper_dhcp.Lease{MAC: "40:a6:b7:02:02:02", IP: net.ParseIP("10.10.96.102"), ExpiresAt: time.Now().Add(time.Hour)},
	)

	// Shared BMC-to-host USB MAC & virtual bridge MAC present on BOTH machines.
	sharedUSB := storage.NICInfo{Name: "usb0", MAC: "02:00:00:be:ef:01", Type: "ether", Bus: "usb", Driver: "rndis_host"}
	sharedBr := storage.NICInfo{Name: "virbr0", MAC: "52:54:00:aa:bb:cc", Type: "ether", Virtual: true}

	withLiveClaimHooks(t,
		func(_ context.Context, ip string, _ storage.Creds, cmd string) (string, error) {
			if strings.Contains(cmd, "echo copper-ok") {
				return "copper-ok\n", nil
			}
			switch ip {
			case "10.10.96.101":
				// Node 1 returns placeholder chassis_serial "0123456789" + real board_serial.
				return "To Be Filled By OEM\n00000000-0000-0000-0000-000000000000\n0123456789\nBOARD-AAA-001\n", nil
			case "10.10.96.102":
				// Node 2 has ONLY SMBIOS byte-swapped product_uuid (groups 1-3 reversed):
				// 10203040-5060-7080-90a0-b0c0d0e0f001 ↔ 40302010-6050-8070-90a0-b0c0d0e0f001
				return "0000000000\n40302010-6050-8070-90a0-b0c0d0e0f001\n0123456789\nDefault String\n", nil
			default:
				return "", fmt.Errorf("unknown ip %s", ip)
			}
		},
		func(_ context.Context, h storage.Host) ([]storage.NICInfo, error) {
			switch h.IP {
			case "10.10.96.101":
				return []storage.NICInfo{
					{Name: "ens1f0", MAC: "40:a6:b7:01:01:01", Addresses: []string{"10.10.96.101/24"}, Type: "ether", Bus: "pci", Driver: "ice"},
					sharedUSB, sharedBr,
				}, nil
			case "10.10.96.102":
				return []storage.NICInfo{
					{Name: "ens1f0", MAC: "40:a6:b7:02:02:02", Addresses: []string{"10.10.96.102/24"}, Type: "ether", Bus: "pci", Driver: "ice"},
					sharedUSB, sharedBr,
				}, nil
			default:
				return nil, fmt.Errorf("unknown ip %s", h.IP)
			}
		},
		func(_ context.Context, _ time.Duration) error { return nil },
		time.Now,
	)

	r1, err := srv.claimNICsFromLeaseIP(context.Background(), "10.10.96.101", "40:a6:b7:01:01:01", nil)
	if err != nil {
		t.Fatalf("resolve node1: %v", err)
	}
	if r1.ServerID != node1.ID {
		t.Fatalf("lease .101 matched server %d, want node1 (%d)", r1.ServerID, node1.ID)
	}

	r2, err := srv.claimNICsFromLeaseIP(context.Background(), "10.10.96.102", "40:a6:b7:02:02:02", nil)
	if err != nil {
		t.Fatalf("resolve node2 via SMBIOS-swapped UUID: %v", err)
	}
	if r2.ServerID != node2.ID {
		t.Fatalf("lease .102 matched server %d, want node2 (%d)", r2.ServerID, node2.ID)
	}

	// Verify neither node absorbed the shared USB/bridge MACs.
	for _, n := range []*store.Server{node1, node2} {
		snap, _ := st.GetSnapshot(n.ID, "inventory")
		macs := inventoryMACSet(snap.Payload)
		if _, bad := macs["02:00:00:be:ef:01"]; bad {
			t.Fatalf("%s absorbed shared usb0 MAC", n.Name)
		}
		if _, bad := macs["52:54:00:aa:bb:cc"]; bad {
			t.Fatalf("%s absorbed shared virbr0 MAC", n.Name)
		}
	}
}

// Scenario 3: Realistic baremetal mount + reboot timeline (~3 minutes of POST + ISO boot):
//  - At t=20s (after initial delay), node-b's pre-reboot IP still responds with uptime=86400s → MUST NOT claim stale pre-reboot OS.
//  - Another server's orphan lease (.101) responds with node-a's DMI → skipped after 1 probe.
//  - Between t=35s and t=130s, node-b is POSTing with no new lease → MUST keep polling (not give up at 40s!).
//  - At t=130s, node-b gets orphan lease .150, but sshd refuses until t=165s.
//  - At t=165s, sshd is up (uptime=10s) but DMI hits a transient timeout → MUST NOT blacklist .150.
//  - At t=180s, DMI succeeds → node-b claims .150, merges NIC, and saves DataLeaseBinding.
func TestScenario_MountWaitAndClaim_SlowBaremetalReboot_PreRebootGuard_TransientDMIError(t *testing.T) {
	srv, st := newScenarioTestServer(t, "ubuntu")

	nodeAInv := `{
  "system": {"manufacturer": "HPE", "serial_number": "SN-NODE-A"},
  "network": [],
  "counts": {"network": 0}
}`
	nodeBInv := `{
  "system": {"manufacturer": "HPE", "serial_number": "SN-NODE-B"},
  "network": [{"id": "1", "name": "eno1", "mac_address": "ec:eb:b8:00:00:0b"}],
  "counts": {"network": 1}
}`
	_ = mustCreateServerWithInventory(t, st, "node-a", "172.16.113.10", nodeAInv)
	nodeB := mustCreateServerWithInventory(t, st, "node-b", "172.16.113.11", nodeBInv)

	// Virtual clock starting at t=0.
	baseTime := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	now := baseTime
	elapsed := func() time.Duration { return now.Sub(baseTime) }

	// Initial leases at t=0: node-a has orphan .101; node-b still has its old pre-reboot lease .102.
	mustSetDataLeases(t, st,
		copper_dhcp.Lease{MAC: "40:a6:b7:aa:aa:01", IP: net.ParseIP("10.10.96.101"), ExpiresAt: baseTime.Add(time.Hour)},
		copper_dhcp.Lease{MAC: "ec:eb:b8:00:00:0b", IP: net.ParseIP("10.10.96.102"), ExpiresAt: baseTime.Add(time.Hour)},
	)

	nodeAProbes := 0
	dmiTimedOutOnce := false
	preRebootSkipped := false

	withLiveClaimHooks(t,
		func(_ context.Context, ip string, _ storage.Creds, cmd string) (string, error) {
			el := elapsed()
			if strings.Contains(cmd, "echo copper-ok") {
				switch ip {
				case "10.10.96.101":
					nodeAProbes++
					return "copper-ok\n120\n", nil
				case "10.10.96.102":
					// Pre-reboot OS still alive for first 30s with huge uptime (24h).
					if el < 30*time.Second {
						preRebootSkipped = true
						return "copper-ok\n86400\n", nil
					}
					return "", errors.New("connection refused")
				case "10.10.96.150":
					// Lease appeared at 130s, sshd comes up at 165s.
					if el < 165*time.Second {
						return "", errors.New("connection refused")
					}
					return "copper-ok\n12\n", nil
				}
			}
			if strings.Contains(cmd, "/sys/class/dmi/id/") {
				switch ip {
				case "10.10.96.101":
					return "SN-NODE-A\n\n\n\n", nil
				case "10.10.96.150":
					if !dmiTimedOutOnce {
						dmiTimedOutOnce = true
						return "", context.DeadlineExceeded
					}
					return "SN-NODE-B\n\n\n\n", nil
				}
			}
			return "", fmt.Errorf("unexpected ssh %s: %s", ip, cmd)
		},
		func(_ context.Context, h storage.Host) ([]storage.NICInfo, error) {
			switch h.IP {
			case "10.10.96.101":
				return []storage.NICInfo{{Name: "ens1f0", MAC: "40:a6:b7:aa:aa:01", Type: "ether", Bus: "pci"}}, nil
			case "10.10.96.102":
				t.Errorf("should not list NICs on pre-reboot stale OS %s (uptime 86400s)", h.IP)
				return nil, errors.New("stale pre-reboot")
			case "10.10.96.150":
				return []storage.NICInfo{
					{Name: "ens2f0", MAC: "40:a6:b7:99:88:77", Addresses: []string{"10.10.96.150/24"}, Type: "ether", Bus: "pci"},
				}, nil
			}
			return nil, fmt.Errorf("unexpected nic list %s", h.IP)
		},
		func(_ context.Context, d time.Duration) error {
			now = now.Add(d)
			// At t=40s old lease drops; at t=130s newly booted node-b gets orphan lease .150.
			el := elapsed()
			switch {
			case el >= 130*time.Second:
				mustSetDataLeases(t, st,
					copper_dhcp.Lease{MAC: "40:a6:b7:aa:aa:01", IP: net.ParseIP("10.10.96.101"), ExpiresAt: baseTime.Add(time.Hour)},
					copper_dhcp.Lease{MAC: "40:a6:b7:99:88:77", IP: net.ParseIP("10.10.96.150"), ExpiresAt: baseTime.Add(time.Hour)},
				)
			case el >= 35*time.Second:
				mustSetDataLeases(t, st,
					copper_dhcp.Lease{MAC: "40:a6:b7:aa:aa:01", IP: net.ParseIP("10.10.96.101"), ExpiresAt: baseTime.Add(time.Hour)},
				)
			}
			return nil
		},
		func() time.Time { return now },
	)

	// Production-like timing values (runs instantaneously thanks to virtual clock!).
	liveOSClaimInitialDelay = 20 * time.Second
	liveOSClaimPollInterval = 15 * time.Second
	liveOSClaimMaxWait = 5 * time.Minute

	added, err := srv.waitAndClaimLiveOSNICs(context.Background(), nodeB, nil)
	if err != nil {
		t.Fatalf("waitAndClaimLiveOSNICs failed: %v (elapsed=%s)", err, elapsed())
	}
	if added != 1 {
		t.Fatalf("added=%d, want 1", added)
	}
	if !preRebootSkipped {
		t.Fatal("expected pre-reboot lease .102 to be probed and skipped due to high uptime")
	}
	if !dmiTimedOutOnce {
		t.Fatal("expected transient DMI timeout on .150 to be hit and retried")
	}
	if nodeAProbes != 1 {
		t.Fatalf("node-a lease .101 was probed %d times, want 1 (should be skipped after mismatch)", nodeAProbes)
	}
	if elapsed() < 165*time.Second {
		t.Fatalf("finished too early at %s — likely matched stale pre-reboot OS", elapsed())
	}

	// Verify both inventory snapshot AND data_lease_bindings were updated.
	gotIP, gotMAC, err := srv.dataIPForServer(nodeB)
	if err != nil || gotIP != "10.10.96.150" || gotMAC != "40:a6:b7:99:88:77" {
		t.Fatalf("dataIPForServer(nodeB) = (%q, %q, %v), want (10.10.96.150, 40:a6:b7:99:88:77, nil)", gotIP, gotMAC, err)
	}
	bindings, err := st.GetDataLeaseBindings()
	if err != nil {
		t.Fatal(err)
	}
	if b, ok := bindings["40:a6:b7:99:88:77"]; !ok || b.ServerID != nodeB.ID {
		t.Fatalf("expected persisted DataLeaseBinding for nodeB, got %#v", bindings)
	}
}

// Scenario 4: Lease IP rotation, dual-NIC same baremetal, and concurrent Resolve wave.
// Verifies:
//  - When a server's old lease expires and it gets a new IP, claimExcludeIDs prunes the stale entry.
//  - When a server has TWO active leases on two NICs simultaneously, resolving the 2nd NIC matches
//    the same server (not rejected by claimTakenByIP).
//  - Concurrent Resolve calls for different servers (and a wave race) are race-free and never
//    assign two different baremetals to the same server ID.
func TestScenario_LeaseRotation_DualNICSameHost_AndConcurrentResolve(t *testing.T) {
	srv, st := newScenarioTestServer(t, "root")
	liveOSClaimResolveRetry = time.Millisecond

	s1 := mustCreateServerWithInventory(t, st, "dual-nic-01", "172.16.113.51", `{
  "system": {"manufacturer": "Dell", "serial_number": "DELL-TAG-01"},
  "network": [],
  "counts": {"network": 0}
}`)
	s2 := mustCreateServerWithInventory(t, st, "dual-nic-02", "172.16.113.52", `{
  "system": {"manufacturer": "Dell", "serial_number": "DELL-TAG-02"},
  "network": [],
  "counts": {"network": 0}
}`)

	// Step A: s1 gets lease .101 and is resolved.
	mustSetDataLeases(t, st,
		copper_dhcp.Lease{MAC: "a0:36:9f:01:01:01", IP: net.ParseIP("10.10.96.101"), ExpiresAt: time.Now().Add(time.Hour)},
	)
	withLiveClaimHooks(t,
		func(_ context.Context, ip string, _ storage.Creds, cmd string) (string, error) {
			if strings.Contains(cmd, "echo copper-ok") {
				return "copper-ok\n", nil
			}
			switch ip {
			case "10.10.96.101", "10.10.96.199", "10.10.96.200":
				return "DELL-TAG-01\n\n\n\n", nil
			case "10.10.96.201":
				return "DELL-TAG-02\n\n\n\n", nil
			}
			return "", fmt.Errorf("unexpected ip %s", ip)
		},
		func(_ context.Context, h storage.Host) ([]storage.NICInfo, error) {
			switch h.IP {
			case "10.10.96.101":
				return []storage.NICInfo{
					{Name: "eno1", MAC: "a0:36:9f:01:01:01", Addresses: []string{"10.10.96.101/24"}, Type: "ether", Bus: "pci"},
				}, nil
			case "10.10.96.199", "10.10.96.200":
				// s1 now has TWO active data NICs at .199 and .200 (.101 expired!).
				return []storage.NICInfo{
					{Name: "eno1", MAC: "a0:36:9f:01:01:02", Addresses: []string{"10.10.96.199/24"}, Type: "ether", Bus: "pci"},
					{Name: "eno2", MAC: "a0:36:9f:01:01:03", Addresses: []string{"10.10.96.200/24"}, Type: "ether", Bus: "pci"},
				}, nil
			case "10.10.96.201":
				return []storage.NICInfo{
					{Name: "eno1", MAC: "a0:36:9f:02:02:01", Addresses: []string{"10.10.96.201/24"}, Type: "ether", Bus: "pci"},
				}, nil
			}
			return nil, fmt.Errorf("unexpected ip %s", h.IP)
		},
		func(_ context.Context, _ time.Duration) error { return nil },
		time.Now,
	)

	rA, err := srv.claimNICsFromLeaseIP(context.Background(), "10.10.96.101", "a0:36:9f:01:01:01", nil)
	if err != nil || rA.ServerID != s1.ID {
		t.Fatalf("initial resolve .101 failed: res=%+v err=%v", rA, err)
	}

	// Step B: Lease .101 expires/disappears; s1 now has .199 and .200 (dual NIC), and s2 has .201.
	mustSetDataLeases(t, st,
		copper_dhcp.Lease{MAC: "a0:36:9f:01:01:02", IP: net.ParseIP("10.10.96.199"), ExpiresAt: time.Now().Add(time.Hour)},
		copper_dhcp.Lease{MAC: "a0:36:9f:01:01:03", IP: net.ParseIP("10.10.96.200"), ExpiresAt: time.Now().Add(time.Hour)},
		copper_dhcp.Lease{MAC: "a0:36:9f:02:02:01", IP: net.ParseIP("10.10.96.201"), ExpiresAt: time.Now().Add(time.Hour)},
	)

	// Resolve .199 must succeed (expired .101 pruned from claimTakenByIP).
	rB, err := srv.claimNICsFromLeaseIP(context.Background(), "10.10.96.199", "a0:36:9f:01:01:02", nil)
	if err != nil || rB.ServerID != s1.ID {
		t.Fatalf("resolve after lease rotation .199 failed: res=%+v err=%v", rB, err)
	}

	// Step C: Resolve 2nd NIC (.200) on the SAME host s1 AND concurrently resolve s2 (.201).
	var wg sync.WaitGroup
	var rC1, rC2 claimNICsResult
	var errC1, errC2 error
	wg.Add(2)
	go func() {
		defer wg.Done()
		rC1, errC1 = srv.claimNICsFromLeaseIP(context.Background(), "10.10.96.200", "a0:36:9f:01:01:03", nil)
	}()
	go func() {
		defer wg.Done()
		rC2, errC2 = srv.claimNICsFromLeaseIP(context.Background(), "10.10.96.201", "a0:36:9f:02:02:01", nil)
	}()
	wg.Wait()

	if errC1 != nil || rC1.ServerID != s1.ID {
		t.Fatalf("2nd NIC resolve .200 failed: res=%+v err=%v", rC1, errC1)
	}
	if errC2 != nil || rC2.ServerID != s2.ID {
		t.Fatalf("concurrent resolve s2 .201 failed: res=%+v err=%v", rC2, errC2)
	}
}

// Scenario 5: Re-running Redfish Inventory preserves claimed live_os/manual NICs,
// Unassign strips PCIe-harvested MACs too, and dataIPForServer / dataIPsByServerID
// never suffer cross-server split-brain when a MAC is bound to another server.
func TestScenario_InventoryRefreshPreservesClaimedNICs_AndUnassignPCIeAndBindingIsolation(t *testing.T) {
	srv, st := newScenarioTestServer(t, "root")

	s1 := mustCreateServerWithInventory(t, st, "srv-01", "172.16.113.61", `{
  "system": {"manufacturer": "Supermicro", "serial_number": "SN-61"},
  "network": [
    {"id": "1", "name": "onboard1", "mac_address": "90:5a:08:61:00:01", "source": "system_ethernet"},
    {"id": "ens3f0", "name": "ens3f0", "mac_address": "98:03:9b:61:00:02", "source": "live_os"}
  ],
  "pcie": [
    {"id": "PCIe1", "name": "AOC-NIC", "mac_addresses": ["40:a6:b7:61:00:03"]}
  ],
  "bmc": [{"id": "1", "mac_addresses": ["7c:c2:55:61:00:ff"]}],
  "counts": {"network": 2, "pcie": 1}
}`)
	s2 := mustCreateServerWithInventory(t, st, "srv-02", "172.16.113.62", `{
  "system": {"manufacturer": "Supermicro", "serial_number": "SN-62"},
  "network": [
    {"id": "1", "name": "onboard1", "mac_address": "90:5a:08:62:00:01", "source": "system_ethernet"}
  ],
  "counts": {"network": 1}
}`)

	// 5A: Fresh Redfish Inventory arrives WITHOUT the add-in live_os NIC (and with a BMC MAC).
	// preserveClaimedNICsIntoInventory must carry forward ens3f0 (live_os) without dropping it.
	freshRedfish := `{
  "system": {"manufacturer": "Supermicro", "serial_number": "SN-61"},
  "network": [
    {"id": "1", "name": "onboard1", "mac_address": "90:5a:08:61:00:01", "source": "system_ethernet"}
  ],
  "pcie": [
    {"id": "PCIe1", "name": "AOC-NIC", "mac_addresses": ["40:a6:b7:61:00:03"]}
  ],
  "bmc": [{"id": "1", "mac_addresses": ["7c:c2:55:61:00:ff"]}],
  "counts": {"network": 1, "pcie": 1}
}`
	prevSnap, _ := st.GetSnapshot(s1.ID, "inventory")
	merged := preserveClaimedNICsIntoInventory(prevSnap.Payload, freshRedfish)
	if err := st.SaveSnapshot(s1.ID, "inventory", merged); err != nil {
		t.Fatal(err)
	}
	macsAfterRefresh := inventoryMACSet(merged)
	if _, ok := macsAfterRefresh["98:03:9b:61:00:02"]; !ok {
		t.Fatalf("live_os NIC was wiped by Redfish inventory refresh: %s", merged)
	}

	// 5B: Lease is on the PCIe-harvested MAC 40:a6:b7:61:00:03.
	// Admin clicks Unassign via HTTP API -> must remove from pcie[].mac_addresses too!
	mustSetDataLeases(t, st, copper_dhcp.Lease{
		MAC:       "40:a6:b7:61:00:03",
		IP:        net.ParseIP("10.10.96.161"),
		ExpiresAt: time.Now().Add(time.Hour),
	})
	if ip, _, err := srv.dataIPForServer(s1); err != nil || ip != "10.10.96.161" {
		t.Fatalf("before unassign: dataIPForServer(s1) = (%q, %v), want 10.10.96.161", ip, err)
	}

	body, _ := json.Marshal(leaseUnassignBody{MAC: "40:a6:b7:61:00:03", IP: "10.10.96.161", ServerID: s1.ID})
	req := httptest.NewRequest(http.MethodPost, "/api/dhcp/data/unassign-lease", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.handleAPIUnassignLease(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("unassign HTTP %d: %s", rec.Code, rec.Body.String())
	}

	// After unassign, s1 must no longer own 40:a6:b7:61:00:03 (even though it came from pcie[]).
	if ip, _, err := srv.dataIPForServer(s1); err == nil {
		t.Fatalf("after unassign of PCIe MAC, s1 still resolved to %q!", ip)
	}

	// 5C: Cross-server binding isolation:
	// Suppose s1's inventory has 90:5a:08:61:00:01, AND an admin explicitly binds that MAC
	// to s2 in data_lease_bindings (e.g. swapped cable/chassis). Neither dataIPForServer(s1)
	// nor dataIPsByServerID() may hand s2's bound lease IP to s1.
	mustSetDataLeases(t, st, copper_dhcp.Lease{
		MAC:       "90:5a:08:61:00:01",
		IP:        net.ParseIP("10.10.96.162"),
		ExpiresAt: time.Now().Add(time.Hour),
	})
	if err := st.UpsertDataLeaseBinding("90:5a:08:61:00:01", store.DataLeaseBinding{
		ServerID:   s2.ID,
		ServerName: s2.Name,
		IP:         "10.10.96.162",
	}); err != nil {
		t.Fatal(err)
	}

	if ip, _, err := srv.dataIPForServer(s2); err != nil || ip != "10.10.96.162" {
		t.Fatalf("dataIPForServer(s2) = (%q, %v), want 10.10.96.162", ip, err)
	}
	if ip, _, err := srv.dataIPForServer(s1); err == nil {
		t.Fatalf("split-brain: s1 resolved to %q which is explicitly bound to s2!", ip)
	}
	byID := srv.dataIPsByServerID()
	if byID[s2.ID] != "10.10.96.162" {
		t.Fatalf("dataIPsByServerID[s2] = %q, want 10.10.96.162", byID[s2.ID])
	}
	if ip, exists := byID[s1.ID]; exists {
		t.Fatalf("split-brain in dataIPsByServerID: s1 got %q which is bound to s2", ip)
	}
}
