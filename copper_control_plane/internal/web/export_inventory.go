package web

import (
	"encoding/json"
	"strings"

	"copper_control_plane/internal/store"
)

// enrichInventoryExportPayload merges the server's provisioned OS network fields
// and admin labels into a copy of the cached Redfish inventory JSON for download.
// Keys match CSV import / Deploy meta: provisioned_hostname, provisioned_ip_cidr,
// provisioned_gw, provisioned_dns, labels. Empty values / empty label lists are
// still written so the export schema is stable.
func enrichInventoryExportPayload(payload string, srv *store.Server) ([]byte, error) {
	var root map[string]any
	trimmed := strings.TrimSpace(payload)
	if trimmed == "" {
		root = map[string]any{}
	} else if err := json.Unmarshal([]byte(trimmed), &root); err != nil {
		return nil, err
	}
	if root == nil {
		root = map[string]any{}
	}
	if srv == nil {
		srv = &store.Server{}
	}
	root["provisioned_hostname"] = srv.ProvisionedHostname
	root["provisioned_ip_cidr"] = srv.ProvisionedIPCIDR
	root["provisioned_gw"] = srv.ProvisionedGW
	root["provisioned_dns"] = srv.ProvisionedDNS
	root["provisioned_ntp"] = srv.ProvisionedNTP
	labels := srv.Labels
	if labels == nil {
		labels = []string{}
	}
	root["labels"] = labels
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, err
	}
	out = append(out, '\n')
	return out, nil
}
