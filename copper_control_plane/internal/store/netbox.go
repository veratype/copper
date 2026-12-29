package store

import (
	"encoding/json"
	"fmt"
	"strings"
)

const settingNetBoxImport = "netbox_import"

// NetBox source kinds for field mapping. Values are stable (stored in settings JSON).
const (
	NetBoxSrcEmpty          = "empty"
	NetBoxSrcDeviceName     = "device_name"
	NetBoxSrcDeviceDisplay  = "device_display"
	NetBoxSrcDeviceAssetTag = "device_asset_tag"
	NetBoxSrcDeviceSerial   = "device_serial"
	NetBoxSrcOOBIP          = "oob_ip"
	NetBoxSrcPrimaryIP4     = "primary_ip4"
	NetBoxSrcCustomField    = "custom_field"
	NetBoxSrcMgmtIP         = "mgmt_ip"
	NetBoxSrcMgmtMAC        = "mgmt_mac"
	NetBoxSrcTags           = "tags"
)

// NetBoxFieldSource is one candidate when resolving a Copper field from NetBox.
type NetBoxFieldSource struct {
	Kind string `json:"kind"`          // see NetBoxSrc*
	Key  string `json:"key,omitempty"` // custom field name when Kind=custom_field
}

// NetBoxFieldMap maps Copper import columns to ordered NetBox sources (first hit wins).
type NetBoxFieldMap struct {
	ChassisID           []NetBoxFieldSource `json:"chassis_id"`
	BMCIP               []NetBoxFieldSource `json:"bmc_ip"`
	MAC                 []NetBoxFieldSource `json:"mac_address"`
	ProvisionedHostname []NetBoxFieldSource `json:"provisioned_hostname"`
	ProvisionedIPCIDR   []NetBoxFieldSource `json:"provisioned_ip_cidr"`
	ProvisionedGW       []NetBoxFieldSource `json:"provisioned_gw"`
	ProvisionedDNS      []NetBoxFieldSource `json:"provisioned_dns"`
	ProvisionedNTP      []NetBoxFieldSource `json:"provisioned_ntp"`
	Labels              []NetBoxFieldSource `json:"labels"`
}

// NetBoxImportSettings is connection + defaults + mapping for Import data → NetBox.
type NetBoxImportSettings struct {
	BaseURL            string         `json:"base_url"`
	Token              string         `json:"token"`
	Insecure           bool           `json:"insecure"`
	DefaultBMCUsername string         `json:"default_bmc_username"`
	DefaultBMCPassword string         `json:"default_bmc_password"`
	FilterSite         string         `json:"filter_site"`  // site slug or name
	FilterTag          string         `json:"filter_tag"`   // tag slug
	FilterRole         string         `json:"filter_role"`  // device role slug
	FilterStatus       string         `json:"filter_status"` // default active
	FieldMap           NetBoxFieldMap `json:"field_map"`
}

func DefaultNetBoxFieldMap() NetBoxFieldMap {
	return NetBoxFieldMap{
		ChassisID: []NetBoxFieldSource{
			{Kind: NetBoxSrcDeviceName},
			{Kind: NetBoxSrcDeviceAssetTag},
			{Kind: NetBoxSrcDeviceSerial},
		},
		BMCIP: []NetBoxFieldSource{
			{Kind: NetBoxSrcOOBIP},
			{Kind: NetBoxSrcMgmtIP},
		},
		MAC: []NetBoxFieldSource{
			{Kind: NetBoxSrcMgmtMAC},
		},
		ProvisionedHostname: []NetBoxFieldSource{
			{Kind: NetBoxSrcDeviceName},
		},
		ProvisionedIPCIDR: []NetBoxFieldSource{
			{Kind: NetBoxSrcPrimaryIP4},
		},
		ProvisionedGW:  []NetBoxFieldSource{{Kind: NetBoxSrcEmpty}},
		ProvisionedDNS: []NetBoxFieldSource{{Kind: NetBoxSrcEmpty}},
		ProvisionedNTP: []NetBoxFieldSource{{Kind: NetBoxSrcEmpty}},
		Labels: []NetBoxFieldSource{
			{Kind: NetBoxSrcTags},
		},
	}
}

func DefaultNetBoxImportSettings() NetBoxImportSettings {
	return NetBoxImportSettings{
		FilterStatus: "active",
		FieldMap:     DefaultNetBoxFieldMap(),
	}
}

func (c NetBoxImportSettings) Normalize() NetBoxImportSettings {
	out := c
	out.BaseURL = strings.TrimRight(strings.TrimSpace(out.BaseURL), "/")
	out.Token = strings.TrimSpace(out.Token)
	out.DefaultBMCUsername = strings.TrimSpace(out.DefaultBMCUsername)
	out.FilterSite = strings.TrimSpace(out.FilterSite)
	out.FilterTag = strings.TrimSpace(out.FilterTag)
	out.FilterRole = strings.TrimSpace(out.FilterRole)
	out.FilterStatus = strings.TrimSpace(out.FilterStatus)
	if out.FilterStatus == "" {
		out.FilterStatus = "active"
	}
	out.FieldMap = normalizeFieldMap(out.FieldMap)
	return out
}

func normalizeFieldMap(m NetBoxFieldMap) NetBoxFieldMap {
	def := DefaultNetBoxFieldMap()
	out := m
	out.ChassisID = normalizeSources(out.ChassisID, def.ChassisID)
	out.BMCIP = normalizeSources(out.BMCIP, def.BMCIP)
	out.MAC = normalizeSources(out.MAC, def.MAC)
	out.ProvisionedHostname = normalizeSources(out.ProvisionedHostname, def.ProvisionedHostname)
	out.ProvisionedIPCIDR = normalizeSources(out.ProvisionedIPCIDR, def.ProvisionedIPCIDR)
	out.ProvisionedGW = normalizeSources(out.ProvisionedGW, def.ProvisionedGW)
	out.ProvisionedDNS = normalizeSources(out.ProvisionedDNS, def.ProvisionedDNS)
	out.ProvisionedNTP = normalizeSources(out.ProvisionedNTP, def.ProvisionedNTP)
	out.Labels = normalizeSources(out.Labels, def.Labels)
	return out
}

func normalizeSources(in, fallback []NetBoxFieldSource) []NetBoxFieldSource {
	var out []NetBoxFieldSource
	for _, s := range in {
		s.Kind = strings.TrimSpace(s.Kind)
		s.Key = strings.TrimSpace(s.Key)
		if s.Kind == "" {
			continue
		}
		out = append(out, s)
	}
	if len(out) == 0 {
		return append([]NetBoxFieldSource(nil), fallback...)
	}
	return out
}

// PrimarySource returns the first mapping entry (for form display).
func PrimarySource(srcs []NetBoxFieldSource) NetBoxFieldSource {
	if len(srcs) == 0 {
		return NetBoxFieldSource{Kind: NetBoxSrcEmpty}
	}
	return srcs[0]
}

// FallbackSource returns the second mapping entry if present.
func FallbackSource(srcs []NetBoxFieldSource) NetBoxFieldSource {
	if len(srcs) < 2 {
		return NetBoxFieldSource{Kind: NetBoxSrcEmpty}
	}
	return srcs[1]
}

// SetPrimaryFallback builds a 1–2 entry source list from form fields.
func SetPrimaryFallback(primaryKind, primaryKey, fallbackKind, fallbackKey string) []NetBoxFieldSource {
	var out []NetBoxFieldSource
	pk := strings.TrimSpace(primaryKind)
	if pk == "" {
		pk = NetBoxSrcEmpty
	}
	out = append(out, NetBoxFieldSource{Kind: pk, Key: strings.TrimSpace(primaryKey)})
	fk := strings.TrimSpace(fallbackKind)
	if fk != "" && fk != NetBoxSrcEmpty {
		out = append(out, NetBoxFieldSource{Kind: fk, Key: strings.TrimSpace(fallbackKey)})
	}
	return out
}

func (s *Store) GetNetBoxImportSettings() (NetBoxImportSettings, error) {
	raw, err := s.GetSetting(settingNetBoxImport)
	if err != nil {
		return DefaultNetBoxImportSettings(), err
	}
	if raw == "" {
		return DefaultNetBoxImportSettings(), nil
	}
	var c NetBoxImportSettings
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return DefaultNetBoxImportSettings(), fmt.Errorf("parse netbox import settings: %w", err)
	}
	return c.Normalize(), nil
}

func (s *Store) SaveNetBoxImportSettings(c NetBoxImportSettings) error {
	c = c.Normalize()
	raw, err := json.Marshal(c)
	if err != nil {
		return err
	}
	return s.SetSetting(settingNetBoxImport, string(raw))
}
