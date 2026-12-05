package web

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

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

func (s *Server) importPageData(nb store.NetBoxImportSettings, flash, errMsg string, result *csvImportResult) pageData {
	return pageData{
		Title:            "Import data",
		Authed:           true,
		CSVSample:        csvSample,
		NetBox:           nb,
		NetBoxSources:    netBoxSourceOptions,
		Flash:            flash,
		Error:            errMsg,
		ImportResult:     result,
	}
}

func (s *Server) loadNetBoxSettings() store.NetBoxImportSettings {
	nb, err := s.store.GetNetBoxImportSettings()
	if err != nil {
		return store.DefaultNetBoxImportSettings()
	}
	return nb
}

func (s *Server) handleServerImportGet(w http.ResponseWriter, _ *http.Request) {
	s.render(w, "server_import.html", s.importPageData(s.loadNetBoxSettings(), "", "", nil))
}

func (s *Server) handleServerImportPost(w http.ResponseWriter, r *http.Request) {
	nb := s.loadNetBoxSettings()
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		s.render(w, "server_import.html", s.importPageData(nb, "", "invalid upload: "+err.Error(), nil))
		return
	}
	file, _, err := r.FormFile("csv")
	if err != nil {
		s.render(w, "server_import.html", s.importPageData(nb, "", "choose a CSV file", nil))
		return
	}
	defer file.Close()

	rows, parseRes := parseServersCSV(file)
	if parseRes.ParseErr != "" {
		s.render(w, "server_import.html", s.importPageData(nb, "", parseRes.ParseErr, &parseRes))
		return
	}
	applyRes := s.applyCSVRows(rows)
	applyRes.RowErrs = append(parseRes.RowErrs, applyRes.RowErrs...)

	bind := s.reconcileOOBDHCP()
	flash := fmt.Sprintf("CSV import: %d created, %d updated, %d row error(s).",
		applyRes.Created, applyRes.Updated, len(applyRes.RowErrs))
	if bind.Error == "" {
		flash += fmt.Sprintf(" DHCP bind: %d matched (%d updated).", bind.Bound, bind.Updated)
	} else {
		flash += " DHCP bind skipped: " + bind.Error
	}

	if applyRes.Created+applyRes.Updated == 0 && len(applyRes.RowErrs) > 0 {
		s.render(w, "server_import.html", s.importPageData(nb, "", "no rows imported", &applyRes))
		return
	}
	s.render(w, "server_import.html", s.importPageData(nb, flash, "", &applyRes))
}

func (s *Server) handleNetBoxImportSave(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	nb, err := s.parseNetBoxForm(r, true)
	if err != nil {
		s.render(w, "server_import.html", s.importPageData(s.loadNetBoxSettings(), "", err.Error(), nil))
		return
	}
	if err := s.store.SaveNetBoxImportSettings(nb); err != nil {
		s.render(w, "server_import.html", s.importPageData(nb, "", err.Error(), nil))
		return
	}
	s.render(w, "server_import.html", s.importPageData(nb, "NetBox settings saved.", "", nil))
}

func (s *Server) handleNetBoxImportPost(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	nb, err := s.parseNetBoxForm(r, true)
	if err != nil {
		s.render(w, "server_import.html", s.importPageData(s.loadNetBoxSettings(), "", err.Error(), nil))
		return
	}
	// Persist whatever was submitted so the next visit matches the import attempt.
	_ = s.store.SaveNetBoxImportSettings(nb)

	if strings.TrimSpace(nb.BaseURL) == "" || strings.TrimSpace(nb.Token) == "" {
		s.render(w, "server_import.html", s.importPageData(nb, "", "NetBox URL and API token are required", nil))
		return
	}
	if nb.DefaultBMCUsername == "" || nb.DefaultBMCPassword == "" {
		s.render(w, "server_import.html", s.importPageData(nb, "", "default BMC username and password are required (NetBox has no BMC secrets)", nil))
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()

	rows, fetchErrs, err := s.fetchNetBoxImportRows(ctx, nb)
	if err != nil {
		s.render(w, "server_import.html", s.importPageData(nb, "", err.Error(), nil))
		return
	}
	applyRes := s.applyImportRows(rows, store.SourceNetBox, "imported from NetBox")
	applyRes.RowErrs = append(fetchErrs, applyRes.RowErrs...)

	bind := s.reconcileOOBDHCP()
	flash := fmt.Sprintf("NetBox import: %d created, %d updated, %d row error(s).",
		applyRes.Created, applyRes.Updated, len(applyRes.RowErrs))
	if bind.Error == "" {
		flash += fmt.Sprintf(" DHCP bind: %d matched (%d updated).", bind.Bound, bind.Updated)
	} else {
		flash += " DHCP bind skipped: " + bind.Error
	}

	if applyRes.Created+applyRes.Updated == 0 && len(applyRes.RowErrs) > 0 {
		s.render(w, "server_import.html", s.importPageData(nb, "", "no devices imported", &applyRes))
		return
	}
	if applyRes.Created+applyRes.Updated == 0 && len(rows) == 0 {
		s.render(w, "server_import.html", s.importPageData(nb, "", "NetBox returned no devices for these filters", &applyRes))
		return
	}
	s.render(w, "server_import.html", s.importPageData(nb, flash, "", &applyRes))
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
	prov, err := parseProvisionedForm(row.ProvisionedHostname, row.ProvisionedIPCIDR, row.ProvisionedGW, row.ProvisionedDNS)
	if err != nil {
		return row, err
	}
	row.ProvisionedHostname = prov.Hostname
	row.ProvisionedIPCIDR = prov.IPCIDR
	row.ProvisionedGW = prov.GW
	row.ProvisionedDNS = prov.DNS
	return row, nil
}
