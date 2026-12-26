package web

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"copper_control_plane/internal/activity"
	"copper_control_plane/internal/agent"
	"copper_control_plane/internal/config"
	"copper_control_plane/internal/datamedia"
	"copper_control_plane/internal/jobs"
	"copper_control_plane/internal/store"

	"copper_dhcp"
)

func newTestSPAServer(t *testing.T) (*Server, http.Handler, *store.Store) {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/cp.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	cfg := &config.Config{
		MasterPassword: "secret",
		AgentMode:      "listen",
		CopperBMCHost:  "127.0.0.1",
		CopperBMCPort:  1,
	}
	staticRoot, err := fs.Sub(StaticFS, "static")
	if err != nil {
		t.Fatal(err)
	}
	act := activity.New(0)
	ag := agent.New(cfg.AgentBaseURL())
	dm := datamedia.New(act)
	dhcpMgr := copper_dhcp.NewManager()
	jobReg := jobs.New(st, act)
	srv, err := New(cfg, st, ag, dhcpMgr, act, dm, jobReg, staticRoot)
	if err != nil {
		t.Fatal(err)
	}
	return srv, srv.Handler(), st
}

func loginTestCookie(t *testing.T, h http.Handler) *http.Cookie {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"secret","next":"/jobs"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == "copper_session" {
			return c
		}
	}
	t.Fatal("missing copper_session cookie")
	return nil
}

func TestSPAShellServedOnAllRoutesAndAirGapped(t *testing.T) {
	_, h, _ := newTestSPAServer(t)
	routes := []string{
		"/", "/login", "/servers", "/servers/new", "/servers/import",
		"/servers/1", "/servers/1/edit", "/servers/1/storage", "/storage",
		"/servers/1/softraid", "/softraid", "/servers/1/deploy", "/deploy",
		"/dhcp", "/dhcp/oob", "/dhcp/data", "/activity", "/jobs", "/settings",
	}
	for _, path := range routes {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: status=%d", path, rec.Code)
		}
		body := rec.Body.String()
		if !strings.Contains(body, `id="app-view"`) || !strings.Contains(body, `/static/app.js?v=`) || !strings.Contains(body, `/static/app.css?v=`) {
			t.Fatalf("GET %s: missing SPA shell markers", path)
		}
		if strings.Contains(body, "__STATIC_VERSION__") {
			t.Fatalf("GET %s: unreplaced static version placeholder", path)
		}
		if strings.Contains(body, "fonts.googleapis.com") {
			t.Fatalf("GET %s: external font reference violates air-gap requirement", path)
		}
	}

	// Verify single CSS and single JS assets serve cleanly.
	for _, asset := range []string{"/static/app.css", "/static/app.js"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, asset, nil))
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("GET %s: status=%d len=%d", asset, rec.Code, rec.Body.Len())
		}
	}
}

func TestSPAAuthAndServersCRUDAndSecretsHidden(t *testing.T) {
	_, h, st := newTestSPAServer(t)

	// Unauthed session check + 401 JSON on protected API.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/session", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"authed":false`) {
		t.Fatalf("unauthed session: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/servers?reconcile=0", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthed /api/servers, got %d", rec.Code)
	}

	// Bad password -> 401
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"wrong"}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 bad login, got %d", rec.Code)
	}

	cookie := loginTestCookie(t, h)

	// Create server
	createBody := `{"name":"node-01","endpoint":"https://10.0.0.10","mac":"aa:bb:cc:dd:ee:01","username":"admin","password":"bmc-secret-pw","labels":"prod, gpu","provisioned_hostname":"node-01","provisioned_ip_cidr":"10.1.0.10/24"}`
	req := httptest.NewRequest(http.MethodPost, "/api/servers", strings.NewReader(createBody))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create server: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "bmc-secret-pw") {
		t.Fatal("BMC password leaked in create response")
	}

	// List servers & check filter + no password leak
	req = httptest.NewRequest(http.MethodGet, "/api/servers?reconcile=0&label=prod", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"node-01"`) {
		t.Fatalf("list servers: %d %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "bmc-secret-pw") {
		t.Fatal("BMC password leaked in list response")
	}

	// Update server leaving password blank preserves stored password
	req = httptest.NewRequest(http.MethodPut, "/api/servers/1", strings.NewReader(`{"name":"node-01-renamed","endpoint":"https://10.0.0.10","mac":"aa:bb:cc:dd:ee:01","username":"admin","password":"","labels":"prod"}`))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("update server: %d %s", rec.Code, rec.Body.String())
	}
	saved, err := st.GetServer(1)
	if err != nil || saved.Password != "bmc-secret-pw" || saved.Name != "node-01-renamed" {
		t.Fatalf("stored server after blank-pw update: %+v err=%v", saved, err)
	}

	// Meta endpoints for Storage, SoftRAID, Deploy
	for _, path := range []string{"/api/servers/1/storage/meta", "/api/servers/1/softraid/meta", "/api/softraid/meta", "/api/servers/1/deploy/meta"} {
		req = httptest.NewRequest(http.MethodGet, path, nil)
		req.AddCookie(cookie)
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
	}

	// Settings save + password preservation + purge phrase check
	req = httptest.NewRequest(http.MethodPut, "/api/settings", strings.NewReader(`{"session_timeout_hours":24,"live_os_username":"ubuntu","live_os_password":"ssh-secret","live_os_port":22,"executors":5,"agent_watch_seconds":30,"timeout_inventory":180,"timeout_reboot":60,"timeout_mount":600,"timeout_probe":60,"timeout_delete":30,"timeout_detect":90,"timeout_provision":7200}`))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "ssh-secret") || !strings.Contains(rec.Body.String(), `"has_password":true`) {
		t.Fatalf("settings save: %d %s", rec.Code, rec.Body.String())
	}

	// CSV import via multipart
	var mp bytes.Buffer
	mw := multipart.NewWriter(&mp)
	part, _ := mw.CreateFormFile("csv", "servers.csv")
	_, _ = part.Write([]byte("chassis_id,bmc_ip,mac_address,username,password\ncsv-1,192.168.10.20,,root,pw1\n"))
	_ = mw.Close()
	req = httptest.NewRequest(http.MethodPost, "/api/import/csv", &mp)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("csv import: %d %s", rec.Code, rec.Body.String())
	}

	// Purge rejects wrong confirm, accepts PURGE
	req = httptest.NewRequest(http.MethodPost, "/api/settings/purge", strings.NewReader(`{"confirm":"nope"}`))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 bad purge confirm, got %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/settings/purge", strings.NewReader(`{"confirm":"PURGE"}`))
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("purge failed: %d %s", rec.Code, rec.Body.String())
	}
	list, _ := st.ListServers()
	if len(list) != 0 {
		t.Fatalf("expected 0 servers after purge, got %d", len(list))
	}

	// Data DHCP GET returns valid JSON
	req = httptest.NewRequest(http.MethodGet, "/api/dhcp/data", nil)
	req.AddCookie(cookie)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/dhcp/data: %d %s", rec.Code, rec.Body.String())
	}
	var dhcpOut map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &dhcpOut); err != nil || dhcpOut["ok"] != true {
		t.Fatalf("bad /api/dhcp/data JSON: %v %s", err, rec.Body.String())
	}
}
