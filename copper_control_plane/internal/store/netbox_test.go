package store

import (
	"path/filepath"
	"testing"
)

func TestNetBoxImportSettingsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(filepath.Join(dir, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	in := DefaultNetBoxImportSettings()
	in.BaseURL = "https://netbox.example.com/"
	in.Token = "abc"
	in.DefaultBMCUsername = "root"
	in.DefaultBMCPassword = "secret"
	in.FieldMap.ProvisionedIPCIDR = SetPrimaryFallback(NetBoxSrcCustomField, "host_cidr", NetBoxSrcPrimaryIP4, "")
	if err := st.SaveNetBoxImportSettings(in); err != nil {
		t.Fatal(err)
	}
	out, err := st.GetNetBoxImportSettings()
	if err != nil {
		t.Fatal(err)
	}
	if out.BaseURL != "https://netbox.example.com" {
		t.Fatalf("url %q", out.BaseURL)
	}
	if out.DefaultBMCUsername != "root" || out.DefaultBMCPassword != "secret" {
		t.Fatalf("bmc creds missing")
	}
	p := PrimarySource(out.FieldMap.ProvisionedIPCIDR)
	if p.Kind != NetBoxSrcCustomField || p.Key != "host_cidr" {
		t.Fatalf("primary %+v", p)
	}
	f := FallbackSource(out.FieldMap.ProvisionedIPCIDR)
	if f.Kind != NetBoxSrcPrimaryIP4 {
		t.Fatalf("fallback %+v", f)
	}
}
