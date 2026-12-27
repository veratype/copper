package redfishx

import (
	"fmt"
	"strings"
	"time"

	"github.com/stmcginnis/gofish"
	"github.com/stmcginnis/gofish/schemas"
)

// Tunable retry/verify delays for post-provision eject (overridden in tests for speed).
var (
	ejectVerifyRetryDelay = 500 * time.Millisecond
	ejectSlotRetryDelay   = 1 * time.Second
)

const (
	ejectVerifyMaxAttempts = 4
	ejectSlotMaxAttempts   = 2
)

// EjectAllVirtualMedia ejects every inserted VirtualMedia slot (manager + system).
// Used after successful OS provision so the next reboot does not re-enter the live ISO
// via virtual CD.
//
// Robustness across vendors (HPE iLO, Supermicro, Lenovo XCC/XCC2, Dell iDRAC):
//   - Deduplicates VirtualMedia slots by ODataID across Managers and Systems.
//   - Skips Lenovo internal read-only RDOC* slots so they never cause false failures.
//   - Retries with a fresh If-Match ETag when a BMC returns 412/428.
//   - Tries both JSON null and empty string "" in PATCH fallbacks.
//   - Re-reads GET /VirtualMedia/{id} after a 2xx eject/PATCH to verify Inserted==false
//     (catches BMCs that return 200 without actually unmounting).
//   - Retries transient busy / host SCSI medium lock failures before reporting error.
func (c *Client) EjectAllVirtualMedia(t Target) (map[string]any, error) {
	c.logf("info", "virtual-media eject-all start bmc=%s", t.Endpoint)

	isLenovo := probeServiceRootLenovo(t)
	basicAuth := isLenovo
	api, err := c.connectWithAuth(t, basicAuth)
	if err != nil {
		return nil, fmt.Errorf("redfish connect: %w", err)
	}
	defer func() {
		closeAPI(api, basicAuth)
	}()

	candidates, err := listVirtualMediaCandidates(api, "")
	if err != nil {
		c.logf("error", "virtual-media eject-all discovery failed: %v", err)
		return nil, err
	}

	results := make([]EjectResult, 0, len(candidates))
	var failN int
	for _, cand := range candidates {
		vm := cand.vm
		res := EjectResult{
			ID:          vm.ID,
			Name:        vm.Name,
			Source:      cand.source,
			Image:       vm.Image,
			WasInserted: derefBool(vm.Inserted),
		}
		// Lenovo XCC/XCC2 internal read-only driver/OS slots (RDOC*) cannot be ejected
		// and must not fail post-provision reboot.
		if isRDOCSlot(vm.ID) {
			res.Ejected = true
			res.Method = "skip-internal"
			results = append(results, res)
			c.logf("info", "virtual-media eject skip internal read-only slot id=%s", vm.ID)
			continue
		}
		if !res.WasInserted && strings.TrimSpace(vm.Image) == "" {
			res.Ejected = true
			res.Method = "already-empty"
			results = append(results, res)
			c.logf("info", "virtual-media eject skip id=%s (already empty)", vm.ID)
			continue
		}

		c.logf("info", "virtual-media eject slot id=%s name=%q source=%s image=%q inserted=%v",
			vm.ID, vm.Name, cand.source, vm.Image, res.WasInserted)

		method, ejectErr := c.ejectSlotRobust(api, vm)
		if ejectErr == nil {
			res.Ejected = true
			res.Method = method
			c.logf("info", "virtual-media eject ok method=%s id=%s", method, vm.ID)
		} else {
			res.Error = fmt.Sprintf("could not eject: %s", shortRedfishErr(ejectErr.Error()))
			failN++
			c.logf("warn", "virtual-media eject incomplete id=%s (%s) — admin can retry or clear in BMC UI",
				vm.ID, shortRedfishErr(ejectErr.Error()))
		}
		results = append(results, res)
	}

	out := map[string]any{
		"ejected": results,
		"ok":      failN == 0,
	}
	if failN > 0 {
		c.logf("warn", "virtual-media eject-all partial bmc=%s cleared=%d failed=%d",
			t.Endpoint, len(results)-failN, failN)
		return out, fmt.Errorf(
			"ejected most slots, but %d still look busy — open BMC virtual media and eject manually if Mount keeps failing",
			failN)
	}
	c.logf("info", "virtual-media eject-all ok bmc=%s slots=%d", t.Endpoint, len(results))
	return out, nil
}

func (c *Client) ejectSlotRobust(api *gofish.APIClient, vm *schemas.VirtualMedia) (string, error) {
	var lastErr error
	cur := vm

	for attempt := 1; attempt <= ejectSlotMaxAttempts; attempt++ {
		if attempt > 1 {
			if ejectSlotRetryDelay > 0 {
				time.Sleep(ejectSlotRetryDelay)
			}
			// Re-read slot before retry; it may already have cleared asynchronously.
			if fresh, err := schemas.GetVirtualMedia(api, cur.ODataID); err == nil && fresh != nil {
				cur = fresh
				if isVirtualMediaEjected(cur) {
					c.logf("info", "virtual-media slot id=%s already empty on retry %d", cur.ID, attempt)
					return "already-empty", nil
				}
			}
			c.logf("info", "virtual-media eject retry %d/%d id=%s", attempt, ejectSlotMaxAttempts, cur.ID)
		}

		// 1) Try standard #VirtualMedia.EjectMedia action.
		cur.DisableEtagMatch(true)
		_, ejectErr := cur.EjectMedia()
		if ejectErr != nil && (looksPreconditionRequired(ejectErr.Error()) || looksPrecondition(ejectErr.Error())) {
			if fresh, getErr := schemas.GetVirtualMedia(api, cur.ODataID); getErr == nil && fresh != nil {
				cur = fresh
				cur.DisableEtagMatch(false)
				c.logf("info", "virtual-media retrying EjectMedia on %s with fresh ETag", cur.ID)
				_, ejectErr = cur.EjectMedia()
				cur.DisableEtagMatch(true)
			}
		}
		if ejectErr == nil {
			verifiedVM, ok := c.verifyVirtualMediaEjected(api, cur)
			if verifiedVM != nil {
				cur = verifiedVM
			}
			if ok {
				return "eject-action", nil
			}
			lastErr = fmt.Errorf("BMC returned 2xx on EjectMedia but VirtualMedia.Inserted remained true")
			c.logf("warn", "virtual-media eject-action id=%s returned 2xx but Inserted remained true — trying PATCH clear", cur.ID)
		} else {
			lastErr = ejectErr
			c.logf("warn", "virtual-media eject-action soft-fail id=%s: %s — trying PATCH clear",
				cur.ID, shortRedfishErr(ejectErr.Error()))
		}

		// 2) PATCH fallback ladder (covers both JSON null and empty string "" for Image,
		// plus fresh If-Match ETag retry on 412/428).
		patches := []map[string]any{
			{"Inserted": false, "Image": nil},
			{"Inserted": false, "Image": ""},
			{"Inserted": false},
			{"Image": nil},
			{"Image": ""},
		}
		for _, body := range patches {
			cur.DisableEtagMatch(true)
			patchErr := cur.Patch(cur.ODataID, body)
			if patchErr != nil && (looksPreconditionRequired(patchErr.Error()) || looksPrecondition(patchErr.Error())) {
				if fresh, getErr := schemas.GetVirtualMedia(api, cur.ODataID); getErr == nil && fresh != nil {
					cur = fresh
					cur.DisableEtagMatch(false)
					c.logf("info", "virtual-media retrying PATCH clear on %s with fresh ETag", cur.ID)
					patchErr = cur.Patch(cur.ODataID, body)
					cur.DisableEtagMatch(true)
				}
			}
			if patchErr != nil {
				lastErr = patchErr
				c.logf("warn", "virtual-media eject PATCH id=%s body=%s: %s",
					cur.ID, describePatchBody(body), shortRedfishErr(patchErr.Error()))
				continue
			}

			verifiedVM, ok := c.verifyVirtualMediaEjected(api, cur)
			if verifiedVM != nil {
				cur = verifiedVM
			}
			if ok {
				return "patch-clear", nil
			}
			lastErr = fmt.Errorf("BMC returned 2xx on PATCH (%s) but VirtualMedia.Inserted remained true", describePatchBody(body))
			c.logf("warn", "virtual-media PATCH (%s) on id=%s returned 2xx but Inserted remained true — trying next",
				describePatchBody(body), cur.ID)
		}
	}

	if lastErr == nil {
		lastErr = fmt.Errorf("virtual media still inserted after eject attempts")
	}
	return "", lastErr
}

func isVirtualMediaEjected(vm *schemas.VirtualMedia) bool {
	if vm == nil {
		return true
	}
	if vm.Inserted != nil {
		return !*vm.Inserted
	}
	return strings.TrimSpace(vm.Image) == ""
}

// verifyVirtualMediaEjected re-reads GET /VirtualMedia/{id} to confirm that the
// BMC actually unmounted the ISO (Inserted==false). If every GET transiently fails
// after a 2xx eject, logs a warning and trusts the 2xx; if GET succeeds and still
// reports Inserted==true, returns false so the caller tries the next strategy.
func (c *Client) verifyVirtualMediaEjected(api *gofish.APIClient, vm *schemas.VirtualMedia) (*schemas.VirtualMedia, bool) {
	if api == nil || vm == nil || strings.TrimSpace(vm.ODataID) == "" {
		return vm, true
	}
	latest := vm
	gotFresh := false
	for attempt := 0; attempt < ejectVerifyMaxAttempts; attempt++ {
		if attempt > 0 && ejectVerifyRetryDelay > 0 {
			time.Sleep(ejectVerifyRetryDelay)
		}
		fresh, err := schemas.GetVirtualMedia(api, vm.ODataID)
		if err != nil {
			c.logf("warn", "virtual-media eject verify GET %s failed (try %d/%d): %s",
				vm.ODataID, attempt+1, ejectVerifyMaxAttempts, shortRedfishErr(err.Error()))
			continue
		}
		gotFresh = true
		latest = fresh
		if isVirtualMediaEjected(fresh) {
			c.logf("info", "virtual-media eject verified inserted=false device=%s image=%q",
				vmLabel(fresh), fresh.Image)
			return fresh, true
		}
		c.logf("info", "virtual-media eject verify try %d/%d device=%s still inserted=true image=%q",
			attempt+1, ejectVerifyMaxAttempts, vmLabel(fresh), fresh.Image)
	}
	if !gotFresh {
		c.logf("warn", "virtual-media eject verify could not GET %s — trusting 2xx eject reply", vm.ODataID)
		return latest, true
	}
	return latest, false
}
