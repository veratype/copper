package redfishx

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/stmcginnis/gofish/schemas"
)

var (
	errBIOSAttributesEmpty  = errors.New("BIOS attributes empty")
	errBootModeAttrNotFound = errors.New("BIOS boot-mode attribute not found")
)

// ConvertToUEFIRequest stages persistent BIOS boot mode = UEFI and optionally reboots.
// Reboot defaults to true when nil (pending BIOS attrs apply on reset).
// When the server is already in UEFI mode (or is UEFI-only), no PATCH or reboot is issued.
type ConvertToUEFIRequest struct {
	Reboot    *bool  `json:"reboot,omitempty"`
	ResetType string `json:"reset_type,omitempty"` // default ForceRestart (or On if powered off)
}

func (r ConvertToUEFIRequest) rebootOrDefault() bool {
	if r.Reboot == nil {
		return true
	}
	return *r.Reboot
}

// ConvertToUEFIResult is returned by ConvertToUEFI.
type ConvertToUEFIResult struct {
	Manufacturer  string `json:"manufacturer,omitempty"`
	Attribute     string `json:"attribute"`
	PreviousValue string `json:"previous_value,omitempty"`
	PendingValue  string `json:"pending_value"`
	AlreadyUEFI   bool   `json:"already_uefi"`
	Patched       bool   `json:"patched"`
	SettingsURI   string `json:"settings_uri,omitempty"`
	Rebooted      bool   `json:"rebooted"`
	ResetType     string `json:"reset_type,omitempty"`
	Note          string `json:"note,omitempty"`
}

// bootModeAttr describes a vendor BIOS attribute that selects UEFI vs Legacy.
type bootModeAttr struct {
	Key     string
	UEFIVal string
	IsUEFI  func(cur string) bool
}

func isUEFIValue(cur string) bool {
	c := strings.ToLower(strings.TrimSpace(cur))
	switch c {
	case "uefi", "uefimode", "uefi mode", "uefionly", "uefi only", "uefibios", "uefi bios":
		return true
	}
	return false
}

func looksLikeBootModeValue(cur string) bool {
	c := strings.ToLower(strings.TrimSpace(cur))
	if c == "" {
		return false
	}
	for _, tok := range []string{"uefi", "legacy", "dual", "csm", "bios"} {
		if strings.Contains(c, tok) {
			return true
		}
	}
	return false
}

var knownBootModeAttrs = []bootModeAttr{
	// Supermicro X11/X12/X13: BootModeSelect = Legacy | UEFI | Dual
	{
		Key:     "BootModeSelect",
		UEFIVal: "UEFI",
		IsUEFI:  isUEFIValue,
	},
	// HPE iLO / Dell iDRAC: BootMode = Uefi | LegacyBios
	{
		Key:     "BootMode",
		UEFIVal: "Uefi",
		IsUEFI:  isUEFIValue,
	},
	// Lenovo XCC/XCC2: BootModes_SystemBootMode = UEFIMode | LegacyMode
	{
		Key:     "BootModes_SystemBootMode",
		UEFIVal: "UEFIMode",
		IsUEFI:  isUEFIValue,
	},
}

// resolveBootModeAttr picks the boot-mode attribute present on this Bios resource.
// Distinguishes empty Attributes (len == 0, including non-nil empty maps "{}") from
// populated Attributes that simply have no boot-mode toggle (e.g. UEFI-only platforms).
func resolveBootModeAttr(attrs schemas.SettingsAttributes) (bootModeAttr, string, error) {
	if len(attrs) == 0 {
		return bootModeAttr{}, "", errBIOSAttributesEmpty
	}
	for _, cand := range knownBootModeAttrs {
		raw, ok := attrs[cand.Key]
		if !ok {
			continue
		}
		return cand, fmt.Sprint(raw), nil
	}
	// Soft fallback: deterministically scan keys whose name looks like boot mode
	// AND whose value actually looks like a boot mode (avoid grabbing unrelated
	// attributes like BootModes_OptimizedBoot=Enabled).
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		lk := strings.ToLower(key)
		if strings.Contains(lk, "bootmode") || strings.Contains(lk, "boot_mode") {
			val := fmt.Sprint(attrs[key])
			if !looksLikeBootModeValue(val) {
				continue
			}
			return bootModeAttr{
				Key:     key,
				UEFIVal: guessUEFIValue(val),
				IsUEFI:  isUEFIValue,
			}, val, nil
		}
	}
	return bootModeAttr{}, "", errBootModeAttrNotFound
}

func guessUEFIValue(current string) string {
	trimmed := strings.TrimSpace(current)
	if isUEFIValue(trimmed) {
		return trimmed
	}
	c := strings.ToLower(trimmed)
	switch {
	case strings.Contains(c, "legacymode") || strings.HasSuffix(c, "mode"):
		return "UEFIMode"
	case strings.Contains(c, "legacy"):
		if strings.Contains(trimmed, "Bios") || strings.HasPrefix(trimmed, "L") {
			return "Uefi" // HPE-style casing nearby
		}
		return "UEFI"
	case c == "dual":
		return "UEFI"
	default:
		return "UEFI"
	}
}

// knownUEFIOnlyBIOSAttrs are BIOS attributes present on UEFI-only platforms
// (e.g. HPE Gen11/Gen12, modern Supermicro/Lenovo) that omit a BootMode toggle.
var knownUEFIOnlyBIOSAttrs = []string{
	"UefiOptimizedBoot",
	"UefiShellStartup",
	"UefiShellBootOrder",
	"UefiVariableAccess",
	"UefiPxeBoot",
	"UefiBootOrder",
	"HttpSupport",
}

func findUEFIOnlyBIOSAttr(attrs schemas.SettingsAttributes) (string, bool) {
	if len(attrs) == 0 {
		return "", false
	}
	isUsable := func(raw any) bool {
		v := strings.ToLower(strings.TrimSpace(fmt.Sprint(raw)))
		return v != "" && v != "notsupported" && v != "not supported" && v != "unavailable"
	}
	for _, key := range knownUEFIOnlyBIOSAttrs {
		if raw, ok := attrs[key]; ok && isUsable(raw) {
			return key, true
		}
	}
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, key := range keys {
		lk := strings.ToLower(key)
		if strings.HasPrefix(lk, "uefi") && isUsable(attrs[key]) {
			return key, true
		}
	}
	return "", false
}

// detectAlreadyUEFI checks system-level Redfish signals when BIOS does not expose
// a mutable BootMode / BootModeSelect attribute (common on UEFI-only platforms such
// as HPE Gen11/Gen12, Supermicro X13, and Lenovo V3).
func detectAlreadyUEFI(sys *schemas.ComputerSystem, bios *schemas.Bios, hasBIOSAttrs bool) (attrName, note string, ok bool) {
	if sys == nil {
		return "", "", false
	}
	bootMode := strings.TrimSpace(string(sys.Boot.BootSourceOverrideMode))
	// Never report already-UEFI if the system explicitly reports Legacy mode.
	if strings.EqualFold(bootMode, "Legacy") {
		return "", "", false
	}

	// 1. Active Secure Boot strictly requires UEFI firmware.
	if sb, err := sys.SecureBoot(); err == nil && sb != nil {
		if sb.SecureBootCurrentBoot == schemas.EnabledSecureBootCurrentBootType || sb.SecureBootEnable {
			return "SecureBoot",
				"server is already in UEFI mode (Secure Boot is enabled; no BootMode attribute to change, no reboot needed)",
				true
		}
	}

	// 2. BootSourceOverrideMode == UEFI.
	// When BIOS attributes are populated without a BootMode toggle, this confirms a
	// UEFI-only platform. When BIOS attributes are empty/unavailable, require no
	// active one-shot boot override so a temporary Once=UEFI on a Legacy host isn't
	// mistaken for persistent UEFI.
	if strings.EqualFold(bootMode, "UEFI") {
		enabled := strings.TrimSpace(string(sys.Boot.BootSourceOverrideEnabled))
		if hasBIOSAttrs {
			return "BootSourceOverrideMode",
				"server is already in UEFI mode (UEFI-only platform: BootSourceOverrideMode=UEFI and no BootMode toggle exposed; no reboot needed)",
				true
		}
		if enabled == "" || strings.EqualFold(enabled, "Disabled") {
			return "BootSourceOverrideMode",
				"server is already in UEFI mode (BootSourceOverrideMode=UEFI; no BIOS BootMode attribute exposed, no reboot needed)",
				true
		}
	}

	// 3. Populated BIOS attributes with UEFI-specific keys and no BootMode toggle
	// (and BootSourceOverrideMode is not Legacy).
	if hasBIOSAttrs && bios != nil {
		if key, found := findUEFIOnlyBIOSAttr(bios.Attributes); found {
			return key,
				fmt.Sprintf("server is already in UEFI mode (UEFI-only platform: BIOS exposes %s with no BootMode toggle; no reboot needed)", key),
				true
		}
	}

	return "", "", false
}

func looksLikeLicenseError(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, needle := range []string{
		"license",
		"sft-dcms",
		"sft-oob",
		"not licensed",
		"unlicensed",
		"feature not",
		"insufficientprivilege",
		"oem.supermicro",
	} {
		if strings.Contains(s, needle) {
			return true
		}
	}
	return false
}

func wrapBIOSLicenseHint(err error) error {
	if err == nil {
		return nil
	}
	if looksLikeLicenseError(err) {
		return fmt.Errorf("%w — Supermicro often requires SFT-DCMS-SINGLE (or SFT-OOB-LIC) for BIOS Redfish; set Boot Mode to UEFI (or Dual) in the BIOS UI instead", err)
	}
	return err
}

// ConvertToUEFI PATCHes pending BIOS attributes so the next reset boots in UEFI mode.
// If the server is already in UEFI mode (or is a UEFI-only platform with no BootMode
// toggle), it returns AlreadyUEFI=true without patching or rebooting.
func (c *Client) ConvertToUEFI(t Target, req ConvertToUEFIRequest) (*ConvertToUEFIResult, error) {
	api, err := c.connect(t)
	if err != nil {
		return nil, fmt.Errorf("redfish connect: %w", err)
	}
	defer api.Logout()

	sys, err := firstSystem(api)
	if err != nil {
		return nil, err
	}

	bios, biosErr := sys.Bios()
	if biosErr != nil || bios == nil {
		if attrName, note, ok := detectAlreadyUEFI(sys, nil, false); ok {
			out := &ConvertToUEFIResult{
				Manufacturer:  sys.Manufacturer,
				Attribute:     attrName,
				PreviousValue: "UEFI",
				PendingValue:  "UEFI",
				AlreadyUEFI:   true,
				SettingsURI:   sys.ODataID,
				Note:          note,
			}
			c.logf("info", "bios convert-uefi bmc=%s mfr=%q already=true via=%s (Bios endpoint unavailable; skipping patch and reboot)",
				t.Endpoint, sys.Manufacturer, attrName)
			return out, nil
		}
		if biosErr == nil {
			return nil, fmt.Errorf("BIOS configuration over Redfish is not supported on this BMC (Bios resource missing) — check boot mode in the BIOS UI")
		}
		return nil, wrapBIOSLicenseHint(fmt.Errorf("BIOS configuration over Redfish is unavailable: %w", biosErr))
	}

	attr, prev, err := resolveBootModeAttr(bios.Attributes)
	if err != nil {
		hasAttrs := len(bios.Attributes) > 0
		if attrName, note, ok := detectAlreadyUEFI(sys, bios, hasAttrs); ok {
			out := &ConvertToUEFIResult{
				Manufacturer:  sys.Manufacturer,
				Attribute:     attrName,
				PreviousValue: "UEFI",
				PendingValue:  "UEFI",
				AlreadyUEFI:   true,
				SettingsURI:   bios.ODataID,
				Note:          note,
			}
			c.logf("info", "bios convert-uefi bmc=%s mfr=%q already=true via=%s attrs=%d (skipping patch and reboot)",
				t.Endpoint, sys.Manufacturer, attrName, len(bios.Attributes))
			return out, nil
		}

		if errors.Is(err, errBIOSAttributesEmpty) {
			if isSupermicroManufacturer(sys.Manufacturer) {
				return nil, fmt.Errorf("BIOS attributes are empty — BMC did not expose BIOS settings over Redfish (Supermicro may require an SFT-DCMS / SFT-OOB license, or wait for POST to finish; check boot mode in the BIOS UI)")
			}
			return nil, fmt.Errorf("BIOS attributes are empty — BMC did not expose BIOS settings over Redfish (if the server just reset, wait for POST to finish, or check boot mode in the BIOS UI)")
		}
		return nil, fmt.Errorf("changing BIOS boot mode via Redfish is not supported on this server (no BootMode/BootModeSelect attribute exposed and UEFI mode could not be confirmed; check BIOS UI)")
	}

	out := &ConvertToUEFIResult{
		Manufacturer:  sys.Manufacturer,
		Attribute:     attr.Key,
		PreviousValue: prev,
		PendingValue:  attr.UEFIVal,
		SettingsURI:   bios.ODataID,
		AlreadyUEFI:   attr.IsUEFI(prev),
	}

	doReboot := req.rebootOrDefault()
	c.logf("info", "bios convert-uefi bmc=%s mfr=%q attr=%s current=%q target=%q already=%v reboot=%v",
		t.Endpoint, sys.Manufacturer, attr.Key, prev, attr.UEFIVal, out.AlreadyUEFI, doReboot)

	if out.AlreadyUEFI {
		out.Note = "BIOS already reports UEFI; no attribute PATCH or reboot needed"
		return out, nil
	}

	applyTimes := bios.AllowedAttributeUpdateApplyTimes()
	apply := schemas.OnResetSettingsApplyTime
	hasOnReset := false
	for _, at := range applyTimes {
		if at == schemas.OnResetSettingsApplyTime {
			hasOnReset = true
			break
		}
	}
	if !hasOnReset && len(applyTimes) > 0 {
		apply = applyTimes[0]
	}

	err = bios.UpdateBiosAttributesApplyAt(
		schemas.SettingsAttributes{attr.Key: attr.UEFIVal},
		apply,
	)
	if err != nil {
		c.logf("error", "bios convert-uefi PATCH failed bmc=%s: %v", t.Endpoint, err)
		return nil, wrapBIOSLicenseHint(fmt.Errorf("PATCH BIOS %s=%s: %w", attr.Key, attr.UEFIVal, err))
	}
	out.Patched = true
	out.Note = fmt.Sprintf("staged %s=%s (ApplyTime=%s); takes effect on next reset", attr.Key, attr.UEFIVal, apply)
	c.logf("info", "bios convert-uefi PATCH ok bmc=%s %s", t.Endpoint, out.Note)

	if doReboot {
		resetType := req.ResetType
		if resetType == "" {
			if sys.PowerState == schemas.OffPowerState {
				resetType = string(schemas.OnResetType)
			} else {
				resetType = string(schemas.ForceRestartResetType)
			}
		}
		if isLenovoSystem(sys) {
			sys.DisableEtagMatch(true)
		}
		if _, err := sys.Reset(schemas.ResetType(resetType)); err != nil {
			return out, fmt.Errorf("BIOS UEFI staged, but reset failed: %w", err)
		}
		out.Rebooted = true
		out.ResetType = resetType
		c.logf("info", "bios convert-uefi reset accepted type=%s", resetType)
	}
	return out, nil
}
