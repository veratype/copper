package web

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"

	"copper_control_plane/internal/store"
)

type batchLabelsBody struct {
	IDs    []int64  `json:"ids"`
	Labels []string `json:"labels"`
	Mode   string   `json:"mode"` // add | remove (default add)
}

// POST /api/servers/labels — batch add or remove labels on selected servers.
func (s *Server) handleAPIBatchLabels(w http.ResponseWriter, r *http.Request) {
	var body batchLabelsBody
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(&body); err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, apiActionResult{OK: false, Error: "invalid JSON: " + err.Error()})
		return
	}
	labels, err := store.ParseLabelList(strings.Join(body.Labels, "\n"))
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, apiActionResult{OK: false, Error: err.Error()})
		return
	}
	if len(body.IDs) == 0 {
		s.writeAPIJSON(w, http.StatusBadRequest, apiActionResult{OK: false, Error: "ids required"})
		return
	}
	if len(labels) == 0 {
		s.writeAPIJSON(w, http.StatusBadRequest, apiActionResult{OK: false, Error: "labels required"})
		return
	}
	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode == "" {
		mode = "add"
	}
	switch mode {
	case "add":
		err = s.store.AddLabelsToServers(body.IDs, labels)
	case "remove":
		err = s.store.RemoveLabelsFromServers(body.IDs, labels)
	default:
		s.writeAPIJSON(w, http.StatusBadRequest, apiActionResult{OK: false, Error: "mode must be add or remove"})
		return
	}
	if err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, apiActionResult{OK: false, Error: err.Error()})
		return
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"mode":    mode,
		"ids":     body.IDs,
		"labels":  labels,
		"updated": len(body.IDs),
	})
}

type deleteLabelBody struct {
	Name string `json:"name"`
}

// DELETE /api/labels (and POST /api/labels/delete) — permanently delete a label
// from the catalog and detach it from every server carrying that label.
func (s *Server) handleAPILabelDelete(w http.ResponseWriter, r *http.Request) {
	var body deleteLabelBody
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, apiActionResult{OK: false, Error: "invalid JSON: " + err.Error()})
		return
	}
	name, err := store.NormalizeLabelName(body.Name)
	if err != nil {
		s.writeAPIJSON(w, http.StatusBadRequest, apiActionResult{OK: false, Error: err.Error()})
		return
	}
	if name == "" {
		s.writeAPIJSON(w, http.StatusBadRequest, apiActionResult{OK: false, Error: "label name is required"})
		return
	}
	removed, deleted, err := s.store.DeleteLabel(name)
	if err != nil {
		s.writeAPIJSON(w, http.StatusInternalServerError, apiActionResult{OK: false, Error: err.Error()})
		return
	}
	if !deleted {
		s.writeAPIJSON(w, http.StatusNotFound, apiActionResult{OK: false, Error: "label not found"})
		return
	}
	allLabels, _ := s.store.ListLabels()
	if allLabels == nil {
		allLabels = []string{}
	}
	s.writeAPIJSON(w, http.StatusOK, map[string]any{
		"ok":                   true,
		"label":                name,
		"removed_from_servers": removed,
		"all_labels":           allLabels,
	})
}

func parseLabelsForm(r *http.Request) ([]string, error) {
	// Prefer multi-value "label" checkboxes / chips; fall back to free-text "labels".
	if vals := r.Form["label"]; len(vals) > 0 {
		return store.ParseLabelList(strings.Join(vals, "\n"))
	}
	return store.ParseLabelList(r.FormValue("labels"))
}

type serverListFilter struct {
	Labels    []string // AND: server must have all of these labels
	NotLabels []string // AND NOT: server must have none of these labels
	Status    string   // "", declared, bound
	Q         string
	Hardware  hardwareListFilter
}

func parseServerListFilter(q url.Values) serverListFilter {
	f := serverListFilter{
		Status:   strings.ToLower(strings.TrimSpace(q.Get("status"))),
		Q:        strings.TrimSpace(q.Get("q")),
		Hardware: parseHardwareListFilter(q),
	}
	raw := q["label"]
	if len(raw) == 0 {
		if one := strings.TrimSpace(q.Get("labels")); one != "" {
			raw = []string{one}
		}
	}
	rawNot := q["not_label"]
	if len(rawNot) == 0 {
		if one := strings.TrimSpace(q.Get("not_labels")); one != "" {
			rawNot = []string{one}
		}
	}

	// Support shorthand "!gpu" / "-gpu" inside label params in addition to not_label=gpu.
	var incRaw, excRaw []string
	for _, item := range raw {
		for _, tok := range strings.FieldsFunc(item, func(r rune) bool { return r == ',' || r == ';' || r == '\n' || r == '\r' }) {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			if strings.HasPrefix(tok, "!") || strings.HasPrefix(tok, "-") {
				trimmed := strings.TrimSpace(tok[1:])
				if trimmed != "" {
					excRaw = append(excRaw, trimmed)
				}
				continue
			}
			incRaw = append(incRaw, tok)
		}
	}
	excRaw = append(excRaw, rawNot...)

	f.Labels, _ = store.ParseLabelList(strings.Join(incRaw, ","))
	f.NotLabels, _ = store.ParseLabelList(strings.Join(excRaw, ","))
	if f.Status != store.StatusDeclared && f.Status != store.StatusBound {
		f.Status = ""
	}
	return f
}

func (f serverListFilter) Active() bool {
	return len(f.Labels) > 0 || len(f.NotLabels) > 0 || f.Status != "" || f.Q != "" || f.Hardware.Active()
}

func applyServerListFilter(servers []store.Server, f serverListFilter) []store.Server {
	out := servers
	if len(f.Labels) > 0 {
		out = store.FilterServersByLabels(out, f.Labels)
	}
	if len(f.NotLabels) > 0 {
		out = store.FilterServersByLabelsNot(out, f.NotLabels)
	}
	if f.Status != "" {
		filtered := make([]store.Server, 0, len(out))
		for _, srv := range out {
			if srv.Status == f.Status {
				filtered = append(filtered, srv)
			}
		}
		out = filtered
	}
	if f.Q != "" {
		q := strings.ToLower(f.Q)
		filtered := make([]store.Server, 0, len(out))
		for _, srv := range out {
			if serverMatchesQuery(srv, q) {
				filtered = append(filtered, srv)
			}
		}
		out = filtered
	}
	if f.Hardware.Active() {
		filtered := make([]store.Server, 0, len(out))
		for _, srv := range out {
			if f.Hardware.Match(srv.Hardware) {
				filtered = append(filtered, srv)
			}
		}
		out = filtered
	}
	return out
}

func serverMatchesQuery(srv store.Server, qLower string) bool {
	hay := []string{
		srv.Name, srv.Endpoint, srv.MAC, srv.ChassisID, srv.Username, srv.Notes,
	}
	hay = append(hay, srv.Labels...)
	if hw := srv.Hardware; hw != nil {
		hay = append(hay,
			hw.CPUSummary, hw.RAMSummary, hw.GPUSummary, hw.StorageSummary,
			hw.NICSummary, hw.PSUSummary,
		)
		hay = append(hay, hw.CPUModels...)
		hay = append(hay, hw.GPUModels...)
	}
	for _, h := range hay {
		if strings.Contains(strings.ToLower(h), qLower) {
			return true
		}
	}
	return false
}
