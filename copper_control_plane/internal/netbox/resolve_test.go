package netbox

import (
	"testing"

	"copper_control_plane/internal/store"
)

func TestResolveDeviceCustomFieldHostIP(t *testing.T) {
	ctx := DeviceContext{
		Device: Device{
			ID:   1,
			Name: "node-01",
			CustomFields: map[string]any{
				"host_cidr": "10.0.0.20/24",
				"bmc_ip":    "192.168.10.20",
			},
			Tags: []Tag{{Name: "prod"}, {Name: "gpu"}},
		},
		Interfaces: []Interface{{
			ID: 10, Name: "idrac", MgmtOnly: true, MACAddress: "aa:bb:cc:dd:ee:01",
			Device: struct {
				ID int64 `json:"id"`
			}{ID: 1},
		}},
		IPs: []IPAddress{{
			Address:            "192.168.10.20/24",
			AssignedObjectType: "dcim.interface",
			AssignedObjectID:   10,
		}},
	}
	m := store.DefaultNetBoxFieldMap()
	m.ProvisionedIPCIDR = []store.NetBoxFieldSource{
		{Kind: store.NetBoxSrcCustomField, Key: "host_cidr"},
		{Kind: store.NetBoxSrcPrimaryIP4},
	}
	m.BMCIP = []store.NetBoxFieldSource{
		{Kind: store.NetBoxSrcCustomField, Key: "bmc_ip"},
		{Kind: store.NetBoxSrcOOBIP},
	}

	row, err := ResolveDevice(ctx, m, "root", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if row.ChassisID != "node-01" {
		t.Fatalf("chassis %q", row.ChassisID)
	}
	if row.BMCIP != "192.168.10.20" {
		t.Fatalf("bmc_ip %q", row.BMCIP)
	}
	if row.MAC != "aa:bb:cc:dd:ee:01" {
		t.Fatalf("mac %q", row.MAC)
	}
	if row.ProvisionedIPCIDR != "10.0.0.20/24" {
		t.Fatalf("cidr %q", row.ProvisionedIPCIDR)
	}
	if row.Username != "root" || row.Password != "secret" {
		t.Fatalf("creds %q/%q", row.Username, row.Password)
	}
	if len(row.Labels) != 2 {
		t.Fatalf("labels %v", row.Labels)
	}
}

func TestResolveDeviceFallbackOOB(t *testing.T) {
	ctx := DeviceContext{
		Device: Device{
			ID:   2,
			Name: "node-02",
			OOBIP: &IPBrief{Address: "10.9.9.2/24"},
		},
	}
	m := store.DefaultNetBoxFieldMap()
	row, err := ResolveDevice(ctx, m, "admin", "pw")
	if err != nil {
		t.Fatal(err)
	}
	if row.BMCIP != "10.9.9.2" {
		t.Fatalf("bmc_ip %q", row.BMCIP)
	}
}

func TestStripToIPv4(t *testing.T) {
	if got := stripToIPv4("10.0.0.5/24"); got != "10.0.0.5" {
		t.Fatalf("got %q", got)
	}
	if got := stripToIPv4("10.0.0.5"); got != "10.0.0.5" {
		t.Fatalf("got %q", got)
	}
}
