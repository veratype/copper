package web

import (
	"encoding/json"
	"fmt"
	"net"
	"strings"
)

// inventoryNIC is one host (system) NIC MAC from a cached Redfish inventory.
type inventoryNIC struct {
	ServerID   int64
	ServerName string
	MAC        string
	NICName    string
	Hardware   string // manufacturer model · serial
}

// listInventoryHostNICs returns unique host NIC MACs from cached inventory
// snapshots. Requires Probe + Inventory; empty when none have been run.
// MACs are harvested from the whole inventory JSON except the bmc subtree
// (network, pcie, nested adapters, …).
func (s *Server) listInventoryHostNICs() []inventoryNIC {
	servers, err := s.store.ListServers()
	if err != nil {
		return nil
	}
	seen := map[string]struct{}{}
	var out []inventoryNIC
	for _, srv := range servers {
		snap, err := s.store.GetSnapshot(srv.ID, "inventory")
		if err != nil || snap == nil || strings.TrimSpace(snap.Payload) == "" {
			continue
		}
		hw, nics := parseInventoryHostNICs(snap.Payload)
		for _, n := range nics {
			mac, err := normalizeMACInput(n.mac)
			if err != nil || mac == "" || isZeroMAC(mac) {
				continue
			}
			key := strings.ToLower(mac)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			nicName := strings.TrimSpace(n.name)
			if nicName == "" {
				nicName = n.id
			}
			out = append(out, inventoryNIC{
				ServerID:   srv.ID,
				ServerName: srv.Name,
				MAC:        mac,
				NICName:    nicName,
				Hardware:   hw,
			})
		}
	}
	return out
}

type rawInvNIC struct {
	mac  string
	name string
	id   string
}

// parseInventoryHostNICs extracts display hardware and every MAC found anywhere
// in the inventory JSON. Named entries from network[] are preferred for labels;
// additional MACs (pcie.mac_addresses, bmc, nested objects, …) are appended.
func parseInventoryHostNICs(payload string) (hardware string, nics []rawInvNIC) {
	var inv struct {
		System struct {
			Manufacturer string `json:"manufacturer"`
			Model        string `json:"model"`
			SerialNumber string `json:"serial_number"`
		} `json:"system"`
		Network []struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			MACAddress   string `json:"mac_address"`
			PermanentMAC string `json:"permanent_mac"`
		} `json:"network"`
	}
	if err := json.Unmarshal([]byte(payload), &inv); err != nil {
		return "", nil
	}
	parts := []string{}
	if m := strings.TrimSpace(inv.System.Manufacturer); m != "" {
		parts = append(parts, m)
	}
	if m := strings.TrimSpace(inv.System.Model); m != "" {
		parts = append(parts, m)
	}
	hardware = strings.Join(parts, " ")
	if sn := strings.TrimSpace(inv.System.SerialNumber); sn != "" {
		if hardware != "" {
			hardware = fmt.Sprintf("%s · SN %s", hardware, sn)
		} else {
			hardware = "SN " + sn
		}
	}

	bmcMACs := collectBMCMACsFromJSON(payload)
	seen := map[string]struct{}{}
	add := func(raw, name, id string) {
		mac, ok := normalizeHostEthernetMAC(raw)
		if !ok {
			return
		}
		key := strings.ToLower(mac)
		if _, isBMC := bmcMACs[key]; isBMC {
			return
		}
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		nics = append(nics, rawInvNIC{mac: mac, name: name, id: id})
	}

	for _, n := range inv.Network {
		for _, raw := range []string{n.MACAddress, n.PermanentMAC} {
			add(raw, n.Name, n.ID)
		}
	}
	// Generic walk for host NICs wherever vendors stash them (network[],
	// pcie[].mac_addresses, nested adapters, …). BMC / OOB MACs are excluded —
	// those belong to the management plane and must not bind Data DHCP leases.
	for _, mac := range collectHostMACsFromJSON(payload) {
		add(mac, "", "")
	}
	return hardware, nics
}

// normalizeHostEthernetMAC accepts only a 48-bit non-zero, non-broadcast,
// non-multicast IEEE 802 MAC. Rejects 8-byte SAS WWNs / EUI-64, 20-byte
// InfiniBand, broadcast, standard L2 multicast, and all-zero MACs.
func normalizeHostEthernetMAC(raw string) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", false
	}
	hw, err := net.ParseMAC(s)
	if err != nil || len(hw) != 6 {
		return "", false
	}
	allZero, allFF := true, true
	for _, b := range hw {
		if b != 0 {
			allZero = false
		}
		if b != 0xff {
			allFF = false
		}
	}
	if allZero || allFF {
		return "", false
	}
	// Standard L2 multicast prefixes (IPv4 mcast 01:00:5e, STP/LLDP 01:80:c2, IPv6 mcast 33:33).
	if (hw[0] == 0x01 && hw[1] == 0x00 && hw[2] == 0x5e) ||
		(hw[0] == 0x01 && hw[1] == 0x80 && hw[2] == 0xc2) ||
		(hw[0] == 0x33 && hw[1] == 0x33) {
		return "", false
	}
	return strings.ToLower(hw.String()), true
}

// collectBMCMACsFromJSON extracts all 48-bit MACs under the "bmc" subtree so
// defense-in-depth filtering can exclude OOB/BMC MACs even if they leaked into
// network[] or pcie[] in an older inventory snapshot.
func collectBMCMACsFromJSON(payload string) map[string]struct{} {
	out := map[string]struct{}{}
	payload = strings.TrimSpace(payload)
	if payload == "" {
		return out
	}
	var root map[string]any
	if err := json.Unmarshal([]byte(payload), &root); err != nil {
		return out
	}
	var bmcNode any
	for k, v := range root {
		if strings.EqualFold(strings.TrimSpace(k), "bmc") {
			bmcNode = v
			break
		}
	}
	if bmcNode == nil {
		return out
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for _, child := range x {
				walk(child)
			}
		case []any:
			for _, child := range x {
				walk(child)
			}
		case string:
			if mac, ok := normalizeHostEthernetMAC(x); ok {
				out[mac] = struct{}{}
			}
		}
	}
	walk(bmcNode)
	return out
}

// nonHostNICInventoryKeys are top-level inventory subtrees that never contain
// host data-plane NIC MACs (skipping them avoids treating drive WWNs, serials,
// or OOB/BMC addresses as data NICs).
var nonHostNICInventoryKeys = map[string]struct{}{
	"bmc":     {},
	"storage": {},
	"cpu":     {},
	"ram":     {},
	"psu":     {},
	"fans":    {},
	"gpu":     {},
	"system":  {},
	"chassis": {},
	"counts":  {},
}

// collectHostMACsFromJSON walks the host-network portions of the inventory
// document and returns every distinct 48-bit unicast non-zero MAC.
// The "bmc" subtree (and non-network hardware subtrees like storage/cpu/ram)
// are skipped, and any MAC listed under "bmc" is excluded even if duplicated
// elsewhere in the snapshot.
func collectHostMACsFromJSON(payload string) []string {
	payload = strings.TrimSpace(payload)
	if payload == "" {
		return nil
	}
	var root any
	if err := json.Unmarshal([]byte(payload), &root); err != nil {
		return nil
	}
	bmcMACs := collectBMCMACsFromJSON(payload)
	seen := map[string]struct{}{}
	var out []string
	var walk func(v any, topLevel bool)
	walk = func(v any, topLevel bool) {
		switch x := v.(type) {
		case map[string]any:
			for k, child := range x {
				lk := strings.ToLower(strings.TrimSpace(k))
				if lk == "bmc" {
					continue
				}
				if topLevel {
					if _, skip := nonHostNICInventoryKeys[lk]; skip {
						continue
					}
				}
				walk(child, false)
			}
		case []any:
			for _, child := range x {
				walk(child, false)
			}
		case string:
			mac, ok := normalizeHostEthernetMAC(x)
			if !ok {
				return
			}
			if _, isBMC := bmcMACs[mac]; isBMC {
				return
			}
			if _, dup := seen[mac]; dup {
				return
			}
			seen[mac] = struct{}{}
			out = append(out, mac)
		}
	}
	walk(root, true)
	return out
}

// collectMACsFromJSON is kept as an alias for tests / callers that want host MACs.
func collectMACsFromJSON(payload string) []string {
	return collectHostMACsFromJSON(payload)
}

// lookupInventoryNIC finds a host NIC by MAC (case-insensitive).
func lookupInventoryNIC(nics []inventoryNIC, mac string) *inventoryNIC {
	mac, err := normalizeMACInput(mac)
	if err != nil || mac == "" {
		return nil
	}
	key := strings.ToLower(mac)
	for i := range nics {
		if strings.ToLower(nics[i].MAC) == key {
			return &nics[i]
		}
	}
	return nil
}
