package redfishx

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/stmcginnis/gofish/schemas"
)

func TestResolveBootModeAttrSupermicro(t *testing.T) {
	attr, prev, err := resolveBootModeAttr(schemas.SettingsAttributes{
		"BootModeSelect": "Legacy",
		"QuietBoot":      "Enabled",
	})
	if err != nil {
		t.Fatal(err)
	}
	if attr.Key != "BootModeSelect" || attr.UEFIVal != "UEFI" || prev != "Legacy" {
		t.Fatalf("got key=%s uefi=%s prev=%s", attr.Key, attr.UEFIVal, prev)
	}
	if attr.IsUEFI(prev) {
		t.Fatal("Legacy should not count as UEFI")
	}
	if !attr.IsUEFI("UEFI") {
		t.Fatal("UEFI should count as UEFI")
	}
}

func TestResolveBootModeAttrHPE(t *testing.T) {
	attr, prev, err := resolveBootModeAttr(schemas.SettingsAttributes{
		"BootMode": "LegacyBios",
	})
	if err != nil {
		t.Fatal(err)
	}
	if attr.Key != "BootMode" || attr.UEFIVal != "Uefi" || prev != "LegacyBios" {
		t.Fatalf("got key=%s uefi=%s prev=%s", attr.Key, attr.UEFIVal, prev)
	}
	if attr.IsUEFI(prev) || !attr.IsUEFI("Uefi") {
		t.Fatalf("IsUEFI broken for HPE values")
	}
}

func TestResolveBootModeAttrLenovo(t *testing.T) {
	attr, prev, err := resolveBootModeAttr(schemas.SettingsAttributes{
		"BootModes_SystemBootMode": "UEFIMode",
		"BootModes_OptimizedBoot":  "Enable",
	})
	if err != nil {
		t.Fatal(err)
	}
	if attr.Key != "BootModes_SystemBootMode" || attr.UEFIVal != "UEFIMode" || prev != "UEFIMode" {
		t.Fatalf("got key=%s uefi=%s prev=%s", attr.Key, attr.UEFIVal, prev)
	}
	if !attr.IsUEFI(prev) {
		t.Fatalf("UEFIMode should count as UEFI")
	}
	if attr.IsUEFI("LegacyMode") {
		t.Fatalf("LegacyMode should not count as UEFI")
	}
}

func TestResolveBootModeAttrPrefersSupermicroKey(t *testing.T) {
	// If both somehow appear, BootModeSelect wins (listed first).
	attr, _, err := resolveBootModeAttr(schemas.SettingsAttributes{
		"BootMode":       "Uefi",
		"BootModeSelect": "Dual",
	})
	if err != nil {
		t.Fatal(err)
	}
	if attr.Key != "BootModeSelect" {
		t.Fatalf("want BootModeSelect, got %s", attr.Key)
	}
}

func TestResolveBootModeAttrEmptyVsMissing(t *testing.T) {
	// nil map → empty
	if _, _, err := resolveBootModeAttr(nil); !errors.Is(err, errBIOSAttributesEmpty) {
		t.Fatalf("nil attrs: want errBIOSAttributesEmpty, got %v", err)
	}
	// non-nil empty map (e.g. JSON "Attributes": {}) → empty
	if _, _, err := resolveBootModeAttr(schemas.SettingsAttributes{}); !errors.Is(err, errBIOSAttributesEmpty) {
		t.Fatalf("empty attrs: want errBIOSAttributesEmpty, got %v", err)
	}
	// populated map without boot-mode key → not found
	if _, _, err := resolveBootModeAttr(schemas.SettingsAttributes{"QuietBoot": "Enabled"}); !errors.Is(err, errBootModeAttrNotFound) {
		t.Fatalf("missing key: want errBootModeAttrNotFound, got %v", err)
	}
	// unrelated key containing "bootmode" with non-bootmode value must not match
	if _, _, err := resolveBootModeAttr(schemas.SettingsAttributes{"BootModes_OptimizedBoot": "Enabled"}); !errors.Is(err, errBootModeAttrNotFound) {
		t.Fatalf("non-bootmode value: want errBootModeAttrNotFound, got %v", err)
	}
}

func TestLooksLikeLicenseError(t *testing.T) {
	if !looksLikeLicenseError(errors.New("BIOS config requires SFT-DCMS-SINGLE license")) {
		t.Fatal("expected license detect")
	}
	if looksLikeLicenseError(errors.New("connection refused")) {
		t.Fatal("false positive")
	}
}

type mockBIOSBMC struct {
	mu sync.Mutex

	manufacturer    string
	powerState      string
	bootMode        string // Boot.BootSourceOverrideMode
	bootEnabled     string // Boot.BootSourceOverrideEnabled
	omitBiosLink    bool
	biosAttrs       map[string]any
	secureBootOn    bool
	secureBootLink  bool
	patchCount      int
	lastPatchAttrs  map[string]any
	resetCount      int
	lastResetType   string
	rejectReset     bool
}

func newMockBIOSBMC(t *testing.T, m *mockBIOSBMC) *httptest.Server {
	t.Helper()
	if m.powerState == "" {
		m.powerState = "On"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/redfish/v1/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/redfish/v1/" && r.URL.Path != "/redfish/v1" {
			http.NotFound(w, r)
			return
		}
		writeTestJSON(w, http.StatusOK, map[string]any{
			"@odata.id":   "/redfish/v1/",
			"@odata.type": "#ServiceRoot.v1_5_0.ServiceRoot",
			"Id":          "RootService",
			"Name":        "Root Service",
			"Systems":     map[string]any{"@odata.id": "/redfish/v1/Systems"},
			"Links": map[string]any{
				"Sessions": map[string]any{"@odata.id": "/redfish/v1/SessionService/Sessions"},
			},
		})
	})
	mux.HandleFunc("/redfish/v1/SessionService/Sessions", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.Header().Set("X-Auth-Token", "tok-test")
			w.Header().Set("Location", "/redfish/v1/SessionService/Sessions/1")
			writeTestJSON(w, http.StatusCreated, map[string]any{
				"@odata.id": "/redfish/v1/SessionService/Sessions/1",
				"Id":        "1",
			})
			return
		}
		writeTestJSON(w, http.StatusOK, map[string]any{"Members": []any{}})
	})
	mux.HandleFunc("/redfish/v1/SessionService/Sessions/1", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/redfish/v1/Systems", func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(w, http.StatusOK, map[string]any{
			"@odata.id": "/redfish/v1/Systems",
			"Members":   []any{map[string]any{"@odata.id": "/redfish/v1/Systems/1"}},
		})
	})
	mux.HandleFunc("/redfish/v1/Systems/1", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		boot := map[string]any{}
		if m.bootMode != "" {
			boot["BootSourceOverrideMode"] = m.bootMode
		}
		if m.bootEnabled != "" {
			boot["BootSourceOverrideEnabled"] = m.bootEnabled
		}
		sys := map[string]any{
			"@odata.id":    "/redfish/v1/Systems/1",
			"@odata.type":  "#ComputerSystem.v1_13_0.ComputerSystem",
			"Id":           "1",
			"Manufacturer": m.manufacturer,
			"PowerState":   m.powerState,
			"Boot":         boot,
			"Actions": map[string]any{
				"#ComputerSystem.Reset": map[string]any{
					"target": "/redfish/v1/Systems/1/Actions/ComputerSystem.Reset",
					"ResetType@Redfish.AllowableValues": []string{
						"On", "ForceOff", "ForceRestart", "GracefulRestart",
					},
				},
			},
		}
		if !m.omitBiosLink {
			sys["Bios"] = map[string]any{"@odata.id": "/redfish/v1/Systems/1/Bios"}
		}
		if m.secureBootLink || m.secureBootOn {
			sys["SecureBoot"] = map[string]any{"@odata.id": "/redfish/v1/Systems/1/SecureBoot"}
		}
		writeTestJSON(w, http.StatusOK, sys)
	})
	mux.HandleFunc("/redfish/v1/Systems/1/SecureBoot", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		cur := "Disabled"
		if m.secureBootOn {
			cur = "Enabled"
		}
		writeTestJSON(w, http.StatusOK, map[string]any{
			"@odata.id":             "/redfish/v1/Systems/1/SecureBoot",
			"Id":                    "SecureBoot",
			"SecureBootEnable":      m.secureBootOn,
			"SecureBootCurrentBoot": cur,
		})
	})
	mux.HandleFunc("/redfish/v1/Systems/1/Bios", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		attrs := m.biosAttrs
		if attrs == nil {
			attrs = map[string]any{}
		}
		writeTestJSON(w, http.StatusOK, map[string]any{
			"@odata.id":  "/redfish/v1/Systems/1/Bios",
			"Id":         "Bios",
			"Attributes": attrs,
			"@Redfish.Settings": map[string]any{
				"SettingsObject":      map[string]any{"@odata.id": "/redfish/v1/Systems/1/Bios/Settings"},
				"SupportedApplyTimes": []string{"OnReset"},
			},
		})
	})
	mux.HandleFunc("/redfish/v1/Systems/1/Bios/Settings", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if r.Method == http.MethodGet {
			w.Header().Set("ETag", `"v1"`)
			attrs := m.biosAttrs
			if attrs == nil {
				attrs = map[string]any{}
			}
			writeTestJSON(w, http.StatusOK, map[string]any{
				"@odata.id":  "/redfish/v1/Systems/1/Bios/Settings",
				"Id":         "Settings",
				"Attributes": attrs,
			})
			return
		}
		if r.Method == http.MethodPatch {
			var body struct {
				Attributes map[string]any `json:"Attributes"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			m.patchCount++
			m.lastPatchAttrs = body.Attributes
			writeTestJSON(w, http.StatusOK, map[string]any{"status": "ok"})
			return
		}
		w.WriteHeader(http.StatusMethodNotAllowed)
	})
	mux.HandleFunc("/redfish/v1/Systems/1/Actions/ComputerSystem.Reset", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		var body struct {
			ResetType string `json:"ResetType"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		m.resetCount++
		m.lastResetType = body.ResetType
		if m.rejectReset {
			writeTestJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"message": "reset rejected"}})
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return httptest.NewServer(mux)
}

func writeTestJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func TestConvertToUEFIAlreadyUEFISkipsPatchAndReboot(t *testing.T) {
	bmc := &mockBIOSBMC{
		manufacturer: "HPE",
		powerState:   "Off", // even if powered off, no reset should be attempted
		rejectReset:  true,
		biosAttrs:    map[string]any{"BootMode": "Uefi"},
	}
	srv := newMockBIOSBMC(t, bmc)
	defer srv.Close()

	res, err := New().ConvertToUEFI(Target{Endpoint: srv.URL, Username: "admin", Password: "pw", Insecure: true}, ConvertToUEFIRequest{Reboot: boolPtr(true)})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.AlreadyUEFI || res.Patched || res.Rebooted {
		t.Fatalf("want already=true patched=false rebooted=false, got %+v", res)
	}
	if bmc.patchCount != 0 || bmc.resetCount != 0 {
		t.Fatalf("expected 0 patches and 0 resets, got patch=%d reset=%d", bmc.patchCount, bmc.resetCount)
	}
}

func TestConvertToUEFIHPEUEFIOnlyNoBootModeAttr(t *testing.T) {
	bmc := &mockBIOSBMC{
		manufacturer: "HPE",
		bootMode:     "UEFI",
		bootEnabled:  "Disabled",
		biosAttrs:    map[string]any{"WorkloadProfile": "GeneralPowerEfficientCompute", "UefiOptimizedBoot": "Enabled"},
	}
	srv := newMockBIOSBMC(t, bmc)
	defer srv.Close()

	res, err := New().ConvertToUEFI(Target{Endpoint: srv.URL, Username: "admin", Password: "pw", Insecure: true}, ConvertToUEFIRequest{})
	if err != nil {
		t.Fatalf("unexpected error on UEFI-only HPE: %v", err)
	}
	if !res.AlreadyUEFI || res.Patched || res.Rebooted {
		t.Fatalf("want already=true patched=false rebooted=false, got %+v", res)
	}
	if bmc.patchCount != 0 || bmc.resetCount != 0 {
		t.Fatalf("expected 0 patches and 0 resets, got patch=%d reset=%d", bmc.patchCount, bmc.resetCount)
	}
}

func TestConvertToUEFIUEFIOnlyViaBIOSAttribute(t *testing.T) {
	bmc := &mockBIOSBMC{
		manufacturer: "HPE",
		bootMode:     "", // BMC omits BootSourceOverrideMode too
		biosAttrs:    map[string]any{"UefiOptimizedBoot": "Enabled", "WorkloadProfile": "Custom"},
	}
	srv := newMockBIOSBMC(t, bmc)
	defer srv.Close()

	res, err := New().ConvertToUEFI(Target{Endpoint: srv.URL, Username: "admin", Password: "pw", Insecure: true}, ConvertToUEFIRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.AlreadyUEFI || res.Attribute != "UefiOptimizedBoot" || res.Rebooted {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestConvertToUEFIUEFIOnlyViaSecureBoot(t *testing.T) {
	bmc := &mockBIOSBMC{
		manufacturer: "HPE",
		secureBootOn: true,
		biosAttrs:    map[string]any{}, // empty attributes
	}
	srv := newMockBIOSBMC(t, bmc)
	defer srv.Close()

	res, err := New().ConvertToUEFI(Target{Endpoint: srv.URL, Username: "admin", Password: "pw", Insecure: true}, ConvertToUEFIRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.AlreadyUEFI || res.Attribute != "SecureBoot" || res.Rebooted {
		t.Fatalf("unexpected result: %+v", res)
	}
}

func TestConvertToUEFIEmptyAttrsVsNotSupportedErrors(t *testing.T) {
	t.Run("empty_attrs_hpe_legacy_no_license_blame", func(t *testing.T) {
		bmc := &mockBIOSBMC{
			manufacturer: "HPE",
			bootMode:     "Legacy",
			biosAttrs:    map[string]any{},
		}
		srv := newMockBIOSBMC(t, bmc)
		defer srv.Close()

		_, err := New().ConvertToUEFI(Target{Endpoint: srv.URL, Username: "admin", Password: "pw", Insecure: true}, ConvertToUEFIRequest{})
		if err == nil {
			t.Fatal("expected error")
		}
		if !strings.Contains(err.Error(), "BIOS attributes are empty") {
			t.Fatalf("expected empty-attributes message, got: %v", err)
		}
		if strings.Contains(strings.ToLower(err.Error()), "license") {
			t.Fatalf("should not blame license on HPE: %v", err)
		}
	})

	t.Run("empty_attrs_once_override_does_not_false_positive", func(t *testing.T) {
		bmc := &mockBIOSBMC{
			manufacturer: "HPE",
			bootMode:     "UEFI",
			bootEnabled:  "Once",
			biosAttrs:    map[string]any{},
		}
		srv := newMockBIOSBMC(t, bmc)
		defer srv.Close()

		_, err := New().ConvertToUEFI(Target{Endpoint: srv.URL, Username: "admin", Password: "pw", Insecure: true}, ConvertToUEFIRequest{})
		if err == nil {
			t.Fatal("expected error when attrs are empty and UEFI is only a Once override")
		}
	})

	t.Run("populated_attrs_missing_bootmode_legacy_clear_not_supported", func(t *testing.T) {
		bmc := &mockBIOSBMC{
			manufacturer: "HPE",
			bootMode:     "Legacy",
			biosAttrs:    map[string]any{"QuietBoot": "Enabled", "UefiOptimizedBoot": "Enabled"},
		}
		srv := newMockBIOSBMC(t, bmc)
		defer srv.Close()

		_, err := New().ConvertToUEFI(Target{Endpoint: srv.URL, Username: "admin", Password: "pw", Insecure: true}, ConvertToUEFIRequest{})
		if err == nil {
			t.Fatal("expected error when BootSourceOverrideMode is Legacy")
		}
		if !strings.Contains(err.Error(), "not supported") {
			t.Fatalf("expected clear not-supported error, got: %v", err)
		}
		if strings.Contains(strings.ToLower(err.Error()), "license") {
			t.Fatalf("should not mention license: %v", err)
		}
	})
}

func TestConvertToUEFILegacyPatchesAndReboots(t *testing.T) {
	bmc := &mockBIOSBMC{
		manufacturer: "HPE",
		powerState:   "On",
		bootMode:     "Legacy",
		biosAttrs:    map[string]any{"BootMode": "LegacyBios"},
	}
	srv := newMockBIOSBMC(t, bmc)
	defer srv.Close()

	res, err := New().ConvertToUEFI(Target{Endpoint: srv.URL, Username: "admin", Password: "pw", Insecure: true}, ConvertToUEFIRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if res.AlreadyUEFI || !res.Patched || !res.Rebooted || res.ResetType != "ForceRestart" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if bmc.patchCount != 1 || bmc.lastPatchAttrs["BootMode"] != "Uefi" {
		t.Fatalf("unexpected patch: count=%d attrs=%v", bmc.patchCount, bmc.lastPatchAttrs)
	}
	if bmc.resetCount != 1 || bmc.lastResetType != "ForceRestart" {
		t.Fatalf("unexpected reset: count=%d type=%s", bmc.resetCount, bmc.lastResetType)
	}
}

func TestConvertToUEFIPoweredOffLegacyUsesPowerOn(t *testing.T) {
	bmc := &mockBIOSBMC{
		manufacturer: "HPE",
		powerState:   "Off",
		bootMode:     "Legacy",
		biosAttrs:    map[string]any{"BootMode": "LegacyBios"},
	}
	srv := newMockBIOSBMC(t, bmc)
	defer srv.Close()

	res, err := New().ConvertToUEFI(Target{Endpoint: srv.URL, Username: "admin", Password: "pw", Insecure: true}, ConvertToUEFIRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !res.Patched || !res.Rebooted || res.ResetType != "On" {
		t.Fatalf("expected On reset for powered-off server, got %+v", res)
	}
}
