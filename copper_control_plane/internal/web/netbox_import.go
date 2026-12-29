package web

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"

	"copper_control_plane/internal/netbox"
	"copper_control_plane/internal/store"
)

// netBoxSourceOptions powers the field-mapping <select> elements.
var netBoxSourceOptions = []struct {
	Value string
	Label string
}{
	{store.NetBoxSrcEmpty, "(empty)"},
	{store.NetBoxSrcDeviceName, "Device name"},
	{store.NetBoxSrcDeviceDisplay, "Device display"},
	{store.NetBoxSrcDeviceAssetTag, "Asset tag"},
	{store.NetBoxSrcDeviceSerial, "Serial"},
	{store.NetBoxSrcOOBIP, "OOB IP (device.oob_ip)"},
	{store.NetBoxSrcPrimaryIP4, "Primary IPv4"},
	{store.NetBoxSrcMgmtIP, "BMC/mgmt interface IP"},
	{store.NetBoxSrcMgmtMAC, "BMC/mgmt interface MAC"},
	{store.NetBoxSrcCustomField, "Custom field…"},
	{store.NetBoxSrcTags, "Tags → labels"},
}

func (s *Server) loadNetBoxSettings() store.NetBoxImportSettings {
	nb, err := s.store.GetNetBoxImportSettings()
	if err != nil {
		return store.DefaultNetBoxImportSettings()
	}
	return nb
}

func (s *Server) parseNetBoxForm(r *http.Request, keepBlankPassword bool) (store.NetBoxImportSettings, error) {
	prev := s.loadNetBoxSettings()
	nb := store.NetBoxImportSettings{
		BaseURL:            r.FormValue("nb_base_url"),
		Token:              r.FormValue("nb_token"),
		Insecure:           r.FormValue("nb_insecure") == "on" || r.FormValue("nb_insecure") == "1" || r.FormValue("nb_insecure") == "true",
		DefaultBMCUsername: r.FormValue("nb_bmc_username"),
		DefaultBMCPassword: r.FormValue("nb_bmc_password"),
		FilterSite:         r.FormValue("nb_filter_site"),
		FilterTag:          r.FormValue("nb_filter_tag"),
		FilterRole:         r.FormValue("nb_filter_role"),
		FilterStatus:       r.FormValue("nb_filter_status"),
		FieldMap: store.NetBoxFieldMap{
			ChassisID: store.SetPrimaryFallback(
				r.FormValue("map_chassis_primary"), r.FormValue("map_chassis_primary_key"),
				r.FormValue("map_chassis_fallback"), r.FormValue("map_chassis_fallback_key"),
			),
			BMCIP: store.SetPrimaryFallback(
				r.FormValue("map_bmc_ip_primary"), r.FormValue("map_bmc_ip_primary_key"),
				r.FormValue("map_bmc_ip_fallback"), r.FormValue("map_bmc_ip_fallback_key"),
			),
			MAC: store.SetPrimaryFallback(
				r.FormValue("map_mac_primary"), r.FormValue("map_mac_primary_key"),
				r.FormValue("map_mac_fallback"), r.FormValue("map_mac_fallback_key"),
			),
			ProvisionedHostname: store.SetPrimaryFallback(
				r.FormValue("map_prov_host_primary"), r.FormValue("map_prov_host_primary_key"),
				r.FormValue("map_prov_host_fallback"), r.FormValue("map_prov_host_fallback_key"),
			),
			ProvisionedIPCIDR: store.SetPrimaryFallback(
				r.FormValue("map_prov_ip_primary"), r.FormValue("map_prov_ip_primary_key"),
				r.FormValue("map_prov_ip_fallback"), r.FormValue("map_prov_ip_fallback_key"),
			),
			ProvisionedGW: store.SetPrimaryFallback(
				r.FormValue("map_prov_gw_primary"), r.FormValue("map_prov_gw_primary_key"),
				r.FormValue("map_prov_gw_fallback"), r.FormValue("map_prov_gw_fallback_key"),
			),
			ProvisionedDNS: store.SetPrimaryFallback(
				r.FormValue("map_prov_dns_primary"), r.FormValue("map_prov_dns_primary_key"),
				r.FormValue("map_prov_dns_fallback"), r.FormValue("map_prov_dns_fallback_key"),
			),
			ProvisionedNTP: store.SetPrimaryFallback(
				r.FormValue("map_prov_ntp_primary"), r.FormValue("map_prov_ntp_primary_key"),
				r.FormValue("map_prov_ntp_fallback"), r.FormValue("map_prov_ntp_fallback_key"),
			),
			Labels: store.SetPrimaryFallback(
				r.FormValue("map_labels_primary"), r.FormValue("map_labels_primary_key"),
				r.FormValue("map_labels_fallback"), r.FormValue("map_labels_fallback_key"),
			),
		},
	}
	if keepBlankPassword && strings.TrimSpace(nb.DefaultBMCPassword) == "" {
		nb.DefaultBMCPassword = prev.DefaultBMCPassword
	}
	if keepBlankPassword && strings.TrimSpace(nb.Token) == "" {
		nb.Token = prev.Token
	}
	return nb.Normalize(), nil
}

func (s *Server) fetchNetBoxImportRows(ctx context.Context, nb store.NetBoxImportSettings) ([]csvImportRow, []csvRowError, error) {
	client := netbox.NewClient(nb.BaseURL, nb.Token, nb.Insecure)
	devices, err := client.ListDevices(ctx, netbox.DeviceFilter{
		Site: nb.FilterSite, Tag: nb.FilterTag, Role: nb.FilterRole, Status: nb.FilterStatus,
	})
	if err != nil {
		return nil, nil, err
	}
	ids := make([]int64, 0, len(devices))
	for _, d := range devices {
		ids = append(ids, d.ID)
	}
	ifaces, err := client.ListInterfaces(ctx, ids)
	if err != nil {
		return nil, nil, fmt.Errorf("list interfaces: %w", err)
	}
	ips, err := client.ListIPAddresses(ctx, ids)
	if err != nil {
		return nil, nil, fmt.Errorf("list IP addresses: %w", err)
	}
	indexed := netbox.IndexByDevice(devices, ifaces, ips)

	var rows []csvImportRow
	var rowErrs []csvRowError
	line := 0
	for _, d := range devices {
		line++
		resolved, err := netbox.ResolveDevice(indexed[d.ID], nb.FieldMap, nb.DefaultBMCUsername, nb.DefaultBMCPassword)
		if err != nil {
			rowErrs = append(rowErrs, csvRowError{Line: line, Err: fmt.Sprintf("device %s: %v", d.Name, err)})
			continue
		}
		row, err := netBoxResolvedToImportRow(line, resolved)
		if err != nil {
			rowErrs = append(rowErrs, csvRowError{Line: line, Err: fmt.Sprintf("device %s: %v", d.Name, err)})
			continue
		}
		rows = append(rows, row)
	}
	return rows, rowErrs, nil
}

func netBoxResolvedToImportRow(line int, r netbox.ResolvedRow) (csvImportRow, error) {
	row := csvImportRow{
		Line:                line,
		ChassisID:           strings.TrimSpace(r.ChassisID),
		BMCIP:               strings.TrimSpace(r.BMCIP),
		MAC:                 strings.TrimSpace(r.MAC),
		Username:            strings.TrimSpace(r.Username),
		Password:            r.Password,
		ProvisionedHostname: strings.TrimSpace(r.ProvisionedHostname),
		ProvisionedIPCIDR:   strings.TrimSpace(r.ProvisionedIPCIDR),
		ProvisionedGW:       strings.TrimSpace(r.ProvisionedGW),
		ProvisionedDNS:      strings.TrimSpace(r.ProvisionedDNS),
		ProvisionedNTP:      strings.TrimSpace(r.ProvisionedNTP),
		Labels:              r.Labels,
	}
	if row.Username == "" || row.Password == "" {
		return row, fmt.Errorf("need default BMC username/password")
	}
	idCount := 0
	if row.ChassisID != "" {
		idCount++
	}
	if row.BMCIP != "" {
		idCount++
	}
	if row.MAC != "" {
		idCount++
	}
	if idCount < 1 {
		return row, fmt.Errorf("need at least one of chassis_id / bmc_ip / mac_address after mapping")
	}
	if row.BMCIP != "" {
		ip := net.ParseIP(row.BMCIP)
		if ip == nil || ip.To4() == nil {
			return row, fmt.Errorf("invalid bmc_ip %q (need IPv4)", row.BMCIP)
		}
		row.BMCIP = ip.To4().String()
	}
	if row.MAC != "" {
		hw, err := net.ParseMAC(row.MAC)
		if err != nil {
			return row, fmt.Errorf("invalid mac_address %q", row.MAC)
		}
		row.MAC = hw.String()
	}
	prov, err := parseProvisionedForm(row.ProvisionedHostname, row.ProvisionedIPCIDR, row.ProvisionedGW, row.ProvisionedDNS, row.ProvisionedNTP)
	if err != nil {
		return row, err
	}
	row.ProvisionedHostname = prov.Hostname
	row.ProvisionedIPCIDR = prov.IPCIDR
	row.ProvisionedGW = prov.GW
	row.ProvisionedDNS = prov.DNS
	row.ProvisionedNTP = prov.NTP
	return row, nil
}
