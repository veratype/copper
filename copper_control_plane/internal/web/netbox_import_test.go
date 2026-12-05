package web

import (
	"bytes"
	"html/template"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"copper_control_plane/internal/store"
)

func TestServerImportTemplateParses(t *testing.T) {
	pages := map[string]*template.Template{}
	for _, name := range []string{"server_import.html"} {
		tplt, err := template.New("").Funcs(templateFuncs).ParseFS(TemplatesFS, "templates/layout.html", "templates/partials/*.html", "templates/"+name)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		pages[name] = tplt
	}
	var buf bytes.Buffer
	data := pageData{
		Title:         "Import data",
		Authed:        true,
		CSVSample:     csvSample,
		NetBox:        store.DefaultNetBoxImportSettings(),
		NetBoxSources: netBoxSourceOptions,
	}
	if err := pages["server_import.html"].ExecuteTemplate(&buf, "layout", data); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	for _, want := range []string{"Import data", "Import from CSV", "Import from NetBox", "Default BMC credentials", "map_prov_ip_primary"} {
		if !strings.Contains(out, want) {
			t.Fatalf("rendered HTML missing %q", want)
		}
	}
}

func TestParseNetBoxFormCustomFieldMap(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir + "/t.db")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := &Server{store: st}

	form := url.Values{}
	form.Set("nb_base_url", "https://nb.example")
	form.Set("nb_token", "tok")
	form.Set("nb_bmc_username", "root")
	form.Set("nb_bmc_password", "pw")
	form.Set("map_chassis_primary", store.NetBoxSrcDeviceName)
	form.Set("map_bmc_ip_primary", store.NetBoxSrcOOBIP)
	form.Set("map_bmc_ip_fallback", store.NetBoxSrcMgmtIP)
	form.Set("map_mac_primary", store.NetBoxSrcMgmtMAC)
	form.Set("map_prov_host_primary", store.NetBoxSrcDeviceName)
	form.Set("map_prov_ip_primary", store.NetBoxSrcCustomField)
	form.Set("map_prov_ip_primary_key", "host_cidr")
	form.Set("map_prov_ip_fallback", store.NetBoxSrcPrimaryIP4)
	form.Set("map_prov_gw_primary", store.NetBoxSrcEmpty)
	form.Set("map_prov_dns_primary", store.NetBoxSrcEmpty)
	form.Set("map_labels_primary", store.NetBoxSrcTags)

	req := httptest.NewRequest(http.MethodPost, "/servers/import/netbox/save", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := req.ParseForm(); err != nil {
		t.Fatal(err)
	}
	nb, err := s.parseNetBoxForm(req, false)
	if err != nil {
		t.Fatal(err)
	}
	p := store.PrimarySource(nb.FieldMap.ProvisionedIPCIDR)
	if p.Kind != store.NetBoxSrcCustomField || p.Key != "host_cidr" {
		t.Fatalf("prov ip primary %+v", p)
	}
	f := store.FallbackSource(nb.FieldMap.ProvisionedIPCIDR)
	if f.Kind != store.NetBoxSrcPrimaryIP4 {
		t.Fatalf("prov ip fallback %+v", f)
	}
}
