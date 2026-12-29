package netbox

import (
	"fmt"
	"net"
	"regexp"
	"strings"

	"copper_control_plane/internal/store"
)

var mgmtNameRE = regexp.MustCompile(`(?i)\b(idrac|ilo|bmc|ipmi|ipmi\d*|mgmt|management|oob)\b`)

// DeviceContext is one NetBox device plus related interface/IP data for mapping.
type DeviceContext struct {
	Device     Device
	Interfaces []Interface
	IPs        []IPAddress // IPs belonging to this device / its interfaces
}

// ResolvedRow is the Copper import shape after field mapping (before validation).
type ResolvedRow struct {
	NetBoxID            int64
	DeviceName          string
	ChassisID           string
	BMCIP               string
	MAC                 string
	ProvisionedHostname string
	ProvisionedIPCIDR   string
	ProvisionedGW       string
	ProvisionedDNS      string
	ProvisionedNTP      string
	Labels              []string
	Username            string
	Password            string
}

// ResolveDevice applies the field map (+ default BMC creds) to one device context.
func ResolveDevice(ctx DeviceContext, m store.NetBoxFieldMap, bmcUser, bmcPass string) (ResolvedRow, error) {
	row := ResolvedRow{
		NetBoxID:   ctx.Device.ID,
		DeviceName: strings.TrimSpace(ctx.Device.Name),
		Username:   strings.TrimSpace(bmcUser),
		Password:   bmcPass,
	}
	var err error
	if row.ChassisID, err = resolveString(ctx, m.ChassisID); err != nil {
		return row, fmt.Errorf("chassis_id: %w", err)
	}
	if row.BMCIP, err = resolveString(ctx, m.BMCIP); err != nil {
		return row, fmt.Errorf("bmc_ip: %w", err)
	}
	row.BMCIP = stripToIPv4(row.BMCIP)
	if row.MAC, err = resolveString(ctx, m.MAC); err != nil {
		return row, fmt.Errorf("mac_address: %w", err)
	}
	if row.ProvisionedHostname, err = resolveString(ctx, m.ProvisionedHostname); err != nil {
		return row, fmt.Errorf("provisioned_hostname: %w", err)
	}
	if row.ProvisionedIPCIDR, err = resolveString(ctx, m.ProvisionedIPCIDR); err != nil {
		return row, fmt.Errorf("provisioned_ip_cidr: %w", err)
	}
	if row.ProvisionedGW, err = resolveString(ctx, m.ProvisionedGW); err != nil {
		return row, fmt.Errorf("provisioned_gw: %w", err)
	}
	if row.ProvisionedDNS, err = resolveString(ctx, m.ProvisionedDNS); err != nil {
		return row, fmt.Errorf("provisioned_dns: %w", err)
	}
	if row.ProvisionedNTP, err = resolveString(ctx, m.ProvisionedNTP); err != nil {
		return row, fmt.Errorf("provisioned_ntp: %w", err)
	}
	if labels, err := resolveLabels(ctx, m.Labels); err != nil {
		return row, fmt.Errorf("labels: %w", err)
	} else {
		row.Labels = labels
	}
	return row, nil
}

func resolveString(ctx DeviceContext, srcs []store.NetBoxFieldSource) (string, error) {
	for _, src := range srcs {
		v, err := sourceValue(ctx, src)
		if err != nil {
			return "", err
		}
		v = strings.TrimSpace(v)
		if v != "" {
			return v, nil
		}
	}
	return "", nil
}

func resolveLabels(ctx DeviceContext, srcs []store.NetBoxFieldSource) ([]string, error) {
	for _, src := range srcs {
		switch src.Kind {
		case store.NetBoxSrcEmpty, "":
			continue
		case store.NetBoxSrcTags:
			var out []string
			for _, t := range ctx.Device.Tags {
				name := strings.TrimSpace(t.Name)
				if name == "" {
					name = strings.TrimSpace(t.Slug)
				}
				if name != "" {
					out = append(out, name)
				}
			}
			if len(out) > 0 {
				return out, nil
			}
		case store.NetBoxSrcCustomField:
			raw := customFieldRaw(ctx.Device, src.Key)
			if raw == nil {
				continue
			}
			switch x := raw.(type) {
			case string:
				list, err := store.ParseLabelList(x)
				if err != nil {
					return nil, err
				}
				if len(list) > 0 {
					return list, nil
				}
			case []any:
				var out []string
				for _, el := range x {
					s := strings.TrimSpace(fmt.Sprint(el))
					if s != "" && s != "<nil>" {
						out = append(out, s)
					}
				}
				if len(out) > 0 {
					return out, nil
				}
			default:
				s := strings.TrimSpace(fmt.Sprint(raw))
				if s != "" && s != "<nil>" {
					list, err := store.ParseLabelList(s)
					if err != nil {
						return nil, err
					}
					if len(list) > 0 {
						return list, nil
					}
				}
			}
		default:
			v, err := sourceValue(ctx, src)
			if err != nil {
				return nil, err
			}
			if v != "" {
				list, err := store.ParseLabelList(v)
				if err != nil {
					return nil, err
				}
				if len(list) > 0 {
					return list, nil
				}
			}
		}
	}
	return nil, nil
}

func sourceValue(ctx DeviceContext, src store.NetBoxFieldSource) (string, error) {
	d := ctx.Device
	switch src.Kind {
	case store.NetBoxSrcEmpty, "":
		return "", nil
	case store.NetBoxSrcDeviceName:
		return d.Name, nil
	case store.NetBoxSrcDeviceDisplay:
		if d.Display != "" {
			return d.Display, nil
		}
		return d.Name, nil
	case store.NetBoxSrcDeviceAssetTag:
		return nullStr(d.AssetTag), nil
	case store.NetBoxSrcDeviceSerial:
		return d.Serial, nil
	case store.NetBoxSrcOOBIP:
		if d.OOBIP != nil {
			return d.OOBIP.Address, nil
		}
		return "", nil
	case store.NetBoxSrcPrimaryIP4:
		if d.PrimaryIP4 != nil {
			return d.PrimaryIP4.Address, nil
		}
		return "", nil
	case store.NetBoxSrcCustomField:
		if strings.TrimSpace(src.Key) == "" {
			return "", fmt.Errorf("custom_field source needs a field key")
		}
		return customFieldString(d, src.Key), nil
	case store.NetBoxSrcMgmtIP:
		return pickMgmtIP(ctx), nil
	case store.NetBoxSrcMgmtMAC:
		return pickMgmtMAC(ctx), nil
	case store.NetBoxSrcTags:
		var parts []string
		for _, t := range d.Tags {
			name := strings.TrimSpace(t.Name)
			if name == "" {
				name = strings.TrimSpace(t.Slug)
			}
			if name != "" {
				parts = append(parts, name)
			}
		}
		return strings.Join(parts, ";"), nil
	default:
		return "", fmt.Errorf("unknown source kind %q", src.Kind)
	}
}

func nullStr(s string) string {
	if strings.EqualFold(s, "null") {
		return ""
	}
	return s
}

func customFieldRaw(d Device, key string) any {
	if d.CustomFields == nil {
		return nil
	}
	v, ok := d.CustomFields[key]
	if !ok {
		// Case-insensitive fallback.
		lk := strings.ToLower(key)
		for k, val := range d.CustomFields {
			if strings.ToLower(k) == lk {
				return val
			}
		}
		return nil
	}
	return v
}

func customFieldString(d Device, key string) string {
	raw := customFieldRaw(d, key)
	if raw == nil {
		return ""
	}
	switch x := raw.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		// JSON numbers — prefer int-looking values without decimals.
		if x == float64(int64(x)) {
			return fmt.Sprintf("%d", int64(x))
		}
		return fmt.Sprint(x)
	case bool:
		return fmt.Sprint(x)
	case map[string]any:
		// Object custom fields sometimes wrap value.
		for _, k := range []string{"address", "value", "label", "name"} {
			if v, ok := x[k]; ok {
				s := strings.TrimSpace(fmt.Sprint(v))
				if s != "" && s != "<nil>" {
					return s
				}
			}
		}
		return ""
	case []any:
		var parts []string
		for _, el := range x {
			s := strings.TrimSpace(fmt.Sprint(el))
			if s != "" && s != "<nil>" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	default:
		s := strings.TrimSpace(fmt.Sprint(raw))
		if s == "<nil>" {
			return ""
		}
		return s
	}
}

func pickMgmtMAC(ctx DeviceContext) string {
	ifaces := rankMgmtInterfaces(ctx.Interfaces)
	for _, iface := range ifaces {
		if m := iface.ResolvedMAC(); m != "" {
			return m
		}
	}
	return ""
}

func pickMgmtIP(ctx DeviceContext) string {
	// Prefer device.oob_ip when present (already a BMC pointer).
	if ctx.Device.OOBIP != nil && strings.TrimSpace(ctx.Device.OOBIP.Address) != "" {
		return ctx.Device.OOBIP.Address
	}
	ifaces := rankMgmtInterfaces(ctx.Interfaces)
	ifaceIDs := map[int64]bool{}
	for _, iface := range ifaces {
		ifaceIDs[iface.ID] = true
	}
	for _, iface := range ifaces {
		for _, ip := range ctx.IPs {
			if ip.AssignedObjectType == "dcim.interface" && ip.AssignedObjectID == iface.ID {
				if a := strings.TrimSpace(ip.Address); a != "" {
					return a
				}
			}
		}
		_ = iface
	}
	// Any IP on a ranked mgmt interface id (already checked), else first IP on mgmt-looking iface via device list.
	for _, ip := range ctx.IPs {
		if ip.AssignedObjectType == "dcim.interface" && ifaceIDs[ip.AssignedObjectID] {
			if a := strings.TrimSpace(ip.Address); a != "" {
				return a
			}
		}
	}
	return ""
}

func rankMgmtInterfaces(ifaces []Interface) []Interface {
	var mgmtOnly, named, rest []Interface
	for _, iface := range ifaces {
		switch {
		case iface.MgmtOnly:
			mgmtOnly = append(mgmtOnly, iface)
		case mgmtNameRE.MatchString(iface.Name):
			named = append(named, iface)
		default:
			rest = append(rest, iface)
		}
	}
	out := append(mgmtOnly, named...)
	// Do not fall back to arbitrary NICs for BMC — too dangerous.
	_ = rest
	return out
}

// stripToIPv4 returns host IPv4 from "10.0.0.5" or "10.0.0.5/24".
func stripToIPv4(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if ip, _, err := net.ParseCIDR(s); err == nil {
		if v4 := ip.To4(); v4 != nil {
			return v4.String()
		}
		return ""
	}
	if ip := net.ParseIP(s); ip != nil {
		if v4 := ip.To4(); v4 != nil {
			return v4.String()
		}
	}
	return s
}

// IndexByDevice builds per-device interface and IP slices.
func IndexByDevice(devices []Device, ifaces []Interface, ips []IPAddress) map[int64]DeviceContext {
	out := make(map[int64]DeviceContext, len(devices))
	for _, d := range devices {
		out[d.ID] = DeviceContext{Device: d}
	}
	ifaceDevice := map[int64]int64{} // interface id → device id
	for _, iface := range ifaces {
		devID := iface.Device.ID
		ifaceDevice[iface.ID] = devID
		ctx, ok := out[devID]
		if !ok {
			continue
		}
		ctx.Interfaces = append(ctx.Interfaces, iface)
		out[devID] = ctx
	}
	for _, ip := range ips {
		devID := int64(0)
		if ip.Device != nil {
			devID = ip.Device.ID
		}
		if devID == 0 && ip.AssignedObjectType == "dcim.interface" {
			devID = ifaceDevice[ip.AssignedObjectID]
		}
		if devID == 0 {
			continue
		}
		ctx, ok := out[devID]
		if !ok {
			continue
		}
		ctx.IPs = append(ctx.IPs, ip)
		out[devID] = ctx
	}
	return out
}
