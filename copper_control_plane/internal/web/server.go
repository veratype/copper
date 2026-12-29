package web

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"copper_control_plane/internal/activity"
	"copper_control_plane/internal/agent"
	"copper_control_plane/internal/config"
	"copper_control_plane/internal/datamedia"
	"copper_control_plane/internal/jobs"
	"copper_control_plane/internal/store"

	"copper_dhcp"
)

type Server struct {
	cfg       *config.Config
	store     *store.Store
	agent     *agent.Client
	localDHCP *copper_dhcp.Manager // data-plane DHCP running in this process
	localAct  *activity.Buffer     // local (data DHCP) activity ring
	dataMedia *datamedia.Manager   // data-plane cloud-image / ISO HTTP server
	jobs      *jobs.Registry
	staticFS  fs.FS
	staticVer string // short hash of static assets for cache-busting ?v=
	indexHTML []byte // pre-rendered single-page application shell
	watch     agentWatchState

	// claimMatchMu serializes matchLiveHostToServer + markClaimTaken across
	// concurrent Resolve jobs (ServerID=0) so two leases cannot race onto the same host.
	claimMatchMu sync.Mutex

	// claimTakenMu guards claimTakenByIP: serverID → lease IP that already
	// claimed that baremetal during Resolve. Other orphan leases omit those
	// servers from the candidate search list (1 IP ↔ 1 baremetal per wave).
	claimTakenMu   sync.Mutex
	claimTakenByIP map[int64]string
}

type pageData struct {
	Title           string
	Authed          bool
	Flash           string
	Error           string
	AgentURL        string
	AgentMode       string // listen | poll
	AgentLastSeen   string // poll: RFC3339 as_of from last heartbeat
	AgentOS         string // poll: linux|windows|darwin from heartbeat
	Servers         []store.Server
	Server          *store.Server
	AllLabels       []string          // catalog of known labels (filter chips / datalist)
	FilterLabels    []string          // active label filters (AND)
	FilterLabelSet  map[string]bool   // lower(name) → selected, for chip UI
	FilterStatus    string
	FilterQ         string
	FilterActive    bool
	FilterHW        hardwareListFilter // structured inventory query
	Editing         bool // server form is an existing row; false on add (including validation re-render)
	Result          string
	ResultKind      string // inventory | boot | virtual-media | reset | mount
	ResultFetchedAt string // RFC3339 / display time for cached snapshots

	DHCP             copper_dhcp.Config
	DHCPRole         bool
	DHCPRunning      bool
	AgentError       string
	AgentWatchNote   string // background auto-repush / reachability status
	DNSJoined        string
	AllowMACsText    string // extra MACs not tied to inventory servers
	DenyMACsText     string
	ReservationsText string
	LeasesJSON       string
	Leases           []leaseRow // structured agent/local leases for UI tables
	KnownMACs        []knownMAC // inventory servers with a MAC, for DHCP allow checkboxes
	HostServers      []hostServerGroup // Data DHCP: NICs grouped by server (accordion)
	HostNICCount     int
	HostBoundCount   int // servers with at least one live lease

	// Import data (CSV + NetBox)
	ImportResult  *csvImportResult
	CSVSample     string
	NetBox        store.NetBoxImportSettings
	NetBoxSources []struct {
		Value string
		Label string
	}

	// Mount ISO: agent OOB media library
	MediaFiles   []mediaFileRow
	MediaBaseURL string
	MediaFolder  string
	MediaNote    string
	MediaError   string

	BatchRuntime store.BatchRuntime
	LiveOSSSH    store.LiveOSSSH
	DataMedia    store.DataMedia
	Session      store.SessionSettings

	RaidFamily map[int64]string // servers page: last detect family per id
	DataIPs    map[int64]string // servers page: live Data DHCP lease IP per id
	DataIP     string           // server detail: this server's data-plane lease IP

	// Next is a same-origin return path for the login form (?next=/storage…).
	Next string

	// StaticVersion cache-busts /static/app.js so Storage/Deploy always get CopperJobs.
	StaticVersion string
}

// mediaFileRow is one agent media-folder entry for the mount UI.
type mediaFileRow struct {
	Path      string
	SizeHuman string
	URL       string // full BMC-reachable URL when MediaBaseURL is known
}

// knownMAC is a MAC offered on a DHCP allow list (OOB: BMC MAC; Data: host NIC).
type knownMAC struct {
	Name      string
	MAC       string
	Selected  bool
	NIC       string // host NIC name from inventory (Data DHCP)
	Hardware  string // manufacturer / model / serial (Data DHCP)
	ReserveIP string // existing reservation IP for this MAC (Data DHCP)
}

// hostNICRow is one host NIC inside a Data DHCP server accordion group.
type hostNICRow struct {
	MAC       string
	NIC       string
	Selected  bool
	ReserveIP string
	LeaseIP   string // live DHCP lease for this MAC, if any
	HasLease  bool
}

// hostServerGroup collapses many NICs under one inventory server.
type hostServerGroup struct {
	ID           int64 // inventory server id (0 for orphan group)
	Name         string
	Hardware     string
	NICs         []hostNICRow
	NICCount     int
	AllowedCount int
	LeaseCount   int
	LeaseSummary string // e.g. "10.0.0.12, 10.0.0.13"
	Open         bool   // expand when server has a live lease
	HasLease     bool
}

// leaseRow is one DHCP MAC→IP binding for templates / JSON.
type leaseRow struct {
	MAC        string `json:"mac"`
	IP         string `json:"ip"`
	ExpiresAt  string `json:"expires_at"`
	Reserved   bool   `json:"reserved"`
	ServerID   int64  `json:"server_id,omitempty"`
	ServerName string `json:"server_name,omitempty"` // matched inventory server (Data DHCP)
	Hardware   string `json:"hardware,omitempty"`
	NIC        string `json:"nic,omitempty"`
}

func New(cfg *config.Config, st *store.Store, ag *agent.Client, localDHCP *copper_dhcp.Manager, localAct *activity.Buffer, dataMedia *datamedia.Manager, jobReg *jobs.Registry, staticFS fs.FS) (*Server, error) {
	if localAct == nil {
		localAct = activity.New(0)
	}
	if dataMedia == nil {
		dataMedia = datamedia.New(localAct)
	}
	if jobReg == nil {
		jobReg = jobs.New(st, localAct)
	}
	ver := staticAssetVersion(staticFS)
	rawIndex, err := fs.ReadFile(staticFS, "index.html")
	if err != nil {
		return nil, fmt.Errorf("read static index.html: %w", err)
	}
	renderedIndex := []byte(strings.ReplaceAll(string(rawIndex), "__STATIC_VERSION__", ver))
	s := &Server{
		cfg: cfg, store: st, agent: ag, localDHCP: localDHCP, localAct: localAct,
		dataMedia: dataMedia, jobs: jobReg, staticFS: staticFS,
		staticVer: ver, indexHTML: renderedIndex,
	}
	s.registerJobHandlers()
	return s, nil
}

// staticAssetVersion returns a short content hash of static assets for ?v= cache busting.
func staticAssetVersion(staticFS fs.FS) string {
	h := sha256.New()
	err := fs.WalkDir(staticFS, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		raw, err := fs.ReadFile(staticFS, path)
		if err != nil {
			return err
		}
		_, _ = h.Write([]byte(path))
		_, _ = h.Write(raw)
		return nil
	})
	if err != nil {
		return fmt.Sprintf("%d", time.Now().Unix())
	}
	sum := h.Sum(nil)
	return fmt.Sprintf("%x", sum[:8])
}

func (s *Server) handleSPA(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(s.indexHTML)
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServer(http.FS(s.staticFS))))

	// Direct browser logout fallback
	mux.HandleFunc("GET /logout", s.handleLogout)

	// Single-page application views (all backed by index.html + central JS store).
	for _, route := range []string{
		"GET /{$}",
		"GET /login",
		"GET /servers",
		"GET /servers/new",
		"GET /servers/import",
		"GET /servers/{id}",
		"GET /servers/{id}/edit",
		"GET /servers/{id}/storage",
		"GET /storage",
		"GET /servers/{id}/softraid",
		"GET /softraid",
		"GET /servers/{id}/deploy",
		"GET /deploy",
		"GET /dhcp",
		"GET /dhcp/oob",
		"GET /dhcp/data",
		"GET /activity",
		"GET /jobs",
		"GET /settings",
	} {
		mux.HandleFunc(route, s.handleSPA)
	}

	// Auth / session JSON API (unauthed-safe)
	mux.HandleFunc("GET /api/session", s.handleAPISession)
	mux.HandleFunc("POST /api/login", s.handleAPILogin)
	mux.HandleFunc("POST /api/logout", s.handleAPILogout)

	// Poll-mode agent endpoints (no session cookie — copper_bmc dials these).
	mux.HandleFunc("POST /api/agent/poll/heartbeat", s.handleAgentPollHeartbeat)
	mux.HandleFunc("POST /api/agent/poll/commands/next", s.handleAgentPollNext)
	mux.HandleFunc("POST /api/agent/poll/commands/{id}/result", s.handleAgentPollResult)

	// Direct file export (browser download + curl -OJ).
	mux.Handle("GET /servers/{id}/export/inventory.json", s.auth(s.handleExportInventory))

	// Servers CRUD + sync + detail actions JSON API
	mux.Handle("GET /api/servers", s.auth(s.handleAPIServersList))
	mux.Handle("POST /api/servers", s.auth(s.handleAPIServerCreate))
	mux.Handle("POST /api/servers/sync-dhcp", s.auth(s.handleAPIServersSyncDHCP))
	mux.Handle("GET /api/servers/busy", s.auth(s.handleAPIServersBusy))
	mux.Handle("POST /api/servers/labels", s.auth(s.handleAPIBatchLabels))
	mux.Handle("DELETE /api/labels", s.auth(s.handleAPILabelDelete))
	mux.Handle("POST /api/labels/delete", s.auth(s.handleAPILabelDelete))
	mux.Handle("GET /api/servers/inventory.zip", s.auth(s.handleAPIInventoryZIP))
	mux.Handle("GET /api/servers/{id}", s.auth(s.handleAPIServerGet))
	mux.Handle("PUT /api/servers/{id}", s.auth(s.handleAPIServerUpdate))
	mux.Handle("DELETE /api/servers/{id}", s.auth(s.handleAPIDelete))
	mux.Handle("POST /api/servers/{id}/delete", s.auth(s.handleAPIDelete))
	mux.Handle("POST /api/servers/{id}/mac", s.auth(s.handleAPIServerSaveMAC))
	mux.Handle("POST /api/servers/{id}/actions/lookup-mac", s.auth(s.handleAPIServerLookupMAC))
	mux.Handle("POST /api/servers/{id}/actions/lookup-chassis", s.auth(s.handleAPIServerLookupChassis))
	mux.Handle("POST /api/servers/{id}/actions/sync/{kind}", s.auth(s.handleAPIServerSyncAction))

	// Job-enqueuing Redfish + RAID APIs
	mux.Handle("GET /api/media/files", s.auth(s.handleAPIMediaFiles))
	mux.Handle("POST /api/servers/{id}/actions/inventory", s.auth(s.handleAPIInventory))
	mux.Handle("POST /api/servers/{id}/actions/reset", s.auth(s.handleAPIReset))
	mux.Handle("POST /api/servers/{id}/actions/mount", s.auth(s.handleAPIMount))
	mux.Handle("POST /api/servers/{id}/actions/convert-uefi", s.auth(s.handleAPIConvertUEFI))
	mux.Handle("POST /api/servers/{id}/actions/probe", s.auth(s.handleAPIProbe))
	mux.Handle("POST /api/servers/{id}/actions/detect-raid", s.auth(s.handleAPIDetectRAID))

	// Storage / SoftRAID / Deploy APIs (+ SPA bootstrap meta)
	mux.Handle("GET /api/storage/meta", s.auth(s.handleAPIStorageMeta))
	mux.Handle("GET /api/servers/{id}/storage/meta", s.auth(s.handleAPIStorageMeta))
	mux.Handle("GET /api/servers/{id}/storage/config", s.auth(s.handleAPIStorageConfig))
	mux.Handle("POST /api/servers/{id}/storage/exec", s.auth(s.handleAPIStorageExec))
	mux.Handle("POST /api/storage/exec", s.auth(s.handleAPIStorageExecBatch))
	mux.Handle("GET /api/servers/{id}/host/partitions", s.auth(s.handleAPIHostPartitions))
	mux.Handle("POST /api/servers/{id}/storage/wipe-partitions", s.auth(s.handleAPIStorageWipePartitions))
	mux.Handle("POST /api/storage/wipe-partitions", s.auth(s.handleAPIStorageWipePartitionsBatch))

	mux.Handle("GET /api/softraid/meta", s.auth(s.handleAPISoftRAIDMeta))
	mux.Handle("GET /api/servers/{id}/softraid/meta", s.auth(s.handleAPISoftRAIDMeta))
	mux.Handle("GET /api/servers/{id}/softraid", s.auth(s.handleAPISoftRAIDGet))
	mux.Handle("POST /api/servers/{id}/softraid/scan", s.auth(s.handleAPISoftRAIDScan))
	mux.Handle("POST /api/servers/{id}/softraid/exec", s.auth(s.handleAPISoftRAIDExec))
	mux.Handle("POST /api/softraid/scan", s.auth(s.handleAPISoftRAIDScanBatch))
	mux.Handle("POST /api/softraid/exec", s.auth(s.handleAPISoftRAIDExecBatch))

	mux.Handle("GET /api/deploy/meta", s.auth(s.handleAPIDeployMeta))
	mux.Handle("GET /api/servers/{id}/deploy/meta", s.auth(s.handleAPIDeployMeta))
	mux.Handle("GET /api/data-media/files", s.auth(s.handleAPIDataMediaFiles))
	mux.Handle("GET /api/servers/{id}/layout", s.auth(s.handleAPILayoutGet))
	mux.Handle("POST /api/servers/{id}/layout/pin-direct", s.auth(s.handleAPILayoutPinDirect))
	mux.Handle("GET /api/servers/{id}/host/disks", s.auth(s.handleAPIHostDisks))
	mux.Handle("GET /api/servers/{id}/host/nics", s.auth(s.handleAPIHostNICs))
	mux.Handle("POST /api/servers/{id}/provision", s.auth(s.handleAPIProvisionStart))
	mux.Handle("POST /api/provision", s.auth(s.handleAPIProvisionStart))
	mux.Handle("GET /api/provision/jobs/{job_id}", s.auth(s.handleAPIProvisionJob))

	// Jobs & Activity APIs
	mux.Handle("GET /api/jobs/{job_id}", s.auth(s.handleAPIJobGet))
	mux.Handle("GET /api/jobs", s.auth(s.handleAPIJobsList))
	mux.Handle("GET /api/agent/activity", s.auth(s.handleActivityAPI))
	mux.Handle("GET /api/local/activity", s.auth(s.handleLocalActivityAPI))

	// Import (CSV + NetBox) APIs
	mux.Handle("GET /api/import", s.auth(s.handleAPIImportGet))
	mux.Handle("POST /api/import/csv", s.auth(s.handleAPIImportCSV))
	mux.Handle("POST /api/import/netbox/save", s.auth(s.handleAPINetBoxSave))
	mux.Handle("POST /api/import/netbox", s.auth(s.handleAPINetBoxImport))

	// OOB & Data DHCP APIs
	mux.Handle("GET /api/dhcp/oob", s.auth(s.handleAPIDHCPOOBGet))
	mux.Handle("PUT /api/dhcp/oob", s.auth(s.handleAPIDHCPOOBSave))
	mux.Handle("POST /api/dhcp/oob/push", s.auth(s.handleAPIDHCPOOBPush))
	mux.Handle("POST /api/dhcp/oob/sync", s.auth(s.handleAPIDHCPOOBSync))
	mux.Handle("GET /api/dhcp/data", s.auth(s.handleAPIDHCPDataGet))
	mux.Handle("PUT /api/dhcp/data", s.auth(s.handleAPIDHCPDataSave))
	mux.Handle("POST /api/dhcp/data/apply", s.auth(s.handleAPIDHCPDataApply))
	mux.Handle("GET /api/local/dhcp/leases", s.auth(s.handleLocalDHCPLeasesAPI))
	mux.Handle("POST /api/dhcp/data/claim-nics", s.auth(s.handleAPIClaimNICs))
	mux.Handle("POST /api/dhcp/data/assign-lease", s.auth(s.handleAPIAssignLease))
	mux.Handle("POST /api/dhcp/data/unassign-lease", s.auth(s.handleAPIUnassignLease))

	// Settings & Purge APIs
	mux.Handle("GET /api/settings", s.auth(s.handleAPISettingsGet))
	mux.Handle("PUT /api/settings", s.auth(s.handleAPISettingsSave))
	mux.Handle("POST /api/settings/purge", s.auth(s.handleAPISettingsPurge))
	mux.Handle("GET /api/settings/batch", s.auth(s.handleAPIBatchSettings))

	return mux
}

func (s *Server) auth(next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.isAuthed(r) {
			// API clients (fetch/XHR) must not follow an HTML login redirect —
			// that yields "<!DOCTYPE…" and breaks JSON.parse in the Jobs dock.
			if strings.HasPrefix(r.URL.Path, "/api/") {
				s.writeAPIJSON(w, http.StatusUnauthorized, map[string]any{
					"ok": false, "error": "unauthorized — log in again",
				})
				return
			}
			dest := "/login"
			if ret := safeNextPath(r.URL.RequestURI()); ret != "/" {
				dest = "/login?next=" + url.QueryEscape(ret)
			}
			http.Redirect(w, r, dest, http.StatusSeeOther)
			return
		}
		// Sliding session: keep the cookie alive while the admin is active
		// (long provisions / Jobs polling should not force a re-login).
		s.issueSessionCookie(w)
		next(w, r)
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: "copper_session", Value: "", Path: "/", MaxAge: -1})
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

const csvSample = `chassis_id,bmc_ip,mac_address,username,password,provisioned_hostname,provisioned_ip_cidr,provisioned_gw,provisioned_dns,provisioned_ntp,labels
rack1-node3,,,admin,secret,node-03,10.0.0.13/24,10.0.0.1,"1.1.1.1, 8.8.8.8","10.0.0.10, 10.0.0.11","prod;rack-1"
,192.168.10.50,,root,changeme,,,,,,gpu
,,aa:bb:cc:dd:ee:01,ilo,password,,,,,,
`

func hostFromEndpoint(endpoint string) (string, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return "", fmt.Errorf("endpoint is empty")
	}
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", fmt.Errorf("invalid endpoint: %w", err)
	}
	host := u.Hostname()
	if host == "" {
		return "", fmt.Errorf("endpoint has no host")
	}
	if net.ParseIP(host) == nil {
		// Hostname: still try as-is; ARP needs an IP. Resolve A record.
		ips, err := net.LookupIP(host)
		if err != nil {
			return "", fmt.Errorf("resolve %s: %w", host, err)
		}
		for _, ip := range ips {
			if v4 := ip.To4(); v4 != nil {
				return v4.String(), nil
			}
		}
		return "", fmt.Errorf("no IPv4 for %s", host)
	}
	return host, nil
}

// Same identity rule as CSV import: username/password (and a name, on the form)
// are required, and at least one of chassis ID, BMC endpoint, or BMC MAC.
const errDeclaredIdentity = "Need at least one of chassis ID, Redfish endpoint, or iLO / BMC MAC"

func declaredIdentityPresent(chassisID, endpoint, mac string) bool {
	return strings.TrimSpace(chassisID) != "" ||
		strings.TrimSpace(endpoint) != "" ||
		strings.TrimSpace(mac) != ""
}

// handleExportInventory serves the last cached inventory from SQLite (no Redfish call),
// enriched with the server's provisioned OS network fields. Run Inventory first to
// refresh the cache. Suitable for serial curl downloads.
func (s *Server) handleExportInventory(w http.ResponseWriter, r *http.Request) {
	srv, err := s.serverFromPath(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	snap, err := s.store.GetSnapshot(srv.ID, "inventory")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if snap == nil {
		http.Error(w, "no cached inventory; click Inventory first", http.StatusNotFound)
		return
	}
	body, err := enrichInventoryExportPayload(snap.Payload, srv)
	if err != nil {
		http.Error(w, "cached inventory is not valid JSON: "+err.Error(), http.StatusInternalServerError)
		return
	}
	name := sanitizeFilename(srv.Name)
	if name == "" {
		name = fmt.Sprintf("server-%d", srv.ID)
	}
	filename := name + "-inventory.json"
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Copper-Fetched-At", snap.FetchedAt.UTC().Format(time.RFC3339))
	_, _ = w.Write(body)
}

func formatByteSize(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB"}
	v := float64(n)
	for _, u := range units {
		v /= 1024
		if v < 1024 {
			return fmt.Sprintf("%.1f %s", v, u)
		}
	}
	return fmt.Sprintf("%.1f PiB", v/1024)
}

func sanitizeFilename(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		case r == ' ':
			b.WriteByte('-')
		}
	}
	return strings.Trim(b.String(), "-._")
}

func (s *Server) handleActivityAPI(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var since uint64
	if v := strings.TrimSpace(q.Get("since")); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			http.Error(w, "invalid since", http.StatusBadRequest)
			return
		}
		since = n
	}
	limit := 200
	if v := strings.TrimSpace(q.Get("limit")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			http.Error(w, "invalid limit", http.StatusBadRequest)
			return
		}
		limit = n
	}
	component := strings.TrimSpace(q.Get("component"))

	out, err := s.agent.Activity(since, limit, component)
	if err != nil {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func (s *Server) handleLocalActivityAPI(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var since uint64
	if v := strings.TrimSpace(q.Get("since")); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			http.Error(w, "invalid since", http.StatusBadRequest)
			return
		}
		since = n
	}
	limit := 200
	if v := strings.TrimSpace(q.Get("limit")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			http.Error(w, "invalid limit", http.StatusBadRequest)
			return
		}
		limit = n
	}
	component := strings.TrimSpace(q.Get("component"))

	events := s.localAct.Since(since, limit, component)
	var nextSince uint64 = since
	for _, ev := range events {
		if ev.ID > nextSince {
			nextSince = ev.ID
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"events":     events,
		"next_since": nextSince,
	})
}

// handleLocalDHCPLeasesAPI returns every active Data DHCP lease from this process.
// Inventory is optional enrichment only — leases appear even without Probe/Inventory.
func (s *Server) handleLocalDHCPLeasesAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	running := false
	var rows []leaseRow
	if s.localDHCP != nil {
		st := s.localDHCP.Status()
		running = st.Running
		leases := s.localDHCP.Leases()
		rows = leaseRowsFromDHCP(leases)
		data := pageData{Leases: rows}
		s.enrichDataLeasesWith(s.listInventoryHostNICs(), &data)
		rows = data.Leases
		sortLeaseRows(rows)
	}
	if rows == nil {
		rows = []leaseRow{}
	}
	watchSec := store.DefaultAgentWatchSeconds
	if rt, err := s.store.GetBatchRuntime(); err == nil {
		watchSec = rt.Normalize().AgentWatchSeconds
	}
	servers := []map[string]any{}
	if list, err := s.store.ListServers(); err == nil {
		for _, srv := range list {
			servers = append(servers, map[string]any{"id": srv.ID, "name": srv.Name})
		}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"running":             running,
		"leases":              rows,
		"servers":             servers, // for manual Assign dropdown
		"agent_watch_seconds": watchSec,
	})
}

func formatSyncFlash(res BindResult) string {
	msg := fmt.Sprintf("Synced from agent: %d lease(s), %d matched, %d updated, %d unmatched; LLDP: %d neighbor(s), %d enriched",
		res.LeasesSeen, res.Bound, res.Updated, res.Unmatched, res.LLDPSeen, res.LLDPEnriched)
	if res.LLDPWarning != "" {
		msg += " — LLDP skipped: " + res.LLDPWarning
	}
	return msg
}

func (s *Server) applyLocalDHCP(cfg copper_dhcp.Config) error {
	if s.localDHCP == nil {
		return fmt.Errorf("local DHCP manager is not initialized")
	}
	if s.dataMedia != nil && cfg.Interface != "" {
		s.dataMedia.SetIfaceHint(cfg.Interface)
	}
	return s.localDHCP.Apply(cfg)
}

func (s *Server) dataDHCPPageData(errMsg string) pageData {
	cfg, _ := s.store.GetLocalDHCPConfig()
	if cfg.Listen == "" {
		cfg.Listen = "0.0.0.0:67"
	}
	if cfg.LeaseTime == "" {
		cfg.LeaseTime = "1h"
	}
	data := pageData{
		Title:  "Data DHCP",
		Authed: true,
		Error:  errMsg,
		DHCP:   cfg,
	}
	if rt, err := s.store.GetBatchRuntime(); err == nil {
		data.BatchRuntime = rt.Normalize()
	} else {
		data.BatchRuntime = store.DefaultBatchRuntime()
	}

	leaseByMAC := map[string]string{}
	if s.localDHCP != nil {
		st := s.localDHCP.Status()
		data.DHCPRunning = st.Running
		leases := s.localDHCP.Leases()
		data.Leases = leaseRowsFromDHCP(leases)
		for _, l := range leases {
			mac, err := normalizeMACInput(l.MAC)
			if err != nil || mac == "" || l.IP == nil {
				continue
			}
			leaseByMAC[strings.ToLower(mac)] = l.IP.String()
		}
		if b, err := json.MarshalIndent(map[string]any{"leases": leases}, "", "  "); err == nil {
			data.LeasesJSON = string(b)
		}
	}

	hostNICs := s.listInventoryHostNICs()
	s.enrichDataLeasesWith(hostNICs, &data)
	sortLeaseRows(data.Leases)
	s.fillDataDHCPFormTexts(&data, hostNICs, leaseByMAC)
	return data
}

func (s *Server) pushDHCP(cfg copper_dhcp.Config) error {
	role, err := s.agent.DHCPRoleEnabled()
	if err != nil {
		return fmt.Errorf("agent health: %w", err)
	}
	if !role {
		return fmt.Errorf("agent DHCP role is disabled — restart copper_bmc and enable the DHCP role")
	}
	// OOB agent DHCP is addressing-only; never push PXE options even if
	// an older saved config still has them.
	cfg.NextServer = ""
	cfg.BootFile = ""
	_, err = s.agent.PutDHCPConfig(cfg)
	return err
}

func (s *Server) dhcpPageData(errMsg string) pageData {
	cfg, _ := s.store.GetAgentDHCPConfig()
	if cfg.Listen == "" {
		cfg.Listen = "0.0.0.0:67"
	}
	if cfg.LeaseTime == "" {
		cfg.LeaseTime = "1h"
	}
	data := pageData{
		Title:          "OOB DHCP",
		Authed:         true,
		Error:          errMsg,
		DHCP:           cfg,
		AgentWatchNote: s.agentWatchNote(),
	}
	s.fillDHCPFormTexts(&data)

	role, err := s.agent.DHCPRoleEnabled()
	if err != nil {
		data.AgentError = err.Error()
	} else {
		data.DHCPRole = role
		if role {
			if st, err := s.agent.GetDHCPConfig(); err == nil {
				if running, ok := st["running"].(bool); ok {
					data.DHCPRunning = running
				}
			}
			if leases, err := s.agent.DHCPLeases(); err == nil {
				data.Leases = leaseRowsFromAgent(leases)
				if b, err := json.MarshalIndent(leases, "", "  "); err == nil {
					data.LeasesJSON = string(b)
				}
			}
		}
	}
	return data
}

func leaseRowsFromDHCP(leases []copper_dhcp.Lease) []leaseRow {
	out := make([]leaseRow, 0, len(leases))
	for _, l := range leases {
		ip := ""
		if l.IP != nil {
			ip = l.IP.String()
		}
		out = append(out, leaseRow{
			MAC:       l.MAC,
			IP:        ip,
			ExpiresAt: l.ExpiresAt.Local().Format("2006-01-02 15:04:05"),
			Reserved:  l.Reserved,
		})
	}
	sortLeaseRows(out)
	return out
}

// sortLeaseRows keeps the leases table order stable across refreshes (by MAC, then IP).
func sortLeaseRows(rows []leaseRow) {
	sort.SliceStable(rows, func(i, j int) bool {
		mi := strings.ToLower(strings.TrimSpace(rows[i].MAC))
		mj := strings.ToLower(strings.TrimSpace(rows[j].MAC))
		if mi != mj {
			return mi < mj
		}
		return rows[i].IP < rows[j].IP
	})
}

func leaseRowsFromAgent(raw map[string]any) []leaseRow {
	views, err := parseLeasesPayload(raw)
	if err != nil {
		return nil
	}
	// Prefer typed decode for expiry / reserved when present.
	b, err := json.Marshal(raw)
	if err == nil {
		var typed struct {
			Leases []copper_dhcp.Lease `json:"leases"`
		}
		if json.Unmarshal(b, &typed) == nil && len(typed.Leases) > 0 {
			return leaseRowsFromDHCP(typed.Leases)
		}
	}
	out := make([]leaseRow, 0, len(views))
	for _, v := range views {
		out = append(out, leaseRow{MAC: v.MAC, IP: v.IP})
	}
	sortLeaseRows(out)
	return out
}

func (s *Server) fillDHCPFormTexts(data *pageData) {
	s.fillDHCPCommonTexts(data)

	var extras store.DHCPFormExtras
	if s.store != nil {
		extras, _ = s.store.GetAgentDHCPExtras()
	}
	extraAllowSet := map[string]struct{}{}
	for _, m := range extras.AllowMACs {
		if canon, _, err := copper_dhcp.NormalizeMACRule(m); err == nil {
			extraAllowSet[strings.ToLower(canon)] = struct{}{}
		}
	}

	selected := map[string]struct{}{}
	activeAllowRules := map[string]struct{}{}
	for _, m := range data.DHCP.AllowMACs {
		if canon, isWild, err := copper_dhcp.NormalizeMACRule(m); err == nil {
			key := strings.ToLower(canon)
			activeAllowRules[key] = struct{}{}
			if !isWild {
				selected[key] = struct{}{}
			}
		}
	}

	servers, _ := s.store.ListServers()
	knownKeys := map[string]struct{}{}
	data.KnownMACs = nil
	for _, srv := range servers {
		mac, err := normalizeMACInput(srv.MAC)
		if err != nil || mac == "" {
			continue
		}
		key := strings.ToLower(mac)
		knownKeys[key] = struct{}{}
		_, inAllow := selected[key]
		_, inExtra := extraAllowSet[key]
		data.KnownMACs = append(data.KnownMACs, knownMAC{
			Name:     srv.Name,
			MAC:      mac,
			Selected: inAllow && !inExtra,
		})
	}

	// Keep every rule the admin typed into "Additional allow MACs" even if that
	// MAC later appears in server inventory (e.g. after OOB DHCP sync).
	var extra []string
	emitted := map[string]struct{}{}
	emitAllow := func(val string) {
		key := strings.ToLower(val)
		if _, dup := emitted[key]; dup {
			return
		}
		emitted[key] = struct{}{}
		extra = append(extra, val)
	}
	for _, m := range extras.AllowMACs {
		if canon, _, err := copper_dhcp.NormalizeMACRule(m); err == nil {
			if _, ok := activeAllowRules[strings.ToLower(canon)]; ok {
				emitAllow(canon)
			}
		}
	}
	for _, m := range data.DHCP.AllowMACs {
		canon, isWild, err := copper_dhcp.NormalizeMACRule(m)
		if err != nil {
			if raw := strings.TrimSpace(m); raw != "" {
				emitAllow(raw)
			}
			continue
		}
		if !isWild {
			if _, known := knownKeys[strings.ToLower(canon)]; known {
				continue
			}
		}
		emitAllow(canon)
	}
	data.AllowMACsText = strings.Join(extra, "\n")
}

// fillDataDHCPFormTexts builds accordion groups from host NIC MACs in cached
// Redfish inventory, binding live lease IPs so admins can find who got what.
// Live leases whose MACs are not in inventory are appended as their own group
// so every handed-out IP is visible without Probe/Inventory.
//
// Entries explicitly typed into "Additional allow MACs" or "Additional reservations"
// (stored in local DHCP form extras) are ALWAYS preserved in those textareas even
// when a MAC gets an active lease or is later discovered by inventory.
func (s *Server) fillDataDHCPFormTexts(data *pageData, hostNICs []inventoryNIC, leaseByMAC map[string]string) {
	s.fillDHCPCommonTexts(data)
	if leaseByMAC == nil {
		leaseByMAC = map[string]string{}
	}

	var extras store.DHCPFormExtras
	if s.store != nil {
		extras, _ = s.store.GetLocalDHCPExtras()
	}
	extraAllowSet := map[string]struct{}{}
	for _, m := range extras.AllowMACs {
		if canon, _, err := copper_dhcp.NormalizeMACRule(m); err == nil {
			extraAllowSet[strings.ToLower(canon)] = struct{}{}
		}
	}
	extraResSet := map[string]struct{}{}
	for _, r := range extras.Reservations {
		if mac, err := normalizeMACInput(r.MAC); err == nil && mac != "" {
			extraResSet[strings.ToLower(mac)] = struct{}{}
		}
	}

	selected := map[string]struct{}{}
	activeAllowRules := map[string]struct{}{}
	for _, m := range data.DHCP.AllowMACs {
		if canon, isWild, err := copper_dhcp.NormalizeMACRule(m); err == nil {
			key := strings.ToLower(canon)
			activeAllowRules[key] = struct{}{}
			if !isWild {
				selected[key] = struct{}{}
			}
		}
	}
	reserveByMAC := map[string]string{}
	for _, r := range data.DHCP.Reservations {
		mac, err := normalizeMACInput(r.MAC)
		if err != nil || mac == "" {
			continue
		}
		reserveByMAC[strings.ToLower(mac)] = strings.TrimSpace(r.IP)
	}

	order := make([]int64, 0)
	byID := map[int64]*hostServerGroup{}
	// inventoryKeys holds ONLY real inventory server host NICs (never ephemeral
	// orphan leases) so arriving/expiring leases never steal entries out of the
	// Additional allow MACs / Additional reservations textareas.
	inventoryKeys := map[string]struct{}{}

	for _, n := range hostNICs {
		key := strings.ToLower(n.MAC)
		inventoryKeys[key] = struct{}{}
		g, ok := byID[n.ServerID]
		if !ok {
			g = &hostServerGroup{
				ID:       n.ServerID,
				Name:     n.ServerName,
				Hardware: n.Hardware,
			}
			byID[n.ServerID] = g
			order = append(order, n.ServerID)
		}
		_, inAllow := selected[key]
		_, inExtraAllow := extraAllowSet[key]
		sel := inAllow && !inExtraAllow
		resIP := reserveByMAC[key]
		if _, inExtraRes := extraResSet[key]; inExtraRes {
			resIP = ""
		}
		leaseIP := leaseByMAC[key]
		row := hostNICRow{
			MAC:       n.MAC,
			NIC:       n.NICName,
			Selected:  sel,
			ReserveIP: resIP,
			LeaseIP:   leaseIP,
			HasLease:  leaseIP != "",
		}
		g.NICs = append(g.NICs, row)
		g.NICCount++
		if sel {
			g.AllowedCount++
		}
		if row.HasLease {
			g.LeaseCount++
			g.HasLease = true
			g.Open = true
		}
	}

	data.HostServers = nil
	data.HostNICCount = 0
	data.HostBoundCount = 0
	groups := make([]hostServerGroup, 0, len(order)+1)
	for _, id := range order {
		g := byID[id]
		if g.LeaseCount > 0 {
			ips := make([]string, 0, g.LeaseCount)
			for _, nic := range g.NICs {
				if nic.HasLease {
					ips = append(ips, nic.LeaseIP)
				}
			}
			g.LeaseSummary = strings.Join(ips, ", ")
			data.HostBoundCount++
		}
		data.HostNICCount += g.NICCount
		groups = append(groups, *g)
	}

	orphanKeys := make([]string, 0)
	for key := range leaseByMAC {
		if _, ok := inventoryKeys[key]; !ok {
			orphanKeys = append(orphanKeys, key)
		}
	}
	sort.Strings(orphanKeys)
	if len(orphanKeys) > 0 {
		g := hostServerGroup{
			Name:     "Leases without inventory",
			Hardware: "live DHCP bindings — Probe/Inventory not required",
			HasLease: true,
			Open:     true,
		}
		ips := make([]string, 0, len(orphanKeys))
		for _, key := range orphanKeys {
			_, inAllow := selected[key]
			_, inExtraAllow := extraAllowSet[key]
			sel := inAllow && !inExtraAllow
			resIP := reserveByMAC[key]
			if _, inExtraRes := extraResSet[key]; inExtraRes {
				resIP = ""
			}
			leaseIP := leaseByMAC[key]
			g.NICs = append(g.NICs, hostNICRow{
				MAC:       key,
				Selected:  sel,
				ReserveIP: resIP,
				LeaseIP:   leaseIP,
				HasLease:  true,
			})
			g.NICCount++
			g.LeaseCount++
			if sel {
				g.AllowedCount++
			}
			ips = append(ips, leaseIP)
		}
		g.LeaseSummary = strings.Join(ips, ", ")
		data.HostBoundCount++
		data.HostNICCount += g.NICCount
		groups = append(groups, g)
	}

	sort.SliceStable(groups, func(i, j int) bool {
		if groups[i].HasLease != groups[j].HasLease {
			return groups[i].HasLease
		}
		return strings.ToLower(groups[i].Name) < strings.ToLower(groups[j].Name)
	})
	data.HostServers = groups

	var extra []string
	emittedAllow := map[string]struct{}{}
	emitAllow := func(val string) {
		key := strings.ToLower(val)
		if _, dup := emittedAllow[key]; dup {
			return
		}
		emittedAllow[key] = struct{}{}
		extra = append(extra, val)
	}
	for _, m := range extras.AllowMACs {
		if canon, _, err := copper_dhcp.NormalizeMACRule(m); err == nil {
			if _, ok := activeAllowRules[strings.ToLower(canon)]; ok {
				emitAllow(canon)
			}
		}
	}
	for _, m := range data.DHCP.AllowMACs {
		canon, isWild, err := copper_dhcp.NormalizeMACRule(m)
		if err != nil {
			if raw := strings.TrimSpace(m); raw != "" {
				emitAllow(raw)
			}
			continue
		}
		if !isWild {
			if _, known := inventoryKeys[strings.ToLower(canon)]; known {
				continue
			}
		}
		emitAllow(canon)
	}
	data.AllowMACsText = strings.Join(extra, "\n")

	var resExtra []string
	emittedRes := map[string]struct{}{}
	emitRes := func(mac, ip string) {
		key := strings.ToLower(mac)
		if _, dup := emittedRes[key]; dup {
			return
		}
		emittedRes[key] = struct{}{}
		resExtra = append(resExtra, mac+","+strings.TrimSpace(ip))
	}
	for _, r := range extras.Reservations {
		mac, err := normalizeMACInput(r.MAC)
		if err != nil || mac == "" {
			continue
		}
		if ip, ok := reserveByMAC[strings.ToLower(mac)]; ok && ip != "" {
			emitRes(mac, ip)
		}
	}
	for _, r := range data.DHCP.Reservations {
		mac, err := normalizeMACInput(r.MAC)
		if err != nil || mac == "" {
			continue
		}
		if _, known := inventoryKeys[strings.ToLower(mac)]; !known {
			emitRes(mac, r.IP)
		}
	}
	data.ReservationsText = strings.Join(resExtra, "\n")
}

// enrichDataLeasesWith attaches server / hardware labels. Admin data-lease
// bindings win over inventory MAC lookup (manual assign / unassign).
func (s *Server) enrichDataLeasesWith(nics []inventoryNIC, data *pageData) {
	var bindings map[string]store.DataLeaseBinding
	if s.store != nil {
		bindings, _ = s.store.GetDataLeaseBindings()
	}
	hwByID := map[int64]string{}
	nicNameByServerMAC := map[string]string{}
	for _, n := range nics {
		if _, ok := hwByID[n.ServerID]; !ok {
			hwByID[n.ServerID] = n.Hardware
		}
		if n.NICName != "" {
			k := fmt.Sprintf("%d|%s", n.ServerID, strings.ToLower(n.MAC))
			if _, ok := nicNameByServerMAC[k]; !ok {
				nicNameByServerMAC[k] = n.NICName
			}
		}
	}
	for i := range data.Leases {
		macKey := strings.ToLower(strings.TrimSpace(data.Leases[i].MAC))
		if b, ok := bindings[macKey]; ok && b.ServerID > 0 {
			data.Leases[i].ServerID = b.ServerID
			name := b.ServerName
			if name == "" && s.store != nil {
				if srv, err := s.store.GetServer(b.ServerID); err == nil && srv != nil {
					name = srv.Name
				}
			}
			data.Leases[i].ServerName = name
			data.Leases[i].Hardware = hwByID[b.ServerID]
			nicName := nicNameByServerMAC[fmt.Sprintf("%d|%s", b.ServerID, macKey)]
			if nicName == "" {
				nicName = "manual"
			}
			data.Leases[i].NIC = nicName
			continue
		}
		hit := lookupInventoryNIC(nics, data.Leases[i].MAC)
		if hit == nil {
			continue
		}
		data.Leases[i].ServerID = hit.ServerID
		data.Leases[i].ServerName = hit.ServerName
		data.Leases[i].Hardware = hit.Hardware
		data.Leases[i].NIC = hit.NICName
	}
}

func (s *Server) fillDHCPCommonTexts(data *pageData) {
	data.DNSJoined = strings.Join(data.DHCP.DNS, ", ")
	data.DenyMACsText = strings.Join(data.DHCP.DenyMACs, "\n")
	var resLines []string
	for _, r := range data.DHCP.Reservations {
		resLines = append(resLines, r.MAC+","+r.IP)
	}
	data.ReservationsText = strings.Join(resLines, "\n")
}

// dhcpFromForm parses shared DHCP fields. When withPXE is true (data plane),
// next-server and boot-file are included; OOB agent DHCP leaves them empty.
func dhcpFromForm(r *http.Request, withPXE bool) copper_dhcp.Config {
	cfg := copper_dhcp.Config{
		Enabled:    r.FormValue("enabled") == "1",
		Interface:  strings.TrimSpace(r.FormValue("interface")),
		Listen:     strings.TrimSpace(r.FormValue("listen")),
		ServerIP:   strings.TrimSpace(r.FormValue("server_ip")),
		SubnetCIDR: strings.TrimSpace(r.FormValue("subnet")),
		RangeStart: strings.TrimSpace(r.FormValue("range_start")),
		RangeEnd:   strings.TrimSpace(r.FormValue("range_end")),
		Gateway:    strings.TrimSpace(r.FormValue("gateway")),
		LeaseTime:  strings.TrimSpace(r.FormValue("lease_time")),
		AllowAll:   r.FormValue("allow_all") == "1",
	}
	if withPXE {
		cfg.NextServer = strings.TrimSpace(r.FormValue("next_server"))
		cfg.BootFile = strings.TrimSpace(r.FormValue("boot_file"))
	}
	for _, part := range strings.Split(r.FormValue("dns"), ",") {
		part = strings.TrimSpace(part)
		if part != "" {
			cfg.DNS = append(cfg.DNS, part)
		}
	}

	seen := map[string]struct{}{}
	addMAC := func(raw string) {
		mac, err := normalizeMACInput(raw)
		if err != nil || mac == "" {
			return
		}
		key := strings.ToLower(mac)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		cfg.AllowMACs = append(cfg.AllowMACs, mac)
	}
	addAllowRule := func(raw string) {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			return
		}
		val := raw
		if canon, _, err := copper_dhcp.NormalizeMACRule(raw); err == nil {
			val = canon
		}
		key := strings.ToLower(val)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		cfg.AllowMACs = append(cfg.AllowMACs, val)
	}
	for _, m := range r.Form["allow_mac_known"] {
		addMAC(m)
	}
	for _, m := range splitLines(r.FormValue("allow_macs_extra")) {
		addAllowRule(m)
	}

	seenDeny := map[string]struct{}{}
	for _, m := range splitLines(r.FormValue("deny_macs")) {
		val := m
		if canon, _, err := copper_dhcp.NormalizeMACRule(m); err == nil {
			val = canon
		}
		key := strings.ToLower(val)
		if _, ok := seenDeny[key]; ok {
			continue
		}
		seenDeny[key] = struct{}{}
		cfg.DenyMACs = append(cfg.DenyMACs, val)
	}

	seenRes := map[string]struct{}{}
	addReservation := func(macRaw, ip string) {
		mac, err := normalizeMACInput(macRaw)
		ip = strings.TrimSpace(ip)
		if err != nil || mac == "" || ip == "" {
			return
		}
		key := strings.ToLower(mac)
		if _, ok := seenRes[key]; ok {
			return
		}
		seenRes[key] = struct{}{}
		cfg.Reservations = append(cfg.Reservations, copper_dhcp.Reservation{MAC: mac, IP: ip})
		// A reserved MAC should also be allowed unless allow_all is on.
		addMAC(mac)
	}
	// Data DHCP: per-inventory-NIC IP inputs (parallel reserve_mac / reserve_ip).
	if withPXE {
		macs := r.Form["reserve_mac"]
		ips := r.Form["reserve_ip"]
		for i, mac := range macs {
			ip := ""
			if i < len(ips) {
				ip = ips[i]
			}
			addReservation(mac, ip)
		}
	}
	for _, line := range splitLines(r.FormValue("reservations")) {
		mac, ip, ok := strings.Cut(line, ",")
		if !ok {
			continue
		}
		addReservation(mac, ip)
	}
	return cfg
}

// normalizeMACInput accepts empty (optional) or a parseable MAC; returns canonical form.
func normalizeMACInput(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	hw, err := net.ParseMAC(s)
	if err != nil {
		return "", fmt.Errorf("invalid MAC %q", s)
	}
	return hw.String(), nil
}

func splitLines(s string) []string {
	var out []string
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func urlQuery(s string) string {
	return url.QueryEscape(s)
}

// safeNextPath allows only same-origin relative paths for post-login redirects.
func safeNextPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return "/"
	}
	if strings.Contains(raw, "://") {
		return "/"
	}
	pathOnly := raw
	if i := strings.IndexAny(raw, "?#"); i >= 0 {
		pathOnly = raw[:i]
	}
	switch pathOnly {
	case "/login", "/logout":
		return "/"
	}
	if strings.HasPrefix(pathOnly, "/api/") || strings.HasPrefix(pathOnly, "/static/") {
		return "/"
	}
	return raw
}

func (s *Server) serverFromPath(r *http.Request) (*store.Server, error) {
	id, err := pathID(r)
	if err != nil {
		return nil, err
	}
	return s.store.GetServer(id)
}

func pathID(r *http.Request) (int64, error) {
	return strconv.ParseInt(r.PathValue("id"), 10, 64)
}

// fillAgentMeta stamps mode / last-seen onto every page (poll uses heartbeat cache).
func (s *Server) fillAgentMeta(data *pageData) {
	if s.cfg == nil {
		return
	}
	data.AgentMode = s.cfg.AgentMode
	if data.AgentURL == "" {
		data.AgentURL = s.cfg.AgentBaseURL()
	}
	if !s.cfg.IsPollMode() || s.agent == nil {
		return
	}
	data.AgentURL = "poll mode (agent dials this control plane)"
	seen, osName, err := s.agent.LastSeen()
	if err != nil || seen.IsZero() {
		data.AgentLastSeen = "never"
		return
	}
	data.AgentLastSeen = seen.UTC().Format(time.RFC3339)
	data.AgentOS = osName
}

func (s *Server) isAuthed(r *http.Request) bool {
	c, err := r.Cookie("copper_session")
	if err != nil {
		return false
	}
	return hmac.Equal([]byte(c.Value), []byte(s.sessionToken()))
}

func (s *Server) sessionTimeout() time.Duration {
	cfg, err := s.store.GetSessionSettings()
	if err != nil {
		cfg = store.DefaultSessionSettings()
	}
	hours := cfg.TimeoutHours
	if hours < store.MinSessionTimeoutHours {
		hours = store.DefaultSessionTimeoutHours
	}
	if hours > store.MaxSessionTimeoutHours {
		hours = store.MaxSessionTimeoutHours
	}
	return time.Duration(hours) * time.Hour
}

func (s *Server) issueSessionCookie(w http.ResponseWriter) {
	ttl := s.sessionTimeout()
	http.SetCookie(w, &http.Cookie{
		Name:     "copper_session",
		Value:    s.sessionToken(),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(ttl),
		MaxAge:   int(ttl.Seconds()),
	})
}

func (s *Server) sessionToken() string {
	mac := hmac.New(sha256.New, []byte(s.cfg.MasterPassword))
	_, _ = mac.Write([]byte("copper-control-plane-session-v1"))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
