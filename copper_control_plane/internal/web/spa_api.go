package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"copper_control_plane/internal/datamedia"
	"copper_control_plane/internal/softraid"
	"copper_control_plane/internal/storage"
	"copper_control_plane/internal/store"

	"copper_dhcp"
)

// apiServer is the safe JSON projection of store.Server (never exposes BMC password).
type apiServer struct {
	ID                  int64                `json:"id"`
	Name                string               `json:"name"`
	Endpoint            string               `json:"endpoint"`
	Username            string               `json:"username"`
	HasPassword         bool                 `json:"has_password"`
	Insecure            bool                 `json:"insecure"`
	MAC                 string               `json:"mac"`
	ChassisID           string               `json:"chassis_id"`
	Notes               string               `json:"notes"`
	Labels              []string             `json:"labels"`
	Hardware            *store.HardwareFacts `json:"hardware,omitempty"`
	ProvisionedHostname string               `json:"provisioned_hostname"`
	ProvisionedIPCIDR   string               `json:"provisioned_ip_cidr"`
	ProvisionedGW       string               `json:"provisioned_gw"`
	ProvisionedDNS      string               `json:"provisioned_dns"`
	ProvisionedNTP      string               `json:"provisioned_ntp"`
	Status              string               `json:"status"`
	Source              string               `json:"source"`
}

func toAPIServer(srv store.Server) apiServer {
	labels := srv.Labels
	if labels == nil {
		labels = []string{}
	}
	return apiServer{
		ID:                  srv.ID,
		Name:                srv.Name,
		Endpoint:            srv.Endpoint,
		Username:            srv.Username,
		HasPassword:         srv.Password != "",
		Insecure:            srv.Insecure,
		MAC:                 srv.MAC,
		ChassisID:           srv.ChassisID,
		Notes:               srv.Notes,
		Labels:              labels,
		Hardware:            srv.Hardware,
		ProvisionedHostname: srv.ProvisionedHostname,
		ProvisionedIPCIDR:   srv.ProvisionedIPCIDR,
		ProvisionedGW:       srv.ProvisionedGW,
		ProvisionedDNS:      srv.ProvisionedDNS,
		ProvisionedNTP:      srv.ProvisionedNTP,
		Status:              srv.Status,
		Source:              srv.Source,
	}
}

func (s *Server) sessionInfoMap(authed bool) map[string]any {
	var pd pageData
	s.fillAgentMeta(&pd)
	return map[string]any{
		"ok":              true,
		"authed":          authed,
		"agent_mode":      pd.AgentMode,
		"agent_url":       pd.AgentURL,
		"agent_last_seen": pd.AgentLastSeen,
		"agent_os":        pd.AgentOS,
		"static_version":  s.staticVer,
	}
}

func (s *Server) handleAPISession(w http.ResponseWriter, r *http.Request) {
	authed := s.isAuthed(r)
	if authed {
		s.issueSessionCookie(w)
	}
	s.writeAPIJSON(w, http.StatusOK, s.sessionInfoMap(authed))
}

func (s *Server) handleAPILogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
		Next     string `json:"next"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON"})
		return
	}
	if body.Password != s.cfg.MasterPassword {
		s.writeAPIJSON(w, http.StatusUnauthorized, map[string]any{"ok": false, "error": "Invalid master password"})
		return
	}
	s.issueSessionCookie(w)
	out := s.sessionInfoMap(true)
	out["next"] = safeNextPath(body.Next)
	s.writeAPIJSON(w, http.StatusOK, out)
}

func (s *Server) handleAPILogout(w http.ResponseWriter, _ *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: "copper_session", Value: "", Path: "/", MaxAge: -1})
	s.writeAPIJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAPIServersList(w http.ResponseWriter, r *http.Request) {
	if r.URL.Query().Get("reconcile") != "0" {
		_ = s.reconcileOOBDHCP()
	}
	servers, err := s.store.ListServers()
	if err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	raidFamily := map[string]string{}
	backfilled := false
	for i := range servers {
		before := servers[i].ChassisID
		s.backfillChassisIDFromInventory(&servers[i])
		if servers[i].ChassisID != before && servers[i].ChassisID != "" {
			backfilled = true
		}
		if d, err := s.loadDetect(servers[i].ID); err == nil && d.Family != "" {
			raidFamily[fmt.Sprintf("%d", servers[i].ID)] = string(d.Family)
		}
	}
	if backfilled {
		if refreshed, err := s.store.ListServers(); err == nil {
			servers = refreshed
		}
	}
	filter := parseServerListFilter(r.URL.Query())
	filtered := applyServerListFilter(servers, filter)
	allLabels, _ := s.store.ListLabels()
	if allLabels == nil {
		allLabels = []string{}
	}
	dataIPs := map[string]string{}
	for id, ip := range s.dataIPsByServerID() {
		dataIPs[fmt.Sprintf("%d", id)] = ip
	}
	outServers := make([]apiServer, 0, len(filtered))
	for _, srv := range filtered {
		outServers = append(outServers, toAPIServer(srv))
	}
	var pd pageData
	s.fillAgentMeta(&pd)
	s.writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":              true,
		"servers":         outServers,
		"total_count":     len(servers),
		"all_labels":      allLabels,
		"raid_family":     raidFamily,
		"data_ips":        dataIPs,
		"filter_active":   filter.Active(),
		"agent_mode":      pd.AgentMode,
		"agent_url":       pd.AgentURL,
		"agent_last_seen": pd.AgentLastSeen,
		"agent_os":        pd.AgentOS,
	})
}

type apiServerUpsertBody struct {
	Name                string `json:"name"`
	ChassisID           string `json:"chassis_id"`
	Endpoint            string `json:"endpoint"`
	MAC                 string `json:"mac"`
	Username            string `json:"username"`
	Password            string `json:"password"`
	Insecure            *bool  `json:"insecure"`
	Labels              string `json:"labels"`
	Notes               string `json:"notes"`
	ProvisionedHostname string `json:"provisioned_hostname"`
	ProvisionedIPCIDR   string `json:"provisioned_ip_cidr"`
	ProvisionedGW       string `json:"provisioned_gw"`
	ProvisionedDNS      string `json:"provisioned_dns"`
	ProvisionedNTP      string `json:"provisioned_ntp"`
}

func (s *Server) handleAPIServerCreate(w http.ResponseWriter, r *http.Request) {
	var body apiServerUpsertBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON: " + err.Error()})
		return
	}
	insecure := true
	if body.Insecure != nil {
		insecure = *body.Insecure
	}
	srv := store.Server{
		Name:      strings.TrimSpace(body.Name),
		Endpoint:  strings.TrimSpace(body.Endpoint),
		Username:  strings.TrimSpace(body.Username),
		Password:  body.Password,
		Insecure:  insecure,
		ChassisID: strings.TrimSpace(body.ChassisID),
		Notes:     strings.TrimSpace(body.Notes),
		Source:    store.SourceManual,
		Status:    store.StatusDeclared,
	}
	labels, err := store.ParseLabelList(body.Labels)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	srv.Labels = labels
	mac, err := normalizeMACInput(body.MAC)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	srv.MAC = mac
	prov, err := parseProvisionedForm(body.ProvisionedHostname, body.ProvisionedIPCIDR, body.ProvisionedGW, body.ProvisionedDNS, body.ProvisionedNTP)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	srv.ProvisionedHostname = prov.Hostname
	srv.ProvisionedIPCIDR = prov.IPCIDR
	srv.ProvisionedGW = prov.GW
	srv.ProvisionedDNS = prov.DNS
	srv.ProvisionedNTP = prov.NTP

	if srv.Name == "" || srv.Username == "" || srv.Password == "" {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Name, username and password are required"})
		return
	}
	if !declaredIdentityPresent(srv.ChassisID, srv.Endpoint, srv.MAC) {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": errDeclaredIdentity})
		return
	}
	id, err := s.store.CreateServer(srv)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := s.store.SetServerLabels(id, labels); err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	created, _ := s.store.GetServer(id)
	var out apiServer
	if created != nil {
		out = toAPIServer(*created)
	} else {
		srv.ID = id
		out = toAPIServer(srv)
	}
	s.writeAPIJSON(w, http.StatusCreated, map[string]any{"ok": true, "id": id, "server": out})
}

func (s *Server) handleAPIServerGet(w http.ResponseWriter, r *http.Request) {
	srv, err := s.serverFromPath(r)
	if err != nil {
		s.writeAPIJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	s.backfillChassisIDFromInventory(srv)
	dataIP := ""
	if ip, _, err := s.dataIPForServer(srv); err == nil {
		dataIP = ip
	}
	var snapObj map[string]any
	if snap, err := s.store.GetSnapshot(srv.ID, "inventory"); err == nil && snap != nil {
		snapObj = map[string]any{
			"kind":       "inventory",
			"payload":    snap.Payload,
			"fetched_at": snap.FetchedAt.Local().Format("2006-01-02 15:04:05 MST"),
		}
	}
	allLabels, _ := s.store.ListLabels()
	if allLabels == nil {
		allLabels = []string{}
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"server":     toAPIServer(*srv),
		"data_ip":    dataIP,
		"snapshot":   snapObj,
		"all_labels": allLabels,
	})
}

func (s *Server) handleAPIServerUpdate(w http.ResponseWriter, r *http.Request) {
	srv, err := s.serverFromPath(r)
	if err != nil {
		s.writeAPIJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	var body apiServerUpsertBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON: " + err.Error()})
		return
	}
	srv.Name = strings.TrimSpace(body.Name)
	srv.Endpoint = strings.TrimSpace(body.Endpoint)
	srv.Username = strings.TrimSpace(body.Username)
	if body.Password != "" {
		srv.Password = body.Password
	}
	if body.Insecure != nil {
		srv.Insecure = *body.Insecure
	}
	srv.ChassisID = strings.TrimSpace(body.ChassisID)
	srv.Notes = strings.TrimSpace(body.Notes)

	labels, err := store.ParseLabelList(body.Labels)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	srv.Labels = labels
	mac, err := normalizeMACInput(body.MAC)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	srv.MAC = mac
	prov, err := parseProvisionedForm(body.ProvisionedHostname, body.ProvisionedIPCIDR, body.ProvisionedGW, body.ProvisionedDNS, body.ProvisionedNTP)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	srv.ProvisionedHostname = prov.Hostname
	srv.ProvisionedIPCIDR = prov.IPCIDR
	srv.ProvisionedGW = prov.GW
	srv.ProvisionedDNS = prov.DNS
	srv.ProvisionedNTP = prov.NTP

	if srv.Name == "" || srv.Username == "" {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "Name and username are required"})
		return
	}
	if !declaredIdentityPresent(srv.ChassisID, srv.Endpoint, srv.MAC) {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": errDeclaredIdentity})
		return
	}
	if err := s.store.UpdateServer(*srv); err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := s.store.SetServerLabels(srv.ID, labels); err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	updated, _ := s.store.GetServer(srv.ID)
	out := toAPIServer(*srv)
	if updated != nil {
		out = toAPIServer(*updated)
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{"ok": true, "server": out})
}

func (s *Server) handleAPIServersSyncDHCP(w http.ResponseWriter, _ *http.Request) {
	res := s.reconcileOOBDHCP()
	if res.Error != "" {
		s.writeAPIJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": res.Error, "result": res})
		return
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"flash":  formatSyncFlash(res),
		"result": res,
	})
}

func (s *Server) handleAPIServerSaveMAC(w http.ResponseWriter, r *http.Request) {
	srv, err := s.serverFromPath(r)
	if err != nil {
		s.writeAPIJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	var body struct {
		MAC string `json:"mac"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON"})
		return
	}
	mac, err := normalizeMACInput(body.MAC)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	srv.MAC = mac
	if err := s.store.UpdateServer(*srv); err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	msg := "iLO MAC cleared"
	if mac != "" {
		msg = "iLO MAC saved: " + mac
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{"ok": true, "flash": msg, "server": toAPIServer(*srv)})
}

func (s *Server) handleAPIServerLookupMAC(w http.ResponseWriter, r *http.Request) {
	srv, err := s.serverFromPath(r)
	if err != nil {
		s.writeAPIJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	ip, err := hostFromEndpoint(srv.Endpoint)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	mac, err := s.agent.LookupARP(ip)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	mac, err = normalizeMACInput(mac)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	srv.MAC = mac
	if err := s.store.UpdateServer(*srv); err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"flash":  "iLO MAC set to " + mac + " (from " + ip + ")",
		"server": toAPIServer(*srv),
	})
}

func (s *Server) handleAPIServerLookupChassis(w http.ResponseWriter, r *http.Request) {
	srv, err := s.serverFromPath(r)
	if err != nil {
		s.writeAPIJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	mac := strings.TrimSpace(srv.MAC)
	ip := ""
	if host, err := hostFromEndpoint(srv.Endpoint); err == nil {
		ip = host
	}
	if mac == "" && ip == "" && strings.TrimSpace(srv.ChassisID) == "" {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "need MAC, endpoint IP, or existing chassis id for LLDP lookup"})
		return
	}
	n, err := s.agent.LookupLLDP(mac, ip, srv.ChassisID)
	if err != nil && mac == "" && ip != "" {
		if resolved, aerr := s.agent.LookupARP(ip); aerr == nil {
			if hw, nerr := normalizeMACInput(resolved); nerr == nil && hw != "" {
				mac = hw
				n, err = s.agent.LookupLLDP(mac, "", "")
			}
		}
	}
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	changed, err := s.store.EnrichFromLLDP(srv, n.ChassisID, n.SrcMAC, n.MgmtAddrs)
	if err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	msg := "LLDP: no fields to update (already set)"
	if changed {
		msg = "LLDP chassis set to " + n.ChassisID
		if n.SrcMAC != "" {
			msg += " (src MAC " + n.SrcMAC + ")"
		}
	}
	updated, _ := s.store.GetServer(srv.ID)
	out := toAPIServer(*srv)
	if updated != nil {
		out = toAPIServer(*updated)
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{"ok": true, "flash": msg, "server": out})
}

// handleAPIServerSyncAction runs synchronous detail-page Redfish actions under the
// per-server lock and returns the formatted JSON payload directly.
func (s *Server) handleAPIServerSyncAction(w http.ResponseWriter, r *http.Request) {
	srv, err := s.serverFromPath(r)
	if err != nil {
		s.writeAPIJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	kind := strings.TrimSpace(r.PathValue("kind"))

	if kind == "probe" {
		if strings.TrimSpace(srv.Endpoint) == "" {
			s.writeAPIJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "set a BMC IP / Redfish endpoint first (Edit), then Probe"})
			return
		}
		var raw json.RawMessage
		err = s.withServerLock(r.Context(), srv.ID, func(ctx context.Context) error {
			var perr error
			raw, perr = s.agent.Probe(srv)
			return perr
		})
		if err != nil {
			s.writeAPIJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": "probe failed: " + err.Error()})
			return
		}
		srv.Status = store.StatusBound
		if err := s.store.UpdateServer(*srv); err != nil {
			s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		s.writeAPIJSON(w, http.StatusOK, map[string]any{
			"ok":     true,
			"flash":  "Probe OK — credentials work; server is now bound.",
			"kind":   "probe",
			"result": prettyJSONString(raw),
			"server": toAPIServer(*srv),
		})
		return
	}

	if srv.Status == store.StatusDeclared {
		s.writeAPIJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "server is still declared — Probe with credentials (or wait for OOB DHCP bind) before Redfish actions"})
		return
	}
	if strings.TrimSpace(srv.Endpoint) == "" {
		s.writeAPIJSON(w, http.StatusConflict, map[string]any{"ok": false, "error": "no BMC endpoint yet — set an IP and Probe, or wait for OOB DHCP bind"})
		return
	}

	var bodyMap map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&bodyMap)
	}

	var fn func(*store.Server) (json.RawMessage, error)
	persist := false
	switch kind {
	case "inventory":
		persist = true
		fn = func(sv *store.Server) (json.RawMessage, error) { return s.agent.Inventory(sv) }
	case "boot":
		fn = func(sv *store.Server) (json.RawMessage, error) { return s.agent.Boot(sv) }
	case "virtual-media":
		fn = func(sv *store.Server) (json.RawMessage, error) { return s.agent.VirtualMedia(sv) }
	case "reset":
		rt := ""
		if v, ok := bodyMap["reset_type"].(string); ok {
			rt = normalizeResetType(v)
		}
		if rt == "" {
			rt = "ForceRestart"
		}
		fn = func(sv *store.Server) (json.RawMessage, error) {
			return s.agent.Reset(sv, map[string]string{"reset_type": rt})
		}
	case "mount":
		imgURL := ""
		if v, ok := bodyMap["image_url"].(string); ok {
			imgURL = strings.TrimSpace(v)
		}
		if imgURL == "" {
			s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "image_url is required — pick a media file or enter a URL"})
			return
		}
		bootOnce := true
		if v, ok := bodyMap["boot_once"].(bool); ok {
			bootOnce = v
		}
		reboot := true
		if v, ok := bodyMap["reboot"].(bool); ok {
			reboot = v
		}
		payload := map[string]any{"image_url": imgURL, "boot_once": bootOnce, "reboot": reboot}
		fn = func(sv *store.Server) (json.RawMessage, error) { return s.agent.MountMedia(sv, payload) }
	case "convert-uefi":
		reboot := true
		if v, ok := bodyMap["reboot"].(bool); ok {
			reboot = v
		}
		payload := map[string]any{"reboot": reboot}
		fn = func(sv *store.Server) (json.RawMessage, error) { return s.agent.ConvertToUEFI(sv, payload) }
	default:
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "unknown action: " + kind})
		return
	}

	var raw json.RawMessage
	err = s.withServerLock(r.Context(), srv.ID, func(ctx context.Context) error {
		var aerr error
		raw, aerr = fn(srv)
		return aerr
	})
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadGateway, map[string]any{"ok": false, "error": err.Error()})
		return
	}

	formatted := prettyJSONString(raw)
	fetchedAt := ""
	warn := ""
	if persist {
		if kind == "inventory" {
			if prev, gerr := s.store.GetSnapshot(srv.ID, kind); gerr == nil && prev != nil {
				formatted = preserveClaimedNICsIntoInventory(prev.Payload, formatted)
			}
		}
		if err := s.store.SaveSnapshot(srv.ID, kind, formatted); err != nil {
			warn = "inventory ok but failed to cache: " + err.Error()
		} else {
			fetchedAt = time.Now().Local().Format("2006-01-02 15:04:05 MST")
			if kind == "inventory" {
				if _, err := s.applyChassisIDFromInventory(srv, formatted); err != nil {
					warn = "inventory cached but chassis_id update failed: " + err.Error()
				}
				if err := s.store.RefreshHardwareFactsFromInventory(srv.ID, formatted); err != nil {
					warn = "inventory cached but hardware facts update failed: " + err.Error()
				}
			}
		}
	}
	updated, _ := s.store.GetServer(srv.ID)
	outSrv := toAPIServer(*srv)
	if updated != nil {
		outSrv = toAPIServer(*updated)
	}
	resp := map[string]any{
		"ok":         true,
		"kind":       kind,
		"result":     formatted,
		"fetched_at": fetchedAt,
		"server":     outSrv,
	}
	if warn != "" {
		resp["warning"] = warn
	}
	s.writeAPIJSON(w, http.StatusOK, resp)
}

func prettyJSONString(raw json.RawMessage) string {
	formatted := string(raw)
	var parsed any
	if err := json.Unmarshal(raw, &parsed); err == nil {
		if pretty, err := json.MarshalIndent(parsed, "", "  "); err == nil {
			return string(pretty)
		}
	}
	return formatted
}

// --- Storage / SoftRAID / Deploy meta bootstrap endpoints ---

func (s *Server) handleAPIStorageMeta(w http.ResponseWriter, r *http.Request) {
	ids, err := parseStorageIDs(r)
	if err != nil || len(ids) == 0 {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "need server id(s)"})
		return
	}
	type srvMeta struct {
		ID          int64                        `json:"id"`
		Name        string                       `json:"name"`
		Family      string                       `json:"family"`
		Tool        string                       `json:"tool"`
		Model       string                       `json:"model"`
		Slot        int                          `json:"slot"`
		Controllers []storage.DetectedController `json:"controllers,omitempty"`
		DataIP      string                       `json:"data_ip"`
		OK          bool                         `json:"ok"`
		Labels      []string                     `json:"labels,omitempty"`
	}
	metas := make([]srvMeta, 0, len(ids))
	for _, id := range ids {
		srv, err := s.store.GetServer(id)
		if err != nil {
			s.writeAPIJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		d, _ := s.loadDetect(id)
		ip := ""
		if hip, _, e := s.dataIPForServer(srv); e == nil {
			ip = hip
		}
		metas = append(metas, srvMeta{
			ID: srv.ID, Name: srv.Name, Family: string(d.Family), Tool: d.Tool,
			Model: d.Model, Slot: d.Slot, Controllers: d.Controllers, DataIP: ip, Labels: srv.Labels,
			OK: d.OK && d.Family != "" && d.Family != storage.FamilyUnknown && d.Family != storage.FamilyNone,
		})
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{"ok": true, "ids": ids, "meta": metas})
}

func (s *Server) handleAPISoftRAIDMeta(w http.ResponseWriter, r *http.Request) {
	ids, err := parseStorageIDs(r)
	if err != nil || len(ids) == 0 {
		servers, lerr := s.store.ListServers()
		if lerr != nil {
			s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": lerr.Error()})
			return
		}
		ids = make([]int64, 0, len(servers))
		for _, srv := range servers {
			ids = append(ids, srv.ID)
		}
		if len(ids) == 0 {
			s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "no servers in inventory — add a server first"})
			return
		}
	}
	type srvMeta struct {
		ID     int64    `json:"id"`
		Name   string   `json:"name"`
		DataIP string   `json:"data_ip"`
		OK     bool     `json:"ok"`
		Tool   string   `json:"tool"`
		Labels []string `json:"labels,omitempty"`
	}
	metas := make([]srvMeta, 0, len(ids))
	for _, id := range ids {
		srv, err := s.store.GetServer(id)
		if err != nil {
			s.writeAPIJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		top, _ := s.loadSoftRAID(id)
		ip := ""
		if hip, _, e := s.dataIPForServer(srv); e == nil {
			ip = hip
		}
		metas = append(metas, srvMeta{
			ID: srv.ID, Name: srv.Name, DataIP: ip, Labels: srv.Labels,
			OK: top.OK, Tool: top.Tool,
		})
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"ids":    ids,
		"meta":   metas,
		"levels": softraid.SupportedLevels,
	})
}

func (s *Server) handleAPIDeployMeta(w http.ResponseWriter, r *http.Request) {
	ids, err := parseStorageIDs(r)
	if err != nil || len(ids) == 0 {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "need server id(s)"})
		return
	}
	type srvMeta struct {
		ID                  int64    `json:"id"`
		Name                string   `json:"name"`
		Fingerprint         string   `json:"fingerprint"`
		BatchFingerprint    string   `json:"batch_fingerprint"`
		Mode                string   `json:"mode"`
		Family              string   `json:"family"`
		OK                  bool     `json:"ok"`
		TargetHint          string   `json:"target_hint"`
		DataIP              string   `json:"data_ip"`
		Labels              []string `json:"labels,omitempty"`
		ProvisionedHostname string   `json:"provisioned_hostname,omitempty"`
		ProvisionedIPCIDR   string   `json:"provisioned_ip_cidr,omitempty"`
		ProvisionedGW       string   `json:"provisioned_gw,omitempty"`
		ProvisionedDNS      string   `json:"provisioned_dns,omitempty"`
		ProvisionedNTP      string   `json:"provisioned_ntp,omitempty"`
	}
	metas := make([]srvMeta, 0, len(ids))
	for _, id := range ids {
		srv, err := s.store.GetServer(id)
		if err != nil {
			s.writeAPIJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		lay, _ := s.loadLayout(id)
		hint := ""
		for _, t := range lay.Targets {
			if (t.Source == "array" || t.Source == "md") && strings.TrimSpace(t.Device) != "" {
				hint = t.Device
				break
			}
		}
		if hint == "" {
			for _, t := range lay.Targets {
				if strings.TrimSpace(t.Device) != "" {
					hint = t.Device
					break
				}
			}
		}
		ip := ""
		if hip, _, e := s.dataIPForServer(srv); e == nil {
			ip = hip
		}
		batchFP := lay.BatchFingerprint
		if batchFP == "" {
			batchFP = lay.Fingerprint
		}
		metas = append(metas, srvMeta{
			ID: srv.ID, Name: srv.Name, Fingerprint: lay.Fingerprint,
			BatchFingerprint: batchFP,
			Mode: lay.Mode, Family: string(lay.Family), OK: lay.OK || lay.Fingerprint != "",
			TargetHint: hint, DataIP: ip, Labels: srv.Labels,
			ProvisionedHostname: srv.ProvisionedHostname,
			ProvisionedIPCIDR:   srv.ProvisionedIPCIDR,
			ProvisionedGW:       srv.ProvisionedGW,
			ProvisionedDNS:      srv.ProvisionedDNS,
			ProvisionedNTP:      srv.ProvisionedNTP,
		})
	}
	type apiMediaFile struct {
		Path      string `json:"path"`
		SizeHuman string `json:"size_human"`
		URL       string `json:"url"`
	}
	mediaFiles := []apiMediaFile{}
	var mediaBase, mediaNote, mediaErr string
	if s.dataMedia != nil {
		cat, err := s.dataMedia.ListCatalog()
		if err != nil {
			mediaErr = err.Error()
		} else {
			mediaBase = cat.BaseURL
			mediaNote = cat.Note
			for _, f := range cat.Files {
				u := ""
				if mediaBase != "" {
					u = strings.TrimRight(mediaBase, "/") + "/" + f.Path
				}
				mediaFiles = append(mediaFiles, apiMediaFile{
					Path: f.Path, SizeHuman: formatByteSize(f.Size), URL: u,
				})
			}
		}
		if !s.dataMedia.Status().Running && mediaNote == "" {
			mediaNote = "Data media server is not running — enable it under Settings"
		}
	} else {
		mediaErr = "data media not wired"
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"ids":            ids,
		"meta":           metas,
		"media_files":    mediaFiles,
		"media_base_url": mediaBase,
		"media_note":     mediaNote,
		"media_error":    mediaErr,
	})
}

// --- Import (CSV + NetBox) JSON APIs ---

type apiNetBoxSettings struct {
	BaseURL            string               `json:"base_url"`
	HasToken           bool                 `json:"has_token"`
	Insecure           bool                 `json:"insecure"`
	DefaultBMCUsername string               `json:"default_bmc_username"`
	HasBMCPassword     bool                 `json:"has_bmc_password"`
	FilterSite         string               `json:"filter_site"`
	FilterTag          string               `json:"filter_tag"`
	FilterRole         string               `json:"filter_role"`
	FilterStatus       string               `json:"filter_status"`
	FieldMap           store.NetBoxFieldMap `json:"field_map"`
}

func toAPINetBoxSettings(nb store.NetBoxImportSettings) apiNetBoxSettings {
	return apiNetBoxSettings{
		BaseURL:            nb.BaseURL,
		HasToken:           strings.TrimSpace(nb.Token) != "",
		Insecure:           nb.Insecure,
		DefaultBMCUsername: nb.DefaultBMCUsername,
		HasBMCPassword:     nb.DefaultBMCPassword != "",
		FilterSite:         nb.FilterSite,
		FilterTag:          nb.FilterTag,
		FilterRole:         nb.FilterRole,
		FilterStatus:       nb.FilterStatus,
		FieldMap:           nb.FieldMap,
	}
}

type apiImportResult struct {
	Created int `json:"created"`
	Updated int `json:"updated"`
	RowErrs []struct {
		Line int    `json:"line"`
		Err  string `json:"err"`
	} `json:"row_errs"`
}

func toAPIImportResult(r csvImportResult) apiImportResult {
	out := apiImportResult{Created: r.Created, Updated: r.Updated}
	for _, e := range r.RowErrs {
		out.RowErrs = append(out.RowErrs, struct {
			Line int    `json:"line"`
			Err  string `json:"err"`
		}{Line: e.Line, Err: e.Err})
	}
	if out.RowErrs == nil {
		out.RowErrs = []struct {
			Line int    `json:"line"`
			Err  string `json:"err"`
		}{}
	}
	return out
}

func (s *Server) handleAPIImportGet(w http.ResponseWriter, _ *http.Request) {
	sources := make([]map[string]string, 0, len(netBoxSourceOptions))
	for _, opt := range netBoxSourceOptions {
		sources = append(sources, map[string]string{"value": opt.Value, "label": opt.Label})
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"csv_sample":     csvSample,
		"netbox":         toAPINetBoxSettings(s.loadNetBoxSettings()),
		"netbox_sources": sources,
	})
}

func (s *Server) handleAPIImportCSV(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid upload: " + err.Error()})
		return
	}
	file, _, err := r.FormFile("csv")
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "choose a CSV file"})
		return
	}
	defer file.Close()

	rows, parseRes := parseServersCSV(file)
	if parseRes.ParseErr != "" {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{
			"ok": false, "error": parseRes.ParseErr, "result": toAPIImportResult(parseRes),
		})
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
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{
			"ok": false, "error": "no rows imported", "result": toAPIImportResult(applyRes),
		})
		return
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok": true, "flash": flash, "result": toAPIImportResult(applyRes),
	})
}

type apiNetBoxBody struct {
	BaseURL            string               `json:"base_url"`
	Token              string               `json:"token"`
	Insecure           bool                 `json:"insecure"`
	DefaultBMCUsername string               `json:"default_bmc_username"`
	DefaultBMCPassword string               `json:"default_bmc_password"`
	FilterSite         string               `json:"filter_site"`
	FilterTag          string               `json:"filter_tag"`
	FilterRole         string               `json:"filter_role"`
	FilterStatus       string               `json:"filter_status"`
	FieldMap           store.NetBoxFieldMap `json:"field_map"`
}

func (s *Server) decodeNetBoxJSON(r *http.Request) (store.NetBoxImportSettings, error) {
	var body apiNetBoxBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		return store.NetBoxImportSettings{}, fmt.Errorf("invalid JSON: %w", err)
	}
	prev := s.loadNetBoxSettings()
	nb := store.NetBoxImportSettings{
		BaseURL:            body.BaseURL,
		Token:              body.Token,
		Insecure:           body.Insecure,
		DefaultBMCUsername: body.DefaultBMCUsername,
		DefaultBMCPassword: body.DefaultBMCPassword,
		FilterSite:         body.FilterSite,
		FilterTag:          body.FilterTag,
		FilterRole:         body.FilterRole,
		FilterStatus:       body.FilterStatus,
		FieldMap:           body.FieldMap,
	}
	if strings.TrimSpace(nb.Token) == "" {
		nb.Token = prev.Token
	}
	if strings.TrimSpace(nb.DefaultBMCPassword) == "" {
		nb.DefaultBMCPassword = prev.DefaultBMCPassword
	}
	return nb.Normalize(), nil
}

func (s *Server) handleAPINetBoxSave(w http.ResponseWriter, r *http.Request) {
	nb, err := s.decodeNetBoxJSON(r)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := s.store.SaveNetBoxImportSettings(nb); err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok": true, "flash": "NetBox settings saved.", "netbox": toAPINetBoxSettings(nb),
	})
}

func (s *Server) handleAPINetBoxImport(w http.ResponseWriter, r *http.Request) {
	nb, err := s.decodeNetBoxJSON(r)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	_ = s.store.SaveNetBoxImportSettings(nb)

	if strings.TrimSpace(nb.BaseURL) == "" || strings.TrimSpace(nb.Token) == "" {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{
			"ok": false, "error": "NetBox URL and API token are required", "netbox": toAPINetBoxSettings(nb),
		})
		return
	}
	if nb.DefaultBMCUsername == "" || nb.DefaultBMCPassword == "" {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{
			"ok": false, "error": "default BMC username and password are required (NetBox has no BMC secrets)", "netbox": toAPINetBoxSettings(nb),
		})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()

	rows, fetchErrs, err := s.fetchNetBoxImportRows(ctx, nb)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadGateway, map[string]any{
			"ok": false, "error": err.Error(), "netbox": toAPINetBoxSettings(nb),
		})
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
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{
			"ok": false, "error": "no devices imported", "result": toAPIImportResult(applyRes), "netbox": toAPINetBoxSettings(nb),
		})
		return
	}
	if applyRes.Created+applyRes.Updated == 0 && len(rows) == 0 {
		s.writeAPIJSON(w, http.StatusOK, map[string]any{
			"ok": false, "error": "NetBox returned no devices for these filters", "result": toAPIImportResult(applyRes), "netbox": toAPINetBoxSettings(nb),
		})
		return
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok": true, "flash": flash, "result": toAPIImportResult(applyRes), "netbox": toAPINetBoxSettings(nb),
	})
}

// --- OOB & Data DHCP JSON APIs ---

type apiDHCPFormBody struct {
	Enabled        bool                     `json:"enabled"`
	Interface      string                   `json:"interface"`
	Listen         string                   `json:"listen"`
	ServerIP       string                   `json:"server_ip"`
	Subnet         string                   `json:"subnet"`
	RangeStart     string                   `json:"range_start"`
	RangeEnd       string                   `json:"range_end"`
	Gateway        string                   `json:"gateway"`
	DNS            string                   `json:"dns"`
	LeaseTime      string                   `json:"lease_time"`
	NextServer     string                   `json:"next_server"`
	BootFile       string                   `json:"boot_file"`
	AllowAll       bool                     `json:"allow_all"`
	AllowMACKnown  []string                 `json:"allow_mac_known"`
	AllowMACsExtra string                   `json:"allow_macs_extra"`
	DenyMACs       string                   `json:"deny_macs"`
	Reservations   string                   `json:"reservations"`
	ReservePairs   []copper_dhcp.Reservation `json:"reserve_pairs"`
}

func dhcpConfigFromAPIBody(b apiDHCPFormBody, withPXE bool) copper_dhcp.Config {
	cfg, _, _ := parseDHCPAPIBodyLoose(b, withPXE)
	return cfg
}

// parseDHCPAPIBody validates and parses OOB/Data DHCP form input.
// Unlike the old silent-skip parser, any malformed MAC rule or reservation line
// returns a clear error so user input is never silently wiped on save.
// Textarea entries are also returned in extras so they remain visible in the
// "Additional allow MACs" and "Additional reservations" boxes even after a MAC
// gets a lease or enters inventory.
func parseDHCPAPIBody(b apiDHCPFormBody, withPXE bool) (copper_dhcp.Config, store.DHCPFormExtras, error) {
	cfg := copper_dhcp.Config{
		Enabled:    b.Enabled,
		Interface:  strings.TrimSpace(b.Interface),
		Listen:     strings.TrimSpace(b.Listen),
		ServerIP:   strings.TrimSpace(b.ServerIP),
		SubnetCIDR: strings.TrimSpace(b.Subnet),
		RangeStart: strings.TrimSpace(b.RangeStart),
		RangeEnd:   strings.TrimSpace(b.RangeEnd),
		Gateway:    strings.TrimSpace(b.Gateway),
		LeaseTime:  strings.TrimSpace(b.LeaseTime),
		AllowAll:   b.AllowAll,
	}
	if withPXE {
		cfg.NextServer = strings.TrimSpace(b.NextServer)
		cfg.BootFile = strings.TrimSpace(b.BootFile)
	}
	for _, part := range strings.Split(b.DNS, ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			cfg.DNS = append(cfg.DNS, part)
		}
	}

	var extras store.DHCPFormExtras
	seenAllow := map[string]struct{}{}
	addAllow := func(val string) {
		key := strings.ToLower(val)
		if _, ok := seenAllow[key]; ok {
			return
		}
		seenAllow[key] = struct{}{}
		cfg.AllowMACs = append(cfg.AllowMACs, val)
	}

	for _, m := range b.AllowMACKnown {
		mac, err := normalizeMACInput(m)
		if err != nil || mac == "" {
			continue
		}
		addAllow(mac)
	}

	seenExtraAllow := map[string]struct{}{}
	for _, raw := range splitLines(b.AllowMACsExtra) {
		canon, _, err := copper_dhcp.NormalizeMACRule(raw)
		if err != nil {
			return cfg, extras, fmt.Errorf("additional allow MACs: %w", err)
		}
		key := strings.ToLower(canon)
		if _, dup := seenExtraAllow[key]; !dup {
			seenExtraAllow[key] = struct{}{}
			extras.AllowMACs = append(extras.AllowMACs, canon)
		}
		addAllow(canon)
	}

	seenDeny := map[string]struct{}{}
	for _, raw := range splitLines(b.DenyMACs) {
		canon, _, err := copper_dhcp.NormalizeMACRule(raw)
		if err != nil {
			return cfg, extras, fmt.Errorf("deny MACs: %w", err)
		}
		key := strings.ToLower(canon)
		if _, dup := seenDeny[key]; dup {
			continue
		}
		seenDeny[key] = struct{}{}
		cfg.DenyMACs = append(cfg.DenyMACs, canon)
	}

	// Parse explicit textarea reservations FIRST so user edits in the
	// "Additional reservations" / "Reservations" box always win over inline pairs.
	seenRes := map[string]struct{}{}
	for _, line := range splitLines(b.Reservations) {
		macRaw, ipRaw, ok := strings.Cut(line, ",")
		if !ok {
			return cfg, extras, fmt.Errorf("reservations: %q must be formatted as mac,ip", line)
		}
		mac, err := normalizeMACInput(macRaw)
		if err != nil || mac == "" {
			return cfg, extras, fmt.Errorf("reservations: invalid MAC in %q", line)
		}
		ipStr := strings.TrimSpace(ipRaw)
		ip := net.ParseIP(ipStr)
		if ip == nil || ip.To4() == nil {
			return cfg, extras, fmt.Errorf("reservations: invalid IPv4 %q for %s", ipStr, mac)
		}
		ipCanon := ip.To4().String()
		key := strings.ToLower(mac)
		if _, dup := seenRes[key]; dup {
			continue
		}
		seenRes[key] = struct{}{}
		r := copper_dhcp.Reservation{MAC: mac, IP: ipCanon}
		extras.Reservations = append(extras.Reservations, r)
		cfg.Reservations = append(cfg.Reservations, r)
	}

	if withPXE {
		for _, rp := range b.ReservePairs {
			ipStr := strings.TrimSpace(rp.IP)
			if ipStr == "" {
				continue
			}
			mac, err := normalizeMACInput(rp.MAC)
			if err != nil || mac == "" {
				return cfg, extras, fmt.Errorf("reservations: invalid MAC %q", rp.MAC)
			}
			ip := net.ParseIP(ipStr)
			if ip == nil || ip.To4() == nil {
				return cfg, extras, fmt.Errorf("reservations: invalid IPv4 %q for %s", ipStr, mac)
			}
			ipCanon := ip.To4().String()
			key := strings.ToLower(mac)
			if _, dup := seenRes[key]; dup {
				continue
			}
			seenRes[key] = struct{}{}
			cfg.Reservations = append(cfg.Reservations, copper_dhcp.Reservation{MAC: mac, IP: ipCanon})
		}
	}

	return cfg, extras, nil
}

// parseDHCPAPIBodyLoose preserves raw invalid lines for callers/tests that delegate
// validation directly to cfg.Normalize().
func parseDHCPAPIBodyLoose(b apiDHCPFormBody, withPXE bool) (copper_dhcp.Config, store.DHCPFormExtras, error) {
	cfg, extras, err := parseDHCPAPIBody(b, withPXE)
	if err == nil {
		return cfg, extras, nil
	}
	// Fallback: keep raw lines so cfg.Normalize() surfaces the error.
	cfg = copper_dhcp.Config{
		Enabled:    b.Enabled,
		Interface:  strings.TrimSpace(b.Interface),
		Listen:     strings.TrimSpace(b.Listen),
		ServerIP:   strings.TrimSpace(b.ServerIP),
		SubnetCIDR: strings.TrimSpace(b.Subnet),
		RangeStart: strings.TrimSpace(b.RangeStart),
		RangeEnd:   strings.TrimSpace(b.RangeEnd),
		Gateway:    strings.TrimSpace(b.Gateway),
		LeaseTime:  strings.TrimSpace(b.LeaseTime),
		AllowAll:   b.AllowAll,
	}
	if withPXE {
		cfg.NextServer = strings.TrimSpace(b.NextServer)
		cfg.BootFile = strings.TrimSpace(b.BootFile)
	}
	for _, m := range b.AllowMACKnown {
		if mac, merr := normalizeMACInput(m); merr == nil && mac != "" {
			cfg.AllowMACs = append(cfg.AllowMACs, mac)
		}
	}
	for _, raw := range splitLines(b.AllowMACsExtra) {
		if canon, _, merr := copper_dhcp.NormalizeMACRule(raw); merr == nil {
			cfg.AllowMACs = append(cfg.AllowMACs, canon)
		} else {
			cfg.AllowMACs = append(cfg.AllowMACs, raw)
		}
	}
	for _, raw := range splitLines(b.DenyMACs) {
		if canon, _, merr := copper_dhcp.NormalizeMACRule(raw); merr == nil {
			cfg.DenyMACs = append(cfg.DenyMACs, canon)
		} else {
			cfg.DenyMACs = append(cfg.DenyMACs, raw)
		}
	}
	for _, line := range splitLines(b.Reservations) {
		if macRaw, ipRaw, ok := strings.Cut(line, ","); ok {
			cfg.Reservations = append(cfg.Reservations, copper_dhcp.Reservation{MAC: strings.TrimSpace(macRaw), IP: strings.TrimSpace(ipRaw)})
		}
	}
	return cfg, extras, err
}

func (s *Server) oobDHCPPayload() map[string]any {
	d := s.dhcpPageData("")
	s.fillAgentMeta(&d)
	known := make([]map[string]any, 0, len(d.KnownMACs))
	for _, k := range d.KnownMACs {
		known = append(known, map[string]any{
			"name": k.Name, "mac": k.MAC, "selected": k.Selected,
		})
	}
	leases := d.Leases
	if leases == nil {
		leases = []leaseRow{}
	}
	return map[string]any{
		"ok":                true,
		"dhcp":              d.DHCP,
		"dhcp_role":         d.DHCPRole,
		"dhcp_running":      d.DHCPRunning,
		"agent_error":       d.AgentError,
		"agent_watch_note":  d.AgentWatchNote,
		"dns_joined":        d.DNSJoined,
		"allow_macs_text":   d.AllowMACsText,
		"deny_macs_text":    d.DenyMACsText,
		"reservations_text": d.ReservationsText,
		"known_macs":        known,
		"leases":            leases,
		"agent_mode":        d.AgentMode,
		"agent_last_seen":   d.AgentLastSeen,
	}
}

func (s *Server) handleAPIDHCPOOBGet(w http.ResponseWriter, _ *http.Request) {
	s.writeAPIJSON(w, http.StatusOK, s.oobDHCPPayload())
}

func (s *Server) handleAPIDHCPOOBSave(w http.ResponseWriter, r *http.Request) {
	var body apiDHCPFormBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "saved": false, "error": "invalid JSON: " + err.Error()})
		return
	}
	cfg, extras, err := parseDHCPAPIBody(body, false)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "saved": false, "error": err.Error()})
		return
	}
	cfg.NextServer = ""
	cfg.BootFile = ""
	if cfg.Enabled {
		if _, err := cfg.Normalize(); err != nil {
			s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "saved": false, "error": err.Error()})
			return
		}
	}
	if err := s.store.SaveAgentDHCPConfig(cfg); err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "saved": false, "error": err.Error()})
		return
	}
	if err := s.store.SaveAgentDHCPExtras(extras); err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "saved": false, "error": err.Error()})
		return
	}
	if err := s.pushDHCP(cfg); err != nil {
		out := s.oobDHCPPayload()
		out["ok"] = false
		out["saved"] = true
		out["error"] = err.Error()
		s.writeAPIJSON(w, http.StatusBadGateway, out)
		return
	}
	out := s.oobDHCPPayload()
	out["saved"] = true
	out["flash"] = "Saved and pushed to agent"
	s.writeAPIJSON(w, http.StatusOK, out)
}

func (s *Server) handleAPIDHCPOOBPush(w http.ResponseWriter, _ *http.Request) {
	cfg, err := s.store.GetAgentDHCPConfig()
	if err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := s.pushDHCP(cfg); err != nil {
		out := s.oobDHCPPayload()
		out["ok"] = false
		out["error"] = err.Error()
		s.writeAPIJSON(w, http.StatusBadGateway, out)
		return
	}
	out := s.oobDHCPPayload()
	out["flash"] = "Pushed to agent"
	s.writeAPIJSON(w, http.StatusOK, out)
}

func (s *Server) handleAPIDHCPOOBSync(w http.ResponseWriter, _ *http.Request) {
	res := s.reconcileOOBDHCP()
	out := s.oobDHCPPayload()
	if res.Error != "" {
		out["ok"] = false
		out["error"] = res.Error
		s.writeAPIJSON(w, http.StatusBadGateway, out)
		return
	}
	out["flash"] = formatSyncFlash(res)
	s.writeAPIJSON(w, http.StatusOK, out)
}

func (s *Server) dataDHCPPayload() map[string]any {
	d := s.dataDHCPPageData("")
	groups := make([]map[string]any, 0, len(d.HostServers))
	for _, g := range d.HostServers {
		nics := make([]map[string]any, 0, len(g.NICs))
		for _, n := range g.NICs {
			nics = append(nics, map[string]any{
				"mac":        n.MAC,
				"nic":        n.NIC,
				"selected":   n.Selected,
				"reserve_ip": n.ReserveIP,
				"lease_ip":   n.LeaseIP,
				"has_lease":  n.HasLease,
			})
		}
		groups = append(groups, map[string]any{
			"id":            g.ID,
			"name":          g.Name,
			"hardware":      g.Hardware,
			"nics":          nics,
			"nic_count":     g.NICCount,
			"allowed_count": g.AllowedCount,
			"lease_count":   g.LeaseCount,
			"lease_summary": g.LeaseSummary,
			"open":          g.Open,
			"has_lease":     g.HasLease,
		})
	}
	leases := d.Leases
	if leases == nil {
		leases = []leaseRow{}
	}
	servers := []map[string]any{}
	if list, err := s.store.ListServers(); err == nil {
		for _, srv := range list {
			servers = append(servers, map[string]any{"id": srv.ID, "name": srv.Name})
		}
	}
	return map[string]any{
		"ok":                  true,
		"dhcp":                d.DHCP,
		"dhcp_running":        d.DHCPRunning,
		"dns_joined":          d.DNSJoined,
		"allow_macs_text":     d.AllowMACsText,
		"deny_macs_text":      d.DenyMACsText,
		"reservations_text":   d.ReservationsText,
		"leases":              leases,
		"servers":             servers,
		"host_servers":        groups,
		"host_nic_count":      d.HostNICCount,
		"host_bound_count":    d.HostBoundCount,
		"agent_watch_seconds": d.BatchRuntime.AgentWatchSeconds,
	}
}

func (s *Server) handleAPIDHCPDataGet(w http.ResponseWriter, _ *http.Request) {
	s.writeAPIJSON(w, http.StatusOK, s.dataDHCPPayload())
}

func (s *Server) handleAPIDHCPDataSave(w http.ResponseWriter, r *http.Request) {
	var body apiDHCPFormBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 2<<20)).Decode(&body); err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "saved": false, "error": "invalid JSON: " + err.Error()})
		return
	}
	cfg, extras, err := parseDHCPAPIBody(body, true)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "saved": false, "error": err.Error()})
		return
	}
	if cfg.Enabled {
		if _, err := cfg.Normalize(); err != nil {
			s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "saved": false, "error": err.Error()})
			return
		}
	}
	if err := s.store.SaveLocalDHCPConfig(cfg); err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "saved": false, "error": err.Error()})
		return
	}
	if err := s.store.SaveLocalDHCPExtras(extras); err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "saved": false, "error": err.Error()})
		return
	}
	if err := s.applyLocalDHCP(cfg); err != nil {
		out := s.dataDHCPPayload()
		out["ok"] = false
		out["saved"] = true
		out["error"] = err.Error()
		s.writeAPIJSON(w, http.StatusConflict, out)
		return
	}
	out := s.dataDHCPPayload()
	out["saved"] = true
	out["flash"] = "Saved and applied on this host"
	s.writeAPIJSON(w, http.StatusOK, out)
}

func (s *Server) handleAPIDHCPDataApply(w http.ResponseWriter, _ *http.Request) {
	cfg, err := s.store.GetLocalDHCPConfig()
	if err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := s.applyLocalDHCP(cfg); err != nil {
		out := s.dataDHCPPayload()
		out["ok"] = false
		out["error"] = err.Error()
		s.writeAPIJSON(w, http.StatusConflict, out)
		return
	}
	out := s.dataDHCPPayload()
	out["flash"] = "Applied on this host"
	s.writeAPIJSON(w, http.StatusOK, out)
}

// --- Settings & Purge JSON APIs ---

func (s *Server) settingsPayload() map[string]any {
	rt, err := s.store.GetBatchRuntime()
	if err != nil {
		rt = store.DefaultBatchRuntime()
	}
	live, err := s.store.GetLiveOSSSH()
	if err != nil {
		live = store.DefaultLiveOSSSH()
	}
	dm, err := s.store.GetDataMedia()
	if err != nil {
		dm = store.DefaultDataMedia()
	}
	sess, err := s.store.GetSessionSettings()
	if err != nil {
		sess = store.DefaultSessionSettings()
	}
	return map[string]any{
		"ok":            true,
		"batch_runtime": rt,
		"live_os_ssh": map[string]any{
			"username":     live.Username,
			"port":         live.Port,
			"has_password": live.Password != "",
		},
		"data_media": dm,
		"session":    sess,
	}
}

func (s *Server) handleAPISettingsGet(w http.ResponseWriter, _ *http.Request) {
	s.writeAPIJSON(w, http.StatusOK, s.settingsPayload())
}

func (s *Server) handleAPISettingsSave(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionTimeoutHours int    `json:"session_timeout_hours"`
		LiveOSUsername      string `json:"live_os_username"`
		LiveOSPassword      string `json:"live_os_password"`
		LiveOSPort          int    `json:"live_os_port"`
		DataMediaEnabled    bool   `json:"data_media_enabled"`
		DataMediaPort       int    `json:"data_media_port"`
		DataMediaFolder     string `json:"data_media_folder"`
		DataMediaBind       string `json:"data_media_bind"`
		Executors           int    `json:"executors"`
		AgentWatchSeconds   int    `json:"agent_watch_seconds"`
		TimeoutInventory    int    `json:"timeout_inventory"`
		TimeoutReboot       int    `json:"timeout_reboot"`
		TimeoutMount        int    `json:"timeout_mount"`
		TimeoutProbe        int    `json:"timeout_probe"`
		TimeoutDelete       int    `json:"timeout_delete"`
		TimeoutDetect       int    `json:"timeout_detect"`
		TimeoutProvision    int    `json:"timeout_provision"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 256<<10)).Decode(&body); err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON: " + err.Error()})
		return
	}

	rt := store.DefaultBatchRuntime()
	if body.Executors != 0 {
		rt.Executors = body.Executors
	}
	if body.AgentWatchSeconds != 0 {
		rt.AgentWatchSeconds = body.AgentWatchSeconds
	}
	if body.TimeoutInventory != 0 {
		rt.Timeouts.Inventory = body.TimeoutInventory
	}
	if body.TimeoutReboot != 0 {
		rt.Timeouts.Reboot = body.TimeoutReboot
	}
	if body.TimeoutMount != 0 {
		rt.Timeouts.Mount = body.TimeoutMount
	}
	if body.TimeoutProbe != 0 {
		rt.Timeouts.Probe = body.TimeoutProbe
	}
	if body.TimeoutDelete != 0 {
		rt.Timeouts.Delete = body.TimeoutDelete
	}
	if body.TimeoutDetect != 0 {
		rt.Timeouts.Detect = body.TimeoutDetect
	}
	if body.TimeoutProvision != 0 {
		rt.Timeouts.Provision = body.TimeoutProvision
	}
	rt = rt.Normalize()

	sess := store.DefaultSessionSettings()
	if body.SessionTimeoutHours != 0 {
		sess.TimeoutHours = body.SessionTimeoutHours
	}
	sess = sess.Normalize()

	live := store.LiveOSSSH{
		Username: body.LiveOSUsername,
		Password: body.LiveOSPassword,
		Port:     body.LiveOSPort,
	}
	if live.Password == "" {
		prev, _ := s.store.GetLiveOSSSH()
		live.Password = prev.Password
	}
	live = live.Normalize()

	dm := store.DataMedia{
		Enabled: body.DataMediaEnabled,
		Port:    body.DataMediaPort,
		Folder:  body.DataMediaFolder,
		Bind:    body.DataMediaBind,
	}
	dm = dm.Normalize()

	if err := s.store.SaveBatchRuntime(rt); err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := s.store.SaveSessionSettings(sess); err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := s.store.SaveLiveOSSSH(live); err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if err := s.store.SaveDataMedia(dm); err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if s.dataMedia != nil {
		if saved, err := s.store.GetLocalDHCPConfig(); err == nil && saved.Interface != "" {
			s.dataMedia.SetIfaceHint(saved.Interface)
		}
		if err := s.dataMedia.Apply(datamedia.Config{
			Enabled: dm.Enabled, Port: dm.Port, Folder: dm.Folder, Bind: dm.Bind,
		}); err != nil {
			out := s.settingsPayload()
			out["ok"] = false
			out["error"] = "Settings saved, but data media server failed to start: " + err.Error()
			s.writeAPIJSON(w, http.StatusConflict, out)
			return
		}
	}

	s.issueSessionCookie(w)
	out := s.settingsPayload()
	out["flash"] = "Settings saved"
	s.writeAPIJSON(w, http.StatusOK, out)
}

func (s *Server) handleAPISettingsPurge(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Confirm string `json:"confirm"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "invalid JSON"})
		return
	}
	if !strings.EqualFold(strings.TrimSpace(body.Confirm), purgeConfirmPhrase) {
		s.writeAPIJSON(w, http.StatusBadRequest, map[string]any{
			"ok": false, "error": "Type PURGE in the confirm box to wipe inventory and DHCP data",
		})
		return
	}

	notes := []string{}
	if s.localDHCP != nil {
		disabled := copper_dhcp.Config{Enabled: false}
		if err := s.localDHCP.Apply(disabled); err != nil {
			notes = append(notes, "data DHCP stop: "+err.Error())
		} else {
			notes = append(notes, "data DHCP stopped")
		}
		if err := s.localDHCP.ClearLeases(); err != nil {
			notes = append(notes, "data DHCP leases: "+err.Error())
		} else {
			notes = append(notes, "data DHCP leases cleared")
		}
	}

	notes = append(notes, s.purgeAgentOOBDHCP()...)

	if err := s.store.PurgeInventoryAndDHCP(); err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, map[string]any{
			"ok": false, "error": "Database purge failed: " + err.Error() + " (" + strings.Join(notes, "; ") + ")",
		})
		return
	}
	notes = append(notes, "control-plane DB purged (servers, labels, snapshots, jobs, DHCP policies/leases, agent poll cache/commands)")

	if s.jobs != nil {
		s.jobs.PurgeMemory()
		notes = append(notes, "in-memory jobs cleared")
	}
	s.claimTakenMu.Lock()
	s.claimTakenByIP = map[int64]string{}
	s.claimTakenMu.Unlock()

	s.writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":    true,
		"flash": "Purge complete. " + strings.Join(notes, "; "),
		"notes": notes,
	})
}
