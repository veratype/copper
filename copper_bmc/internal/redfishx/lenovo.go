package redfishx

import (
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/stmcginnis/gofish"
	"github.com/stmcginnis/gofish/schemas"
)

// lenovoVerifyRetryDelay controls the pause between VirtualMedia Inserted
// verification polls on Lenovo XCC/XCC2. Overridden in tests for speed.
var lenovoVerifyRetryDelay = 500 * time.Millisecond

const lenovoVerifyMaxAttempts = 4

// isLenovoText reports whether a Vendor / Manufacturer / Model / Product string
// identifies a Lenovo ThinkSystem / XClarity Controller BMC.
func isLenovoText(s string) bool {
	low := strings.ToLower(strings.TrimSpace(s))
	if low == "" {
		return false
	}
	return strings.Contains(low, "lenovo") ||
		strings.Contains(low, "thinksystem") ||
		strings.Contains(low, "xclarity")
}

// hasOEMKey reports whether raw Oem JSON contains a top-level key matching key
// (case-insensitive), e.g. {"Lenovo": {...}}.
func hasOEMKey(raw json.RawMessage, key string) bool {
	if len(raw) == 0 || string(raw) == "null" {
		return false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return false
	}
	for k := range obj {
		if strings.EqualFold(strings.TrimSpace(k), key) {
			return true
		}
	}
	return false
}

func isLenovoServiceRoot(svc *gofish.Service) bool {
	if svc == nil {
		return false
	}
	return isLenovoText(svc.Vendor) ||
		isLenovoText(svc.Product) ||
		hasOEMKey(svc.OEM, "lenovo")
}

func isLenovoSystem(sys *schemas.ComputerSystem) bool {
	if sys == nil {
		return false
	}
	return isLenovoText(sys.Manufacturer) ||
		isLenovoText(sys.Model) ||
		hasOEMKey(sys.OEM, "lenovo")
}

func isLenovoBMC(svc *gofish.Service, sys *schemas.ComputerSystem) bool {
	return isLenovoServiceRoot(svc) || isLenovoSystem(sys)
}

func isLenovoVirtualMediaSlots(cands []vmCandidate) bool {
	for _, cand := range cands {
		if cand.vm == nil {
			continue
		}
		if hasOEMKey(cand.vm.OEM, "lenovo") {
			return true
		}
		if strings.HasPrefix(strings.ToUpper(strings.TrimSpace(cand.vm.ID)), "RDOC") {
			return true
		}
	}
	return false
}

func normalizeEndpoint(raw string) string {
	endpoint := strings.TrimRight(strings.TrimSpace(raw), "/")
	if endpoint == "" {
		return ""
	}
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		endpoint = "https://" + endpoint
	}
	return endpoint
}

// probeServiceRootLenovo performs a lightweight unauthenticated GET /redfish/v1/
// to detect Lenovo XCC/XCC2 before creating a Redfish session. Lenovo XCC/XCC2
// automatically unmounts Virtual Media when the Redfish session that mounted it
// logs out, so detecting Lenovo up front lets MountBootMedia connect with HTTP
// Basic Auth instead of Session Auth. Any error returns false so normal connect
// proceeds unaffected.
func probeServiceRootLenovo(t Target) bool {
	endpoint := normalizeEndpoint(t.Endpoint)
	if endpoint == "" {
		return false
	}
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: t.Insecure, //nolint:gosec // matches Target.Insecure
		},
	}
	defer tr.CloseIdleConnections()

	httpClient := &http.Client{
		Transport: tr,
		Timeout:   10 * time.Second,
	}
	resp, err := httpClient.Get(endpoint + "/redfish/v1/")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return false
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return false
	}
	var root struct {
		Vendor  string          `json:"Vendor"`
		Product string          `json:"Product"`
		OEM     json.RawMessage `json:"Oem"`
	}
	if err := json.Unmarshal(body, &root); err != nil {
		return false
	}
	return isLenovoText(root.Vendor) ||
		isLenovoText(root.Product) ||
		hasOEMKey(root.OEM, "lenovo")
}

// extSlotNumber parses Lenovo external VirtualMedia slot IDs ("EXT1".."EXT4").
func extSlotNumber(id string) (int, bool) {
	u := strings.ToUpper(strings.TrimSpace(id))
	if !strings.HasPrefix(u, "EXT") {
		return 0, false
	}
	n, err := strconv.Atoi(strings.TrimPrefix(u, "EXT"))
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func isRDOCSlot(id string) bool {
	return strings.HasPrefix(strings.ToUpper(strings.TrimSpace(id)), "RDOC")
}

// orderLenovoVirtualMediaCandidates reorders VirtualMedia candidates for Lenovo
// XCC/XCC2 so external remote-mount slots (EXT1..EXT4, free before busy) are
// preferred over console (Remote*) and internal (RDOC*) slots.
func orderLenovoVirtualMediaCandidates(cands []vmCandidate) []vmCandidate {
	type scored struct {
		cand  vmCandidate
		tier  int
		extN  int
		index int
	}

	seenURI := map[string]bool{}
	var items []scored
	for i, cand := range cands {
		if cand.vm == nil {
			continue
		}
		if uri := strings.TrimSpace(cand.vm.ODataID); uri != "" {
			if seenURI[uri] {
				continue
			}
			seenURI[uri] = true
		}
		inserted := derefBool(cand.vm.Inserted)
		extN, isExt := extSlotNumber(cand.vm.ID)
		tier := 5
		switch {
		case isExt && !inserted:
			tier = 0
		case isExt && inserted:
			tier = 1
		case !isRDOCSlot(cand.vm.ID) && supportsCD(cand.vm) && !inserted:
			tier = 2
		case !isRDOCSlot(cand.vm.ID) && supportsCD(cand.vm):
			tier = 3
		case !isRDOCSlot(cand.vm.ID):
			tier = 4
		default:
			tier = 5 // RDOC* last
		}
		items = append(items, scored{
			cand:  cand,
			tier:  tier,
			extN:  extN,
			index: i,
		})
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].tier != items[j].tier {
			return items[i].tier < items[j].tier
		}
		if items[i].tier <= 1 && items[i].extN != items[j].extN {
			return items[i].extN < items[j].extN
		}
		return items[i].index < items[j].index
	})

	out := make([]vmCandidate, 0, len(items))
	for _, it := range items {
		out = append(out, it.cand)
	}
	return out
}

// buildLenovoInsertStrategies puts Inserted=true payloads ahead of image-only.
// On Lenovo XCC/XCC2 slots that lack #VirtualMedia.InsertMedia, gofish falls
// back to PATCH; sending {"Image": url} without "Inserted": true can return
// HTTP 200 without actually mounting the ISO.
func (c *Client) buildLenovoInsertStrategies(vm *schemas.VirtualMedia, imageURL string) []insertStrategy {
	inserted := true
	writeProtected := true
	proto := schemas.HTTPTransferProtocolType
	if strings.HasPrefix(strings.ToLower(imageURL), "https://") {
		proto = schemas.HTTPSTransferProtocolType
	}
	stream := schemas.StreamTransferMethod

	var out []insertStrategy

	if info, err := vm.InsertMediaActionInfo(); err == nil && info != nil && len(info.Parameters) > 0 {
		allowed := map[string]bool{}
		var names []string
		for _, p := range info.Parameters {
			allowed[p.Name] = true
			names = append(names, p.Name)
		}
		c.logf("info", "lenovo virtual-media ActionInfo parameters on %s: %s", vmLabel(vm), strings.Join(names, ", "))
		params := &schemas.VirtualMediaInsertMediaParameters{Image: imageURL}
		if allowed["Inserted"] {
			params.Inserted = &inserted
		}
		if allowed["WriteProtected"] {
			params.WriteProtected = &writeProtected
		}
		if allowed["TransferProtocolType"] {
			params.TransferProtocolType = &proto
		}
		if allowed["TransferMethod"] {
			params.TransferMethod = &stream
		}
		if allowed["MediaType"] {
			params.MediaType = preferredMediaType(vm)
		}
		out = append(out, insertStrategy{name: "actioninfo", params: params})
	}

	out = append(out,
		insertStrategy{
			name: "standard-no-protocol",
			params: &schemas.VirtualMediaInsertMediaParameters{
				Image:          imageURL,
				Inserted:       &inserted,
				WriteProtected: &writeProtected,
			},
		},
		insertStrategy{
			name: "image-and-inserted",
			params: &schemas.VirtualMediaInsertMediaParameters{
				Image:    imageURL,
				Inserted: &inserted,
			},
		},
		insertStrategy{
			name: "standard-with-protocol",
			params: &schemas.VirtualMediaInsertMediaParameters{
				Image:                imageURL,
				Inserted:             &inserted,
				WriteProtected:       &writeProtected,
				TransferProtocolType: &proto,
			},
		},
		insertStrategy{
			name: "stream-with-protocol",
			params: &schemas.VirtualMediaInsertMediaParameters{
				Image:                imageURL,
				Inserted:             &inserted,
				WriteProtected:       &writeProtected,
				TransferProtocolType: &proto,
				TransferMethod:       &stream,
			},
		},
	)

	mt := preferredMediaType(vm)
	out = append(out, insertStrategy{
		name: "vendor-mediatype-" + string(mt),
		params: &schemas.VirtualMediaInsertMediaParameters{
			Image:                imageURL,
			Inserted:             &inserted,
			WriteProtected:       &writeProtected,
			TransferProtocolType: &proto,
			MediaType:            mt,
		},
	})

	if vm.SupportsMediaInsert {
		out = append(out, insertStrategy{
			name:   "image-only",
			params: &schemas.VirtualMediaInsertMediaParameters{Image: imageURL},
		})
	}

	return dedupeStrategies(out)
}

func looksPreconditionRequired(msg string) bool {
	low := strings.ToLower(msg)
	return strings.Contains(low, "428") ||
		strings.Contains(low, "precondition required") ||
		strings.Contains(low, "if-match")
}

// verifyVirtualMediaInserted re-reads the VirtualMedia slot from the BMC to
// confirm Inserted==true after a 2xx insert/PATCH on Lenovo XCC/XCC2.
func (c *Client) verifyVirtualMediaInserted(api *gofish.APIClient, vm *schemas.VirtualMedia) (*schemas.VirtualMedia, bool) {
	if api == nil || vm == nil || strings.TrimSpace(vm.ODataID) == "" {
		return vm, true
	}
	latest := vm
	for attempt := 0; attempt < lenovoVerifyMaxAttempts; attempt++ {
		if attempt > 0 && lenovoVerifyRetryDelay > 0 {
			time.Sleep(lenovoVerifyRetryDelay)
		}
		fresh, err := schemas.GetVirtualMedia(api, vm.ODataID)
		if err != nil {
			c.logf("warn", "lenovo virtual-media verify GET %s failed (try %d/%d): %s",
				vm.ODataID, attempt+1, lenovoVerifyMaxAttempts, shortRedfishErr(err.Error()))
			continue
		}
		latest = fresh
		if derefBool(fresh.Inserted) {
			c.logf("info", "lenovo virtual-media verified inserted=true device=%s image=%q connected=%s",
				vmLabel(fresh), fresh.Image, fresh.ConnectedVia)
			return fresh, true
		}
		c.logf("info", "lenovo virtual-media verify try %d/%d device=%s still inserted=false image=%q",
			attempt+1, lenovoVerifyMaxAttempts, vmLabel(fresh), fresh.Image)
	}
	return latest, false
}

// insertMediaRobustLenovo mounts an ISO on a Lenovo XCC/XCC2 VirtualMedia slot,
// prioritizing Inserted=true payloads, handling ETag/428 if required, and
// verifying Inserted==true via GET before declaring success.
func (c *Client) insertMediaRobustLenovo(
	api *gofish.APIClient,
	vm *schemas.VirtualMedia,
	source string,
	imageURL string,
) (freshVM *schemas.VirtualMedia, method string, attempts []insertAttempt, err error) {
	device := vmLabel(vm)
	c.logf("info", "lenovo virtual-media insert begin device=%s source=%s supports_action=%v image=%s media_types=%v inserted=%v current_image=%q",
		device, source, vm.SupportsMediaInsert, imageURL, vmMediaTypes(vm),
		derefBool(vm.Inserted), vm.Image)

	c.ensureVirtualMediaEmpty(vm)

	// Refresh ETag after any eject so we can supply If-Match if XCC2 requires it.
	if fresh, getErr := schemas.GetVirtualMedia(api, vm.ODataID); getErr == nil && fresh != nil {
		vm = fresh
	}
	vm.DisableEtagMatch(true)

	strategies := c.buildLenovoInsertStrategies(vm, imageURL)
	c.logf("info", "lenovo virtual-media will try %d insert strategies on %s", len(strategies), device)

	var errs []string
	saw412 := false
	for i, s := range strategies {
		c.logf("info", "lenovo virtual-media attempt %d/%d method=%s params={%s} device=%s",
			i+1, len(strategies), s.name, describeInsertParams(s.params), device)
		att := insertAttempt{
			Device: device,
			Source: source,
			Method: s.name,
			Params: describeInsertParams(s.params),
		}
		_, insertErr := vm.InsertMedia(s.params)
		if insertErr != nil && (looksPreconditionRequired(insertErr.Error()) || looksPrecondition(insertErr.Error())) {
			// Some XCC2 firmware revisions require a fresh If-Match ETag.
			if refreshed, getErr := schemas.GetVirtualMedia(api, vm.ODataID); getErr == nil && refreshed != nil {
				vm = refreshed
				vm.DisableEtagMatch(false)
				c.logf("info", "lenovo virtual-media retrying %s on %s with fresh ETag", s.name, device)
				_, insertErr = vm.InsertMedia(s.params)
				vm.DisableEtagMatch(true)
			}
		}
		if insertErr == nil {
			verifiedVM, ok := c.verifyVirtualMediaInserted(api, vm)
			if ok {
				att.OK = true
				attempts = append(attempts, att)
				c.logf("info", "lenovo virtual-media SUCCESS method=%s device=%s", s.name, device)
				return verifiedVM, s.name, attempts, nil
			}
			msg := "BMC returned 2xx but VirtualMedia.Inserted remained false"
			att.Error = msg
			attempts = append(attempts, att)
			errs = append(errs, fmt.Sprintf("%s: %s", s.name, msg))
			c.logf("warn", "lenovo virtual-media attempt %s on %s did not result in Inserted=true — trying next",
				s.name, device)
			continue
		}

		msg := insertErr.Error()
		att.Error = msg
		attempts = append(attempts, att)
		errs = append(errs, fmt.Sprintf("%s: %s", s.name, shortRedfishErr(msg)))
		if looksPrecondition(msg) {
			saw412 = true
		}
		c.logf("warn", "lenovo virtual-media attempt failed method=%s device=%s: %s",
			s.name, device, shortRedfishErr(msg))

		if looksBusySlot(msg) || (looksPrecondition(msg) && i == 0) {
			c.ensureVirtualMediaEmpty(vm)
			vm.DisableEtagMatch(true)
		}
	}

	// Explicit PATCH fallback (full payload first on Lenovo).
	for _, patch := range []struct {
		name string
		body map[string]any
	}{
		{"patch-resource", map[string]any{
			"Image": imageURL, "Inserted": true, "WriteProtected": true,
		}},
		{"patch-image-inserted", map[string]any{
			"Image": imageURL, "Inserted": true,
		}},
	} {
		c.logf("info", "lenovo virtual-media attempt fallback method=%s device=%s", patch.name, device)
		patchAtt := insertAttempt{
			Device: device,
			Source: source,
			Method: patch.name,
			Params: describePatchBody(patch.body),
		}
		patchErr := vm.Patch(vm.ODataID, patch.body)
		if patchErr != nil && (looksPreconditionRequired(patchErr.Error()) || looksPrecondition(patchErr.Error())) {
			if refreshed, getErr := schemas.GetVirtualMedia(api, vm.ODataID); getErr == nil && refreshed != nil {
				vm = refreshed
				vm.DisableEtagMatch(false)
				patchErr = vm.Patch(vm.ODataID, patch.body)
				vm.DisableEtagMatch(true)
			}
		}
		if patchErr == nil {
			verifiedVM, ok := c.verifyVirtualMediaInserted(api, vm)
			if ok {
				patchAtt.OK = true
				attempts = append(attempts, patchAtt)
				c.logf("info", "lenovo virtual-media SUCCESS method=%s device=%s", patch.name, device)
				return verifiedVM, patch.name, attempts, nil
			}
			msg := "BMC returned 2xx on PATCH but VirtualMedia.Inserted remained false"
			patchAtt.Error = msg
			attempts = append(attempts, patchAtt)
			errs = append(errs, fmt.Sprintf("%s: %s", patch.name, msg))
			continue
		}
		msg := patchErr.Error()
		if looksPrecondition(msg) {
			saw412 = true
		}
		patchAtt.Error = msg
		attempts = append(attempts, patchAtt)
		errs = append(errs, fmt.Sprintf("%s: %s", patch.name, shortRedfishErr(msg)))
		c.logf("warn", "lenovo virtual-media fallback failed method=%s device=%s: %s",
			patch.name, device, shortRedfishErr(msg))
	}

	return nil, "", attempts, fmt.Errorf("%s", politeInsertFailure(device, saw412, errs))
}

func sanitizeETagHeader(etag string) string {
	etag = strings.TrimSpace(etag)
	if strings.HasSuffix(etag, `-gzip"`) {
		return strings.TrimSuffix(etag, `-gzip"`) + `"`
	}
	return etag
}

// patchSystemBootDirect PATCHes /redfish/v1/Systems/{id} directly without
// gofish's @Redfish.Settings (/Pending) fallback. On Lenovo XCC/XCC2, falling
// back to /Systems/1/Pending either fails with PropertyNotWritable or silently
// drops the immediate one-time boot override.
func patchSystemBootDirect(api *gofish.APIClient, sys *schemas.ComputerSystem, boot *schemas.Boot) error {
	payload := struct {
		Boot *schemas.Boot `json:"Boot"`
	}{Boot: boot}

	doPatch := func(etag string) error {
		headers := map[string]string{}
		if etag != "" {
			headers["If-Match"] = sanitizeETagHeader(etag)
		}
		resp, err := api.PatchWithHeaders(sys.ODataID, payload, headers)
		if err != nil {
			return err
		}
		return schemas.CleanupHTTPResponse(resp)
	}

	err := doPatch(sys.ODataEtag)
	if err == nil {
		return nil
	}

	// On 412/428 precondition errors, refresh ETag from the BMC and retry.
	if looksPrecondition(err.Error()) || looksPreconditionRequired(err.Error()) {
		if fresh, getErr := schemas.GetComputerSystem(api, sys.ODataID); getErr == nil && fresh != nil {
			sys.ODataEtag = fresh.ODataEtag
			if retryErr := doPatch(fresh.ODataEtag); retryErr == nil {
				return nil
			} else if looksPrecondition(retryErr.Error()) {
				// Last resort if the BMC rejects If-Match altogether.
				return doPatch("")
			} else {
				return retryErr
			}
		}
		if looksPrecondition(err.Error()) {
			return doPatch("")
		}
	}
	return err
}

func bootOverrideMatches(got schemas.Boot, wantTarget string, wantEnabled schemas.BootSourceOverrideEnabled) bool {
	if !strings.EqualFold(string(got.BootSourceOverrideEnabled), string(wantEnabled)) {
		return false
	}
	if wantTarget != "" && !strings.EqualFold(string(got.BootSourceOverrideTarget), wantTarget) {
		return false
	}
	return true
}

// setBootOverrideLenovo configures a one-time (or continuous) boot override on
// Lenovo XCC/XCC2 directly on /redfish/v1/Systems/{id} (never /Pending) and
// verifies via GET that the BMC actually applied the override.
func (c *Client) setBootOverrideLenovo(
	api *gofish.APIClient,
	sys *schemas.ComputerSystem,
	bootTargets []string,
	enabled schemas.BootSourceOverrideEnabled,
) (freshSys *schemas.ComputerSystem, bootTarget string, modeApplied bool, err error) {
	c.logf("info", "lenovo boot override before PATCH: target=%q enabled=%q mode=%q etag=%q",
		sys.Boot.BootSourceOverrideTarget, sys.Boot.BootSourceOverrideEnabled,
		sys.Boot.BootSourceOverrideMode, sys.ODataEtag)

	var lastErr error
	for _, cand := range bootTargets {
		// On UEFI-only V3 servers (e.g. SR650 V3), BootSourceOverrideMode is
		// often read-only and causes PATCH /Systems/1 to fail or reject the
		// whole request. Try with Mode=UEFI first, then immediately retry
		// without Mode on the same target before moving to the next target.
		variants := []struct {
			label string
			boot  *schemas.Boot
			mode  bool
		}{
			{
				label: "mode=UEFI",
				boot: &schemas.Boot{
					BootSourceOverrideTarget:  schemas.BootSource(cand),
					BootSourceOverrideEnabled: enabled,
					BootSourceOverrideMode:    schemas.UEFIBootSourceOverrideMode,
				},
				mode: true,
			},
			{
				label: "no-mode",
				boot: &schemas.Boot{
					BootSourceOverrideTarget:  schemas.BootSource(cand),
					BootSourceOverrideEnabled: enabled,
				},
				mode: false,
			},
		}

		for _, v := range variants {
			// Refresh ETag before each attempt so retries never carry a stale ETag.
			if refreshed, getErr := schemas.GetComputerSystem(api, sys.ODataID); getErr == nil && refreshed != nil {
				sys = refreshed
			}
			patchErr := patchSystemBootDirect(api, sys, v.boot)
			if patchErr != nil {
				lastErr = patchErr
				c.logf("warn", "lenovo set boot target=%s (%s) PATCH failed: %v", cand, v.label, patchErr)
				continue
			}

			// Verify via GET /Systems/{id} that XCC2 actually applied the override.
			fresh, getErr := schemas.GetComputerSystem(api, sys.ODataID)
			if getErr != nil {
				// PATCH succeeded; if read-back fails transiently, log and trust PATCH.
				c.logf("warn", "lenovo set boot target=%s (%s) PATCH ok but verify GET failed: %v", cand, v.label, getErr)
				return sys, cand, v.mode, nil
			}
			sys = fresh
			c.logf("info", "lenovo boot override verify after target=%s (%s): target=%q enabled=%q mode=%q",
				cand, v.label, fresh.Boot.BootSourceOverrideTarget,
				fresh.Boot.BootSourceOverrideEnabled, fresh.Boot.BootSourceOverrideMode)

			if bootOverrideMatches(fresh.Boot, cand, enabled) {
				appliedUEFI := v.mode || strings.EqualFold(string(fresh.Boot.BootSourceOverrideMode), "UEFI")
				return fresh, string(fresh.Boot.BootSourceOverrideTarget), appliedUEFI, nil
			}

			lastErr = fmt.Errorf(
				"BMC accepted PATCH target=%s enabled=%s (%s) but still reports target=%q enabled=%q",
				cand, enabled, v.label,
				fresh.Boot.BootSourceOverrideTarget, fresh.Boot.BootSourceOverrideEnabled,
			)
			c.logf("warn", "lenovo boot override did not stick: %v", lastErr)
		}
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("no boot target candidates")
	}
	return sys, "", false, lastErr
}
