package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"copper_control_plane/internal/jobs"
	"copper_control_plane/internal/storage"
	"copper_control_plane/internal/store"

	"copper_dhcp"
)

const (
	liveOSClaimSource       = "live_os"
	liveOSClaimSSHTries     = 3 // retries for manual Resolve
	liveOSSSHAttemptTimeout = 20 * time.Second
)

// Tunables & seams for realistic unit tests (defaults are production values).
var (
	liveOSClaimInitialDelay = 20 * time.Second // let BMC reboot begin before probing pre-existing leases
	liveOSClaimPollInterval = 15 * time.Second // poll interval while waiting for baremetal POST + ISO boot + DHCP
	liveOSClaimMaxWait      = 5 * time.Minute  // overall wait budget inside mount job (bounded by ctx)
	liveOSClaimResolveRetry = 5 * time.Second  // pause between manual Resolve SSH retries
	liveOSPreRebootSkew     = 30 * time.Second // uptime > elapsed+skew proves host has not rebooted yet

	liveClaimRunSSH   = storage.RunSSH
	liveClaimListNICs = storage.ListNICs
	liveClaimSleep    = sleepCtx
	liveClaimNow      = time.Now
)

// waitAndClaimLiveOSNICs runs inside the mount job (same per-server lock — do
// not take WithServer again). Algorithm:
//
//  1. Wait a brief initial grace period so the BMC reboot actually starts.
//  2. Poll Data DHCP leases across the boot window (up to liveOSClaimMaxWait / ctx)
//     for known IPs (MAC in this server's inventory or bindings) and orphan IPs.
//  3. SSH (checking /proc/uptime to ignore a stale pre-reboot OS), list claimable
//     host NICs, and read DMI FRUs via root / sudo -n.
//  4. Prove ownership via chassis/product/board serial, UUID (both SMBIOS/RFC4122
//     byte orders), or known host NIC MACs.
//  5. Merge claimable live NICs into inventory network[] and persist a lease binding.
//
// Forgiving: SSH/mismatch failures skip or retry appropriately. Mount stays ok if claim fails.
func (s *Server) waitAndClaimLiveOSNICs(ctx context.Context, srv *store.Server, progress jobs.Progress) (int, error) {
	creds, err := s.store.GetLiveOSSSH()
	if err != nil {
		return 0, err
	}
	sc := storage.Creds{Username: creds.Username, Password: creds.Password, Port: creds.Port}
	if err := sc.Validate(); err != nil {
		return 0, fmt.Errorf("live OS SSH not configured: %w", err)
	}

	snap, err := s.store.GetSnapshot(srv.ID, "inventory")
	if err != nil {
		return 0, err
	}
	invPayload := ""
	if snap != nil {
		invPayload = snap.Payload
	}
	ident := inventoryHostIdentity(invPayload)
	known := inventoryMACSet(invPayload)
	bmcMACs := collectBMCMACsFromJSON(invPayload)
	if !ident.hasAny() && len(known) == 0 {
		return 0, fmt.Errorf("no inventory MACs/chassis_serial/serial/uuid — run Inventory first")
	}

	startedAt := liveClaimNow()
	deadline := startedAt.Add(liveOSClaimMaxWait)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}

	if progress != nil {
		progress("live-os", fmt.Sprintf("claim: known_macs=%d chassis_serial=%q serial=%q (waiting up to %s for live OS)",
			len(known), ident.primaryChassisSerial(), ident.Serial, deadline.Sub(startedAt).Round(time.Second)))
	}

	if liveOSClaimInitialDelay > 0 {
		wait := liveOSClaimInitialDelay
		if rem := deadline.Sub(liveClaimNow()); rem < wait {
			wait = rem
		}
		if wait > 0 {
			if progress != nil {
				progress("live-os", fmt.Sprintf("waiting %s for BMC reboot to take effect", wait.Round(time.Second)))
			}
			if err := liveClaimSleep(ctx, wait); err != nil {
				return 0, fmt.Errorf("cancelled during NIC claim: %w", err)
			}
		}
	}

	// mismatchedIPMAC records IPs we positively identified (with a successful
	// DMI+NIC read) as belonging to a *different* baremetal for a given MAC.
	// If DHCP later reassigns the IP to another MAC, we will probe it again.
	mismatchedIPMAC := map[string]string{}
	round := 0

	for {
		if err := ctx.Err(); err != nil {
			return 0, fmt.Errorf("cancelled during NIC claim: %w", err)
		}
		round++

		knownIPs, orphanIPs, orphanMACs := s.dataPlaneClaimTargets(srv.ID, known)
		if progress != nil {
			progress("live-os", fmt.Sprintf("round %d: known_ips=%d orphan_ips=%d orphan_macs=%d",
				round, len(knownIPs), len(orphanIPs), len(orphanMACs)))
		}

		candidates := append([]dataPlaneCandidate{}, knownIPs...)
		candidates = append(candidates, orphanIPs...)

		for _, c := range candidates {
			if err := ctx.Err(); err != nil {
				return 0, fmt.Errorf("cancelled during NIC claim: %w", err)
			}
			if prevMAC, skipped := mismatchedIPMAC[c.IP]; skipped && (c.MAC == "" || prevMAC == c.MAC) {
				continue
			}

			if progress != nil {
				progress("live-os", fmt.Sprintf("SSH %s (%s)", c.IP, c.Via))
			}

			host := storage.Host{IP: c.IP, Creds: sc}
			uptimeSec, okUptime, sshErr := probeLiveOSReady(ctx, host)
			if sshErr != nil {
				if progress != nil {
					progress("live-os", fmt.Sprintf("SSH %s not ready: %v", c.IP, sshErr))
				}
				continue
			}
			elapsedSec := int(liveClaimNow().Sub(startedAt).Seconds())
			preReboot := okUptime && uptimeSec > elapsedSec+int(liveOSPreRebootSkew.Seconds())
			if c.Known && preReboot {
				if progress != nil {
					progress("live-os", fmt.Sprintf("skip %s for now — host has not rebooted yet (uptime %ds > %ds since mount)", c.IP, uptimeSec, elapsedSec))
				}
				continue
			}

			nicCtx, nicCancel := context.WithTimeout(ctx, liveOSSSHAttemptTimeout)
			nics, nicErr := liveClaimListNICs(nicCtx, host)
			nicCancel()
			if nicErr != nil {
				if progress != nil {
					progress("live-os", fmt.Sprintf("NIC list %s failed: %v", c.IP, nicErr))
				}
				continue
			}

			dmiCtx, dmiCancel := context.WithTimeout(ctx, liveOSSSHAttemptTimeout)
			dmi, dmiErr := readLiveOSDMI(dmiCtx, host)
			dmiCancel()
			if dmiErr != nil && progress != nil {
				progress("live-os", fmt.Sprintf("DMI read %s failed: %v", c.IP, dmiErr))
			}

			claimNICs := filterClaimableLiveNICs(nics, c.MAC, bmcMACs)
			if !liveHostMatchesServer(claimNICs, dmi, known, ident) {
				if dmiErr != nil {
					// Do not blacklist this IP when DMI failed (e.g. timeout/sudo) — allow retry.
					if progress != nil {
						progress("live-os", fmt.Sprintf("no match on %s with failed DMI — will retry", c.IP))
					}
					continue
				}
				if progress != nil {
					progress("live-os", fmt.Sprintf("skip %s — not this server (no chassis_serial/MAC/DMI match)", c.IP))
				}
				mismatchedIPMAC[c.IP] = c.MAC
				continue
			}
			if preReboot {
				if progress != nil {
					progress("live-os", fmt.Sprintf("skip %s for now — matched server has not rebooted yet (uptime %ds > %ds since mount)", c.IP, uptimeSec, elapsedSec))
				}
				continue
			}

			// Re-read latest inventory snapshot before merging so we never clobber concurrent metadata.
			latestPayload := invPayload
			if freshSnap, serr := s.store.GetSnapshot(srv.ID, "inventory"); serr == nil && freshSnap != nil && strings.TrimSpace(freshSnap.Payload) != "" {
				latestPayload = freshSnap.Payload
			}
			added, newPayload, mergeErr := mergeLiveOSNICsIntoInventoryWithLease(latestPayload, claimNICs, c.MAC)
			if mergeErr != nil {
				return 0, mergeErr
			}
			claimedOrphans := countOrphanHits(claimNICs, orphanMACs)
			if added > 0 {
				if err := s.store.SaveSnapshot(srv.ID, "inventory", newPayload); err != nil {
					return 0, fmt.Errorf("save inventory: %w", err)
				}
				if err := s.store.RefreshHardwareFactsFromInventory(srv.ID, newPayload); err != nil {
					return 0, fmt.Errorf("hardware facts: %w", err)
				}
			}
			if c.MAC != "" {
				if nm, ok := normalizeHostEthernetMAC(c.MAC); ok {
					_ = s.store.UpsertDataLeaseBinding(nm, store.DataLeaseBinding{
						ServerID:   srv.ID,
						ServerName: srv.Name,
						IP:         c.IP,
					})
				}
			}
			s.markClaimTaken(srv.ID, c.IP)
			if progress != nil {
				progress("live-os", fmt.Sprintf("matched via %s; added %d MAC(s) (%d were orphans)", c.Via, added, claimedOrphans))
			}
			return added, nil
		}

		rem := deadline.Sub(liveClaimNow())
		if rem <= 0 {
			break
		}
		wait := liveOSClaimPollInterval
		if rem < wait {
			wait = rem
		}
		if progress != nil {
			if len(candidates) == 0 {
				progress("live-os", fmt.Sprintf("no data DHCP candidates yet — waiting %s (%s left)", wait.Round(time.Second), rem.Round(time.Second)))
			} else {
				progress("live-os", fmt.Sprintf("round %d done — waiting %s for live OS / DHCP (%s left)", round, wait.Round(time.Second), rem.Round(time.Second)))
			}
		}
		if err := liveClaimSleep(ctx, wait); err != nil {
			return 0, fmt.Errorf("cancelled during NIC claim: %w", err)
		}
	}

	return 0, fmt.Errorf("could not claim NICs after %d round(s) (%s)", round, liveClaimNow().Sub(startedAt).Round(time.Second))
}

// probeLiveOSReady verifies SSH is responsive and returns /proc/uptime seconds (when available).
func probeLiveOSReady(ctx context.Context, host storage.Host) (uptimeSec int, hasUptime bool, err error) {
	probeCtx, cancel := context.WithTimeout(ctx, liveOSSSHAttemptTimeout)
	defer cancel()
	out, err := liveClaimRunSSH(probeCtx, host.IP, host.Creds, `bash -lc 'echo copper-ok; awk "{print int(\$1)}" /proc/uptime 2>/dev/null || true'`)
	if err != nil {
		return 0, false, err
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "copper-ok" {
			continue
		}
		if n, perr := strconv.Atoi(line); perr == nil && n >= 0 {
			return n, true, nil
		}
	}
	return 0, false, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

type dataPlaneCandidate struct {
	IP    string
	MAC   string
	Via   string
	Known bool
}

// dataPlaneClaimTargets returns SSH targets for this server: leases/reservations
// for known inventory MACs (or admin lease bindings for serverID), then orphan
// leases (excluding MACs bound to another server via inventory or data_lease_bindings).
func (s *Server) dataPlaneClaimTargets(serverID int64, known map[string]struct{}) (knownIPs, orphanIPs []dataPlaneCandidate, orphanMACs map[string]struct{}) {
	leases, _ := s.dataDHCPLeases()
	globalKnown := s.allInventoryMACSet()
	var bindings map[string]store.DataLeaseBinding
	if s.store != nil {
		bindings, _ = s.store.GetDataLeaseBindings()
	}
	orphanMACs = map[string]struct{}{}

	seenKnown := map[string]struct{}{}
	seenOrphan := map[string]struct{}{}
	addKnown := func(ip, mac, via string) {
		ip = strings.TrimSpace(ip)
		if ip == "" {
			return
		}
		if _, ok := seenKnown[ip]; ok {
			return
		}
		seenKnown[ip] = struct{}{}
		knownIPs = append(knownIPs, dataPlaneCandidate{IP: ip, MAC: mac, Via: via, Known: true})
	}
	addOrphan := func(ip, mac, via string) {
		ip = strings.TrimSpace(ip)
		if ip == "" {
			return
		}
		orphanMACs[strings.ToLower(mac)] = struct{}{}
		if _, ok := seenOrphan[ip]; ok {
			return
		}
		seenOrphan[ip] = struct{}{}
		orphanIPs = append(orphanIPs, dataPlaneCandidate{IP: ip, MAC: mac, Via: via})
	}

	for _, l := range leases {
		ip := leaseIPString(l)
		mac, ok := normalizeHostEthernetMAC(l.MAC)
		if !ok || ip == "" {
			continue
		}
		if b, bound := bindings[mac]; bound && b.ServerID > 0 {
			if serverID > 0 && b.ServerID == serverID {
				addKnown(ip, mac, "bound-lease "+mac)
			}
			continue // bound to another server
		}
		if _, ok := known[mac]; ok {
			addKnown(ip, mac, "known-lease "+mac)
			continue
		}
		if _, ok := globalKnown[mac]; ok {
			continue // another server's inventory MAC
		}
		addOrphan(ip, mac, "orphan-lease "+mac)
	}

	if s.store != nil {
		if cfg, err := s.store.GetLocalDHCPConfig(); err == nil {
			for _, r := range cfg.Reservations {
				mac, ok := normalizeHostEthernetMAC(r.MAC)
				if !ok {
					continue
				}
				if _, ok := known[mac]; !ok {
					continue
				}
				addKnown(strings.TrimSpace(r.IP), mac, "known-reservation "+mac)
			}
		}
	}
	return knownIPs, orphanIPs, orphanMACs
}

type claimNICsResult struct {
	ServerID   int64  `json:"server_id"`
	ServerName string `json:"server_name"`
	Added      int    `json:"added"`
	LeaseIP    string `json:"lease_ip"`
	LeaseMAC   string `json:"lease_mac,omitempty"`
}

// claimNICsFromLeaseIP SSHs to a data-plane IP (usually an orphan lease), finds
// which inventory server owns the host, then merges live NICs into that server's
// inventory. Matched servers are omitted from later Resolve searches for *other*
// baremetals, while stale/expired claim entries are pruned and same-host multi-NIC
// leases are still allowed to match their own baremetal.
func (s *Server) claimNICsFromLeaseIP(ctx context.Context, leaseIP, leaseMAC string, progress jobs.Progress) (claimNICsResult, error) {
	out := claimNICsResult{LeaseIP: strings.TrimSpace(leaseIP), LeaseMAC: strings.TrimSpace(leaseMAC)}
	if out.LeaseIP == "" {
		return out, fmt.Errorf("lease IP required")
	}
	creds, err := s.store.GetLiveOSSSH()
	if err != nil {
		return out, err
	}
	sc := storage.Creds{Username: creds.Username, Password: creds.Password, Port: creds.Port}
	if err := sc.Validate(); err != nil {
		return out, fmt.Errorf("live OS SSH not configured: %w", err)
	}

	host := storage.Host{IP: out.LeaseIP, Creds: sc}
	var lastErr error
	var lastDMIErr error
	var nics []storage.NICInfo
	var dmi liveDMI
	for try := 1; try <= liveOSClaimSSHTries; try++ {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if progress != nil {
			progress("claim", fmt.Sprintf("SSH %s try %d/%d", out.LeaseIP, try, liveOSClaimSSHTries))
		}
		probeCtx, probeCancel := context.WithTimeout(ctx, liveOSSSHAttemptTimeout)
		_, sshErr := liveClaimRunSSH(probeCtx, host.IP, host.Creds, "echo copper-ok")
		probeCancel()
		if sshErr != nil {
			lastErr = sshErr
			if progress != nil {
				progress("claim", fmt.Sprintf("SSH failed: %v", sshErr))
			}
			if try < liveOSClaimSSHTries {
				_ = liveClaimSleep(ctx, liveOSClaimResolveRetry)
			}
			continue
		}

		nicCtx, nicCancel := context.WithTimeout(ctx, liveOSSSHAttemptTimeout)
		var nicErr error
		nics, nicErr = liveClaimListNICs(nicCtx, host)
		nicCancel()
		if nicErr != nil {
			lastErr = nicErr
			if progress != nil {
				progress("claim", fmt.Sprintf("NIC list failed: %v", nicErr))
			}
			if try < liveOSClaimSSHTries {
				_ = liveClaimSleep(ctx, liveOSClaimResolveRetry)
			}
			continue
		}

		dmiCtx, dmiCancel := context.WithTimeout(ctx, liveOSSSHAttemptTimeout)
		var dmiErr error
		dmi, dmiErr = readLiveOSDMI(dmiCtx, host)
		dmiCancel()
		lastDMIErr = dmiErr
		if progress != nil {
			if dmiErr != nil {
				progress("claim", fmt.Sprintf("live DMI failed (%v); nics=%d", dmiErr, len(nics)))
			} else {
				progress("claim", fmt.Sprintf("live DMI chassis_serial=%q product_serial=%q uuid=%q board_serial=%q nics=%d",
					dmi.ChassisSerial, dmi.ProductSerial, dmi.ProductUUID, dmi.BoardSerial, len(nics)))
			}
		}

		// Retry when DMI failed/empty or NICs empty (except on final attempt, where
		// we still attempt MAC-based matching if NICs were returned).
		if (len(nics) == 0 || dmiErr != nil || !dmi.hasAny()) && try < liveOSClaimSSHTries {
			// If we got NICs and no DMI error (just empty DMI), still check once whether
			// a known MAC already identifies the server before retrying.
			if len(nics) > 0 && dmiErr == nil {
				lastErr = nil
				break
			}
			if dmiErr != nil {
				lastErr = dmiErr
			} else {
				lastErr = fmt.Errorf("empty NIC/DMI probe")
			}
			if progress != nil {
				progress("claim", fmt.Sprintf("retrying probe: %v", lastErr))
			}
			_ = liveClaimSleep(ctx, liveOSClaimResolveRetry)
			continue
		}
		lastErr = nil
		break
	}
	if lastErr != nil && len(nics) == 0 {
		return out, fmt.Errorf("SSH to %s: %w", out.LeaseIP, lastErr)
	}
	if len(nics) == 0 {
		return out, fmt.Errorf("no NICs returned from %s", out.LeaseIP)
	}

	claimNICs := filterClaimableLiveNICs(nics, out.LeaseMAC, nil)
	if len(claimNICs) == 0 {
		return out, fmt.Errorf("no claimable Ethernet NICs returned from %s", out.LeaseIP)
	}

	// Serialize match + markClaimTaken so concurrent Resolve jobs (ServerID=0)
	// cannot both match the same baremetal in the same wave.
	s.claimMatchMu.Lock()
	exclude := s.claimExcludeIDs(out.LeaseIP)
	if progress != nil && len(exclude) > 0 {
		progress("claim", fmt.Sprintf("omitting %d already-claimed baremetal(s) from search", len(exclude)))
	}
	srv, invPayload, matchErr := s.matchLiveHostToServer(claimNICs, dmi, exclude)
	if matchErr != nil && len(exclude) > 0 {
		// Same-host multi-NIC check: if one of the excluded servers' active lease IP/MAC
		// is literally present on this live host's NICs, it is the same baremetal's 2nd NIC.
		if sameHostID := s.findSameHostExcludedServer(claimNICs, exclude); sameHostID > 0 {
			relaxed := map[int64]struct{}{}
			for id := range exclude {
				if id != sameHostID {
					relaxed[id] = struct{}{}
				}
			}
			if s2, p2, e2 := s.matchLiveHostToServer(claimNICs, dmi, relaxed); e2 == nil {
				srv, invPayload, matchErr = s2, p2, nil
			}
		}
	}
	if matchErr == nil && srv != nil {
		s.markClaimTaken(srv.ID, out.LeaseIP)
	}
	s.claimMatchMu.Unlock()

	if matchErr != nil {
		if lastDMIErr != nil {
			return out, fmt.Errorf("%w (DMI read error: %v)", matchErr, lastDMIErr)
		}
		return out, matchErr
	}
	out.ServerID = srv.ID
	out.ServerName = srv.Name
	if progress != nil {
		progress("claim", fmt.Sprintf("matched server %s — merging NICs into inventory", srv.Name))
	}

	added := 0
	err = s.withServerLock(ctx, srv.ID, func(locked context.Context) error {
		snap, err := s.store.GetSnapshot(srv.ID, "inventory")
		if err != nil {
			return err
		}
		payload := invPayload
		if snap != nil && strings.TrimSpace(snap.Payload) != "" {
			payload = snap.Payload
		}
		bmcMACs := collectBMCMACsFromJSON(payload)
		filteredForServer := filterClaimableLiveNICs(nics, out.LeaseMAC, bmcMACs)
		n, newPayload, err := mergeLiveOSNICsIntoInventoryWithLease(payload, filteredForServer, out.LeaseMAC)
		if err != nil {
			return err
		}
		added = n
		if n > 0 {
			if err := s.store.SaveSnapshot(srv.ID, "inventory", newPayload); err != nil {
				return err
			}
			if err := s.store.RefreshHardwareFactsFromInventory(srv.ID, newPayload); err != nil {
				return fmt.Errorf("hardware facts: %w", err)
			}
		}
		// Persist admin-visible binding so Unassign can clear a wrong Resolve.
		bindMAC := out.LeaseMAC
		if bindMAC == "" && len(filteredForServer) > 0 {
			bindMAC = filteredForServer[0].MAC
		}
		if bindMAC != "" {
			if nm, ok := normalizeHostEthernetMAC(bindMAC); ok {
				_ = s.store.UpsertDataLeaseBinding(nm, store.DataLeaseBinding{
					ServerID:   srv.ID,
					ServerName: srv.Name,
					IP:         out.LeaseIP,
				})
			}
		}
		return nil
	})
	if err != nil {
		return out, err
	}
	out.Added = added
	if progress != nil {
		progress("claim", fmt.Sprintf("done: %s added %d MAC(s)", srv.Name, added))
	}
	return out, nil
}

// findSameHostExcludedServer returns an excluded server ID if the live host's
// NICs prove it is the exact same physical machine (another NIC on the live host
// currently holds that excluded server's claimed lease IP or lease MAC).
func (s *Server) findSameHostExcludedServer(nics []storage.NICInfo, exclude map[int64]struct{}) int64 {
	if len(exclude) == 0 || len(nics) == 0 {
		return 0
	}
	hostIPs := map[string]struct{}{}
	hostMACs := map[string]struct{}{}
	for _, n := range nics {
		if m, ok := normalizeHostEthernetMAC(n.MAC); ok {
			hostMACs[m] = struct{}{}
		}
		for _, cidr := range n.Addresses {
			ip := strings.TrimSpace(cidr)
			if i := strings.IndexByte(ip, '/'); i >= 0 {
				ip = ip[:i]
			}
			if ip != "" {
				hostIPs[ip] = struct{}{}
			}
		}
	}

	leaseMACByIP := map[string]string{}
	if s.localDHCP != nil || s.store != nil {
		if leases, err := s.dataDHCPLeases(); err == nil {
			for _, l := range leases {
				if ip := leaseIPString(l); ip != "" {
					if m, ok := normalizeHostEthernetMAC(l.MAC); ok {
						leaseMACByIP[ip] = m
					}
				}
			}
		}
	}

	s.claimTakenMu.Lock()
	defer s.claimTakenMu.Unlock()
	for id := range exclude {
		takenIP := s.claimTakenByIP[id]
		if takenIP == "" {
			continue
		}
		if _, ok := hostIPs[takenIP]; ok {
			return id
		}
		if mac := leaseMACByIP[takenIP]; mac != "" {
			if _, ok := hostMACs[mac]; ok {
				return id
			}
		}
	}
	return 0
}

// claimExcludeIDs returns server IDs already claimed by another active lease IP.
// When Data DHCP leases are available, stale entries whose lease IP has expired
// or disappeared are automatically pruned so re-leased servers are never locked out.
func (s *Server) claimExcludeIDs(leaseIP string) map[int64]struct{} {
	var activeIPs map[string]struct{}
	if s.localDHCP != nil || s.store != nil {
		if leases, err := s.dataDHCPLeases(); err == nil {
			activeIPs = map[string]struct{}{}
			for _, l := range leases {
				if ip := leaseIPString(l); ip != "" {
					activeIPs[ip] = struct{}{}
				}
			}
		}
	}

	s.claimTakenMu.Lock()
	defer s.claimTakenMu.Unlock()
	out := map[int64]struct{}{}
	for id, ip := range s.claimTakenByIP {
		if ip == "" {
			delete(s.claimTakenByIP, id)
			continue
		}
		if activeIPs != nil {
			if _, stillActive := activeIPs[ip]; !stillActive {
				delete(s.claimTakenByIP, id)
				continue
			}
		}
		if ip != leaseIP {
			out[id] = struct{}{}
		}
	}
	return out
}

func (s *Server) markClaimTaken(serverID int64, leaseIP string) {
	if serverID <= 0 || strings.TrimSpace(leaseIP) == "" {
		return
	}
	s.claimTakenMu.Lock()
	defer s.claimTakenMu.Unlock()
	if s.claimTakenByIP == nil {
		s.claimTakenByIP = map[int64]string{}
	}
	s.claimTakenByIP[serverID] = strings.TrimSpace(leaseIP)
}

// matchLiveHostToServer finds the inventory server that owns this live host.
// excludeIDs are baremetals already claimed by another lease IP — omitted from search.
// If more than one remaining server matches, refuse to guess.
func (s *Server) matchLiveHostToServer(nics []storage.NICInfo, dmi liveDMI, excludeIDs map[int64]struct{}) (*store.Server, string, error) {
	servers, err := s.store.ListServers()
	if err != nil {
		return nil, "", err
	}
	type hit struct {
		srv     *store.Server
		payload string
	}
	var hits []hit
	for i := range servers {
		srv := &servers[i]
		if excludeIDs != nil {
			if _, skip := excludeIDs[srv.ID]; skip {
				continue
			}
		}
		snap, err := s.store.GetSnapshot(srv.ID, "inventory")
		if err != nil || snap == nil || strings.TrimSpace(snap.Payload) == "" {
			continue
		}
		known := inventoryMACSet(snap.Payload)
		ident := inventoryHostIdentity(snap.Payload)
		if !ident.hasAny() && len(known) == 0 {
			continue
		}
		bmcMACs := collectBMCMACsFromJSON(snap.Payload)
		filteredNICs := filterClaimableLiveNICs(nics, "", bmcMACs)
		if liveHostMatchesServer(filteredNICs, dmi, known, ident) {
			hits = append(hits, hit{srv: srv, payload: snap.Payload})
		}
	}
	if len(hits) == 0 {
		return nil, "", fmt.Errorf("no inventory server matched chassis_serial/MACs/DMI on this host — run Inventory on candidates first")
	}
	if len(hits) > 1 {
		names := make([]string, 0, len(hits))
		for _, h := range hits {
			names = append(names, h.srv.Name)
		}
		return nil, "", fmt.Errorf("ambiguous host identity — matched %d servers (%s); re-run Inventory", len(hits), strings.Join(names, ", "))
	}
	return hits[0].srv, hits[0].payload, nil
}

func countOrphanHits(nics []storage.NICInfo, orphanMACs map[string]struct{}) int {
	if len(orphanMACs) == 0 {
		return 0
	}
	n := 0
	for _, nic := range nics {
		mac, ok := normalizeHostEthernetMAC(nic.MAC)
		if !ok {
			continue
		}
		if _, ok := orphanMACs[mac]; ok {
			n++
		}
	}
	return n
}

func (s *Server) dataDHCPLeases() ([]copper_dhcp.Lease, error) {
	if s.localDHCP != nil {
		return s.localDHCP.Leases(), nil
	}
	if s.store != nil {
		return s.store.ListDataDHCPLeases()
	}
	return nil, nil
}

func leaseIPString(l copper_dhcp.Lease) string {
	if l.IP == nil {
		return ""
	}
	return l.IP.String()
}

// isClaimableHostNIC decides whether a live-OS interface should be used for
// baremetal identity matching and merged into inventory network[].
// It filters out loopback, non-48-bit/multicast/zero MACs, non-Ethernet links,
// virtual bridges/tunnels/veths, USB host-to-BMC virtual NICs, and BMC MACs.
// Exception: if a NIC's MAC literally equals leaseMAC (and is not a BMC MAC),
// it is kept because Data DHCP actually leased that interface on the data plane.
func isClaimableHostNIC(n storage.NICInfo, leaseMAC string, bmcMACs map[string]struct{}) bool {
	name := strings.ToLower(strings.TrimSpace(n.Name))
	if name == "lo" {
		return false
	}
	mac, ok := normalizeHostEthernetMAC(n.MAC)
	if !ok {
		return false
	}
	if bmcMACs != nil {
		if _, isBMC := bmcMACs[mac]; isBMC {
			return false
		}
	}
	if leaseMAC != "" {
		if lm, ok := normalizeHostEthernetMAC(leaseMAC); ok && lm == mac {
			return true
		}
	}
	if typ := strings.ToLower(strings.TrimSpace(n.Type)); typ != "" && typ != "ether" {
		return false
	}
	if n.Virtual {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(n.Bus), "usb") {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(n.Driver)) {
	case "cdc_ether", "rndis_host", "cdc_eem", "cdc_ncm", "cdc_mbim", "usbnet", "qmi_wwan":
		return false
	}
	for _, pfx := range []string{"usb", "docker", "virbr", "veth", "br-", "dummy", "sit", "tun", "tap", "wg", "idrac", "ilo"} {
		if strings.HasPrefix(name, pfx) {
			return false
		}
	}
	return true
}

func filterClaimableLiveNICs(nics []storage.NICInfo, leaseMAC string, bmcMACs map[string]struct{}) []storage.NICInfo {
	out := make([]storage.NICInfo, 0, len(nics))
	for _, n := range nics {
		if isClaimableHostNIC(n, leaseMAC, bmcMACs) {
			out = append(out, n)
		}
	}
	return out
}

// hostIdentity is inventory-side proof for a baremetal.
// ChassisSerials / BoardSerials come from Redfish Chassis[] — never from servers.chassis_id.
// Supermicro (and similar) often have DIFFERENT system vs chassis vs board FRUs;
// Resolve must keep all of them so live DMI can hit any one.
type hostIdentity struct {
	Serial         string   // system.serial_number → DMI product_serial
	UUID           string   // system.uuid → DMI product_uuid
	ChassisSerials []string // chassis[].serial_number → DMI chassis_serial
	BoardSerials   []string // chassis[].board_serial → DMI board_serial
}

func (h hostIdentity) hasAny() bool {
	return h.Serial != "" || h.UUID != "" || len(h.ChassisSerials) > 0 || len(h.BoardSerials) > 0
}

func (h hostIdentity) primaryChassisSerial() string {
	if len(h.ChassisSerials) == 0 {
		return ""
	}
	return h.ChassisSerials[0]
}

func inventoryHostIdentity(payload string) hostIdentity {
	var inv struct {
		System struct {
			SerialNumber string `json:"serial_number"`
			UUID         string `json:"uuid"`
		} `json:"system"`
		Chassis []struct {
			SerialNumber string `json:"serial_number"`
			BoardSerial  string `json:"board_serial"`
		} `json:"chassis"`
	}
	_ = json.Unmarshal([]byte(payload), &inv)
	out := hostIdentity{
		Serial: usableIdentity(inv.System.SerialNumber),
		UUID:   usableIdentity(inv.System.UUID),
	}
	seen := map[string]struct{}{}
	add := func(dst *[]string, raw string) {
		sn := usableIdentity(raw)
		if sn == "" {
			return
		}
		key := strings.ToLower(sn)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		*dst = append(*dst, sn)
	}
	for _, ch := range inv.Chassis {
		add(&out.ChassisSerials, ch.SerialNumber)
		add(&out.BoardSerials, ch.BoardSerial)
	}
	return out
}

func inventoryMACSet(payload string) map[string]struct{} {
	out := map[string]struct{}{}
	for _, mac := range collectHostMACsFromJSON(payload) {
		out[strings.ToLower(mac)] = struct{}{}
	}
	return out
}

func (s *Server) allInventoryMACSet() map[string]struct{} {
	out := map[string]struct{}{}
	for _, n := range s.listInventoryHostNICs() {
		out[strings.ToLower(n.MAC)] = struct{}{}
	}
	return out
}

type liveDMI struct {
	ProductSerial string
	ProductUUID   string
	ChassisSerial string
	BoardSerial   string
}

func (d liveDMI) hasAny() bool {
	return d.ProductSerial != "" || d.ProductUUID != "" || d.ChassisSerial != "" || d.BoardSerial != ""
}

const readLiveOSDMIScript = `
if [ "$(id -u)" -eq 0 ]; then
  RUN=""
elif command -v sudo >/dev/null 2>&1 && sudo -n true 2>/dev/null; then
  RUN="sudo -n"
else
  echo "COPPER_DMI_NEED_SUDO" >&2
  exit 13
fi
$RUN bash -lc 'for f in product_serial product_uuid chassis_serial board_serial; do
  if [ -r "/sys/class/dmi/id/$f" ]; then
    tr -d "\r\n\0" < "/sys/class/dmi/id/$f" 2>/dev/null || true
  fi
  printf "\n"
done'
`

// readLiveOSDMI reads product_serial, product_uuid, chassis_serial, and board_serial
// from the live OS. Because Linux marks those sysfs files 0400 (root-only), this uses
// root directly or `sudo -n` when the SSH user is non-root, and returns an error on
// SSH failure or missing sudo rather than silently pretending DMI was blank.
func readLiveOSDMI(ctx context.Context, h storage.Host) (liveDMI, error) {
	raw, err := liveClaimRunSSH(ctx, h.IP, h.Creds, "bash -lc "+storage.ShellQuote(readLiveOSDMIScript))
	if err != nil {
		if strings.Contains(raw, "COPPER_DMI_NEED_SUDO") || strings.Contains(err.Error(), "COPPER_DMI_NEED_SUDO") {
			return liveDMI{}, fmt.Errorf("cannot read /sys/class/dmi/id/* (0400 root-only): non-root SSH user requires passwordless sudo")
		}
		return liveDMI{}, err
	}
	parts := strings.Split(raw, "\n")
	out := liveDMI{}
	if len(parts) > 0 {
		out.ProductSerial = usableIdentity(parts[0])
	}
	if len(parts) > 1 {
		out.ProductUUID = usableIdentity(parts[1])
	}
	if len(parts) > 2 {
		out.ChassisSerial = usableIdentity(parts[2])
	}
	if len(parts) > 3 {
		out.BoardSerial = usableIdentity(parts[3])
	}
	return out, nil
}

// liveHostMatchesServer: any strong signal is enough (vendors differ).
//
// Identity (preferred for orphan Data DHCP Resolve): ANY usable live DMI field
// (chassis_serial, product_serial, product_uuid, board_serial) may match ANY
// inventory identity field (system.serial_number, system.uuid,
// chassis[].serial_number, chassis[].board_serial), including SMBIOS mixed-endian
// vs RFC 4122 UUID byte-order variants.
//
// MAC intersection remains a fallback when Inventory already listed that host NIC.
func liveHostMatchesServer(nics []storage.NICInfo, dmi liveDMI, known map[string]struct{}, ident hostIdentity) bool {
	liveIDs := liveIdentityTokens(dmi)
	invIDs := inventoryIdentityTokens(ident)
	for id := range liveIDs {
		if _, ok := invIDs[id]; ok {
			return true
		}
	}
	for _, n := range nics {
		if !isClaimableHostNIC(n, "", nil) {
			continue
		}
		mac, ok := normalizeHostEthernetMAC(n.MAC)
		if !ok {
			continue
		}
		if _, ok := known[mac]; ok {
			return true
		}
	}
	return false
}

// liveIdentityTokens is the set of usable DMI identity strings from the live OS.
func liveIdentityTokens(dmi liveDMI) map[string]struct{} {
	out := map[string]struct{}{}
	addIdentityToken(out, dmi.ChassisSerial)
	addIdentityToken(out, dmi.ProductSerial)
	addIdentityToken(out, dmi.ProductUUID)
	addIdentityToken(out, dmi.BoardSerial)
	return out
}

// inventoryIdentityTokens is the set of usable identity strings from Redfish inventory.
func inventoryIdentityTokens(ident hostIdentity) map[string]struct{} {
	out := map[string]struct{}{}
	addIdentityToken(out, ident.Serial)
	addIdentityToken(out, ident.UUID)
	for _, sn := range ident.ChassisSerials {
		addIdentityToken(out, sn)
	}
	for _, sn := range ident.BoardSerials {
		addIdentityToken(out, sn)
	}
	return out
}

func addIdentityToken(dst map[string]struct{}, raw string) {
	s := usableIdentity(raw)
	if s == "" {
		return
	}
	low := strings.ToLower(s)
	dst[low] = struct{}{}
	if alt := smbiosUUIDVariant(low); alt != "" && alt != low {
		dst[alt] = struct{}{}
	}
}

// smbiosUUIDVariant converts between RFC 4122 big-endian and SMBIOS 2.6+
// mixed-endian UUID formatting (byte-reversing the first 3 groups: 4, 2, 2 bytes).
// Applying it twice returns the original UUID.
func smbiosUUIDVariant(u string) string {
	u = strings.ToLower(strings.TrimSpace(u))
	if len(u) != 36 || u[8] != '-' || u[13] != '-' || u[18] != '-' || u[23] != '-' {
		return ""
	}
	for i := 0; i < 36; i++ {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			continue
		}
		c := u[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return ""
		}
	}
	revPairs := func(hexStr string) string {
		b := make([]byte, len(hexStr))
		for i := 0; i < len(hexStr); i += 2 {
			b[len(hexStr)-2-i] = hexStr[i]
			b[len(hexStr)-1-i] = hexStr[i+1]
		}
		return string(b)
	}
	return revPairs(u[0:8]) + "-" + revPairs(u[9:13]) + "-" + revPairs(u[14:18]) + u[18:]
}

func usableIdentity(s string) string {
	s = strings.TrimSpace(strings.Trim(s, "\x00"))
	if s == "" {
		return ""
	}
	low := strings.ToLower(s)
	switch low {
	case "none", "n/a", "na", "null", "not specified", "not available", "not present",
		"unknown", "empty", "oem", "to be filled by o.e.m.", "to be filled by oem",
		"default string", "system serial number", "chassis serial number",
		"base board serial number", "board serial number", "asset tag",
		"0", "0123456789", "123456789", "1234567890", "0123456789abcdef":
		return ""
	}
	// Reject all-zero or all-F serials/UUIDs (e.g. 0000000000, 00000000-0000-..., ffffffff-ffff-...).
	compact := strings.Map(func(r rune) rune {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') {
			return r
		}
		return -1
	}, low)
	if compact == "" || strings.Trim(compact, "0") == "" || strings.Trim(compact, "f") == "" || strings.Trim(compact, "x") == "" {
		return ""
	}
	return s
}

func isZeroMAC(mac string) bool {
	hw, err := net.ParseMAC(strings.TrimSpace(mac))
	if err != nil {
		return true
	}
	for _, b := range []byte(hw) {
		if b != 0 {
			return false
		}
	}
	return true
}

// mergeLiveOSNICsIntoInventory appends claimable live-OS NIC MACs missing from
// inventory network[]. Returns added count and pretty-printed JSON.
func mergeLiveOSNICsIntoInventory(payload string, live []storage.NICInfo) (added int, out string, err error) {
	return mergeLiveOSNICsIntoInventoryWithLease(payload, live, "")
}

func mergeLiveOSNICsIntoInventoryWithLease(payload string, live []storage.NICInfo, leaseMAC string) (added int, out string, err error) {
	var root map[string]json.RawMessage
	if strings.TrimSpace(payload) == "" {
		root = map[string]json.RawMessage{}
	} else if err := json.Unmarshal([]byte(payload), &root); err != nil {
		return 0, "", fmt.Errorf("parse inventory: %w", err)
	}

	var network []map[string]any
	if raw, ok := root["network"]; ok && len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &network); err != nil {
			return 0, "", fmt.Errorf("parse network: %w", err)
		}
	}

	have := inventoryMACSet(payload)
	bmcMACs := collectBMCMACsFromJSON(payload)

	for _, n := range live {
		if !isClaimableHostNIC(n, leaseMAC, bmcMACs) {
			continue
		}
		mac, ok := normalizeHostEthernetMAC(n.MAC)
		if !ok {
			continue
		}
		if _, dup := have[mac]; dup {
			continue
		}
		have[mac] = struct{}{}
		name := strings.TrimSpace(n.Name)
		entry := map[string]any{
			"id":          name,
			"name":        name,
			"mac_address": mac,
			"source":      liveOSClaimSource,
		}
		if n.State != "" {
			entry["state"] = n.State
		}
		if len(n.Addresses) > 0 {
			entry["ipv4"] = n.Addresses
		}
		network = append(network, entry)
		added++
	}

	netRaw, err := json.Marshal(network)
	if err != nil {
		return 0, "", err
	}
	root["network"] = netRaw

	if raw, ok := root["counts"]; ok && len(raw) > 0 && string(raw) != "null" {
		var counts map[string]any
		if err := json.Unmarshal(raw, &counts); err == nil {
			counts["network"] = len(network)
			if cRaw, err := json.Marshal(counts); err == nil {
				root["counts"] = cRaw
			}
		}
	}

	formatted, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return 0, "", err
	}
	return added, string(formatted), nil
}

// preserveClaimedNICsIntoInventory carries forward previously claimed (source="live_os"
// or source="manual") network[] entries from prevPayload into nextPayload when a fresh
// Redfish inventory snapshot is saved, skipping any MAC already reported by Redfish or
// belonging to the server's BMC.
func preserveClaimedNICsIntoInventory(prevPayload, nextPayload string) string {
	if strings.TrimSpace(prevPayload) == "" || strings.TrimSpace(nextPayload) == "" {
		return nextPayload
	}
	var prev struct {
		Network []map[string]any `json:"network"`
	}
	if err := json.Unmarshal([]byte(prevPayload), &prev); err != nil || len(prev.Network) == 0 {
		return nextPayload
	}
	var carry []map[string]any
	for _, entry := range prev.Network {
		src, _ := entry["source"].(string)
		src = strings.ToLower(strings.TrimSpace(src))
		if src != liveOSClaimSource && src != "manual" {
			continue
		}
		carry = append(carry, entry)
	}
	if len(carry) == 0 {
		return nextPayload
	}

	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(nextPayload), &root); err != nil {
		return nextPayload
	}
	var network []map[string]any
	if raw, ok := root["network"]; ok && len(raw) > 0 && string(raw) != "null" {
		if err := json.Unmarshal(raw, &network); err != nil {
			return nextPayload
		}
	}

	have := inventoryMACSet(nextPayload)
	bmcMACs := collectBMCMACsFromJSON(nextPayload)
	added := 0
	for _, entry := range carry {
		rawMAC, _ := entry["mac_address"].(string)
		mac, ok := normalizeHostEthernetMAC(rawMAC)
		if !ok {
			continue
		}
		if _, isBMC := bmcMACs[mac]; isBMC {
			continue
		}
		if _, dup := have[mac]; dup {
			continue
		}
		have[mac] = struct{}{}
		network = append(network, entry)
		added++
	}
	if added == 0 {
		return nextPayload
	}

	netRaw, err := json.Marshal(network)
	if err != nil {
		return nextPayload
	}
	root["network"] = netRaw
	if raw, ok := root["counts"]; ok && len(raw) > 0 && string(raw) != "null" {
		var counts map[string]any
		if err := json.Unmarshal(raw, &counts); err == nil {
			counts["network"] = len(network)
			if cRaw, err := json.Marshal(counts); err == nil {
				root["counts"] = cRaw
			}
		}
	}
	formatted, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nextPayload
	}
	return string(formatted)
}
