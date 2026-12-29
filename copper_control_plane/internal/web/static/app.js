// Copper Control Plane — Single-Page Application
// Single centralized state store (window.CopperStore) persists across all view switches.
(function () {
  "use strict";

  // =========================================================================
  // 1. UTILITIES
  // =========================================================================

  function esc(s) {
    return String(s == null ? "" : s).replace(/[&<>"']/g, function (c) {
      return { "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c];
    });
  }

  function $(id) {
    return document.getElementById(id);
  }

  function sleep(ms) {
    return new Promise(function (resolve) { setTimeout(resolve, ms); });
  }

  function shortType(t) {
    t = String(t || "");
    var i = t.lastIndexOf(".");
    return i >= 0 ? t.slice(i + 1) : t;
  }

  function fmtJobTime(iso) {
    if (!iso) return "—";
    try {
      var d = new Date(iso);
      if (isNaN(d.getTime())) return iso;
      return d.toLocaleTimeString();
    } catch (_e) {
      return iso;
    }
  }

  function mapPool(items, concurrency, worker) {
    var i = 0, active = 0, rejected = null;
    return new Promise(function (resolve, reject) {
      function pump() {
        if (rejected) return;
        if (i >= items.length && active === 0) { resolve(); return; }
        while (active < concurrency && i < items.length) {
          (function (item, idx) {
            active++;
            Promise.resolve(worker(item, idx))
              .then(function () { active--; pump(); })
              .catch(function (err) { rejected = err; reject(err); });
          })(items[i], i);
          i++;
        }
      }
      pump();
    });
  }

  function parseLabelInput(raw) {
    return String(raw || "")
      .split(/[,;\n\r]+/)
      .map(function (s) { return s.replace(/\s+/g, " ").trim(); })
      .filter(Boolean);
  }

  function defaultHostPartsState() {
    return {
      byId: Object.create(null),
      checked: new Set(),
      focusId: null,
      filter: "",
      busy: false,
      gen: 0,
    };
  }

  // =========================================================================
  // 2. CENTRALIZED STATE STORE (window.CopperStore)
  // =========================================================================

  function createInitialState() {
    return {
      session: {
        checked: false,
        authed: false,
        agent_mode: "",
        agent_url: "",
        agent_last_seen: "",
        agent_os: "",
      },
      ui: {
        routeName: "",
        flash: "",
        error: "",
      },
      jobs: {
        byId: Object.create(null),
        lockHolders: Object.create(null),
        dockOpen: false,
        filterStatus: "",
        filterType: "",
        selectedId: "",
      },
      floatLog: {
        visible: false,
        minimized: false,
        title: "Batch / activity",
        status: "idle",
        statusErr: false,
        lines: [],
        activitySince: 0,
      },
      servers: {
        loaded: false,
        list: [],
        totalCount: 0,
        allLabels: [],
        raidFamily: {},
        dataIPs: {},
        filters: {
          q: "", status: "", labels: [], not_labels: [],
          cpu: "", cpu_not: "", cpu_min: "", ram_min: "", ram_max: "",
          gpu: "", gpu_type: "", gpu_type_not: "", nic_min: "", psu_min: "",
          hdd_min: "", nvme_min: "", ssd_min: "", hw_not: false,
        },
        selectedIds: new Set(),
        selectedOnly: false,
        rowStatus: {},
        hwFilterOpen: false,
        zipIds: [],
        mountPanelOpen: false,
        labelsPanelOpen: false,
        mountDraft: { source: "library", file: "", base: "", manual: "", bootOnce: true, reboot: true },
        labelsDraft: { text: "", mode: "add" },
        mediaCatalog: null,
        runtimeHint: "",
        runningBatch: false,
      },
      serverDetail: {
        byId: Object.create(null),
      },
      serverForm: {
        byKey: Object.create(null),
      },
      importData: {
        loaded: false,
        csvSample: "",
        sources: [],
        netbox: null,
        draft: null,
        lastResult: null,
      },
      storage: {
        key: "",
        ids: [],
        meta: [],
        slot: null,
        cfg: null,
        batchCompatible: true,
        batchBlockedReason: "",
        sel: new Set(),
        blinking: new Set(),
        sliceTarget: null,
        vdSizes: [""],
        raid: "",
        ss: "256",
        rawCmd: "",
        log: [],
        flash: "",
        error: "",
        loading: false,
        running: false,
        hostParts: defaultHostPartsState(),
      },
      softraid: {
        key: "",
        ids: [],
        meta: [],
        levels: ["0", "1", "5", "6", "10"],
        rules: {
          "0": { min: 2, even: false },
          "1": { min: 2, even: false },
          "4": { min: 3, even: false },
          "5": { min: 3, even: false },
          "6": { min: 4, even: false },
          "10": { min: 4, even: true },
          "linear": { min: 2, even: false },
        },
        topoById: Object.create(null),
        focusId: null,
        selected: {},
        form: { name: "md0", level: "1", meta: "1.0", layout: "", force: false },
        log: [],
        busy: false,
        batchCompatible: true,
        batchBlockedReason: "",
        hostParts: defaultHostPartsState(),
      },
      deploy: {
        key: "",
        ids: [],
        meta: [],
        mediaFiles: [],
        mediaBaseURL: "",
        mediaNote: "",
        mediaError: "",
        layoutsById: Object.create(null),
        nicsByServer: Object.create(null),
        targetMapExpanded: false,
        busy: false,
        layoutBusy: false,
        layoutBusyText: "",
        layoutInfoHTML: "Loading layout…",
        form: {
          imagePath: "", imageURL: "", targetDisk: "",
          optBootHDD: true, optReboot: false,
          ciUser: "ubuntu", ciPass: "", ciHost: "",
          netMode: "dhcp", nicSelect: "by_name", netIface: "",
          netCIDR: "", netGW: "", netDNS: "", ntpServers: "", grubExtra: "",
        },
        rowState: Object.create(null),
        provLog: [],
        nicsLoaded: false,
      },
      dhcpOOB: {
        loaded: false,
        data: null,
        draft: null,
        activityLines: [],
        activitySince: 0,
        activityStatus: "connecting…",
        activityErr: false,
      },
      dhcpData: {
        loaded: false,
        data: null,
        draft: null,
        leases: [],
        servers: [],
        leasesRunning: false,
        leasesStatus: "connecting…",
        leasesErr: false,
        leasesFilter: "",
        leasesPollMs: 60000,
        hostFilter: "",
        hostMode: "all",
        hostOpenMap: {},
        activityLines: [],
        activitySince: 0,
        activityStatus: "connecting…",
        activityErr: false,
      },
      activity: {
        component: "",
        lines: [],
        since: 0,
        status: "connecting…",
        statusErr: false,
      },
      settings: {
        loaded: false,
        data: null,
        draft: null,
        purgeConfirm: "",
      },
    };
  }

  var Store = (function () {
    var state = createInitialState();
    var subs = Object.create(null);

    function emit(slice) {
      var list = subs[slice];
      if (list) {
        list.slice().forEach(function (fn) {
          try { fn(state[slice], state); } catch (_e) {}
        });
      }
      var all = subs["*"];
      if (all) {
        all.slice().forEach(function (fn) {
          try { fn(slice, state); } catch (_e2) {}
        });
      }
    }

    function subscribe(slice, fn) {
      if (typeof fn !== "function") return function () {};
      if (!subs[slice]) subs[slice] = [];
      subs[slice].push(fn);
      return function () {
        if (!subs[slice]) return;
        subs[slice] = subs[slice].filter(function (x) { return x !== fn; });
      };
    }

    function reset() {
      var fresh = createInitialState();
      Object.keys(fresh).forEach(function (k) {
        state[k] = fresh[k];
      });
      emit("session");
      emit("ui");
      emit("jobs");
      emit("floatLog");
    }

    function setBanner(flash, error) {
      state.ui.flash = flash || "";
      state.ui.error = error || "";
      emit("ui");
    }

    function clearBanner() {
      if (!state.ui.flash && !state.ui.error) return;
      state.ui.flash = "";
      state.ui.error = "";
      emit("ui");
    }

    return {
      state: state,
      emit: emit,
      subscribe: subscribe,
      reset: reset,
      setBanner: setBanner,
      clearBanner: clearBanner,
    };
  })();

  window.CopperStore = Store;

  // =========================================================================
  // 3. CAUTION HELPERS ("installed" label)
  // =========================================================================

  var Installed = (function () {
    var LABEL = "installed";
    function normList(labels) {
      if (!labels) return [];
      if (Array.isArray(labels)) return labels;
      return parseLabelInput(labels);
    }
    function hasLabel(labels) {
      return normList(labels).some(function (l) {
        return String(l).toLowerCase() === LABEL;
      });
    }
    function installedNamesFromList(items) {
      var names = [];
      (items || []).forEach(function (m) {
        if (!m || !hasLabel(m.labels)) return;
        names.push(m.name || ("#" + m.id));
      });
      return names;
    }
    function confirmDestructive(names, action) {
      if (!names || !names.length) return true;
      return window.confirm(
        'CAUTION — labeled "' + LABEL + '" (OS already provisioned):\n\n• ' +
          names.join("\n• ") +
          "\n\n" + action +
          " can interrupt or destroy a running system.\n\nContinue only if you intend this."
      );
    }
    function confirmRemoveInstalled(names) {
      var who = names && names.length ? "\n\n• " + names.join("\n• ") : "";
      return window.confirm(
        'CAUTION — remove the "' + LABEL + '" label?' + who +
          "\n\nThat label marks a finished OS install. Removing it hides reboot / storage / deploy warnings.\n\nContinue only if the host was rebuilt, decommissioned, or the label was wrong."
      );
    }
    return {
      LABEL: LABEL,
      hasLabel: hasLabel,
      installedNamesFromMeta: installedNamesFromList,
      confirmDestructive: confirmDestructive,
      confirmRemoveInstalled: confirmRemoveInstalled,
    };
  })();
  window.CopperInstalled = Installed;

  // =========================================================================
  // 4. API CLIENT
  // =========================================================================

  var RouterRef = null;

  function readJSON(resp) {
    return resp.text().then(function (text) {
      var trimmed = (text || "").trim();
      if (!trimmed) throw new Error("empty response");
      if (trimmed.charAt(0) === "<") {
        throw new Error(
          resp.redirected || /\/login/i.test(resp.url)
            ? "session expired — log in again"
            : "server returned HTML instead of JSON (HTTP " + resp.status + ")"
        );
      }
      try { return JSON.parse(trimmed); }
      catch (_e) { throw new Error("invalid JSON from " + resp.url); }
    });
  }

  function handleUnauthorized() {
    var here = window.location.pathname + window.location.search;
    if (here.indexOf("/login") !== 0) {
      try { localStorage.setItem("copper_last_path", here); } catch (_e) {}
    }
    Jobs.stop();
    Store.reset();
    Store.state.session.checked = true;
    Store.state.session.authed = false;
    Store.emit("session");
    if (RouterRef && window.location.pathname.indexOf("/login") !== 0) {
      var next = here && here.indexOf("/login") !== 0 ? here : "/";
      RouterRef.go("/login?next=" + encodeURIComponent(next), { replace: true });
    }
  }

  function api(method, url, body, opts) {
    opts = opts || {};
    var ctrl = typeof AbortController !== "undefined" && opts.timeoutMs > 0 ? new AbortController() : null;
    var timer = null;
    if (ctrl) {
      timer = setTimeout(function () { ctrl.abort(); }, opts.timeoutMs);
    }
    var init = {
      method: method || "GET",
      credentials: "same-origin",
      headers: { Accept: "application/json" },
      signal: ctrl ? ctrl.signal : undefined,
    };
    if (body instanceof FormData) {
      init.body = body;
    } else if (body !== undefined && body !== null) {
      init.headers["Content-Type"] = "application/json";
      init.body = typeof body === "string" ? body : JSON.stringify(body);
    }
    return fetch(url, init)
      .then(function (resp) {
        if (resp.status === 401 && !opts.allowUnauth) {
          handleUnauthorized();
          var unauthErr = new Error("unauthorized — log in again");
          unauthErr.status = 401;
          throw unauthErr;
        }
        return readJSON(resp).then(function (data) {
          if (!resp.ok || (data && data.ok === false && !opts.returnBodyOnError)) {
            var err = new Error((data && data.error) || resp.statusText || ("HTTP " + resp.status));
            err.status = resp.status;
            err.data = data;
            throw err;
          }
          return data;
        });
      })
      .catch(function (err) {
        if (err && err.name === "AbortError") {
          throw new Error("timed out after " + Math.round((opts.timeoutMs || 60000) / 1000) + "s");
        }
        throw err;
      })
      .finally(function () {
        if (timer) clearTimeout(timer);
      });
  }

  // =========================================================================
  // 5. JOBS DISPATCHER (backed directly by Store.state.jobs)
  // =========================================================================

  var Jobs = (function () {
    var listeners = [];
    var pollTimer = null;
    var pollInFlight = false;
    var started = false;
    var reconnectBound = false;

    function parseResult(job) {
      var result = job && job.result;
      if (typeof result === "string") {
        try { result = JSON.parse(result); } catch (_e) {}
      }
      return result && typeof result === "object" ? result : {};
    }

    function isActive(job) {
      return !!(job && (job.status === "queued" || job.status === "running"));
    }

    function createdMs(job) {
      if (!job || !job.created_at) return 0;
      var t = Date.parse(job.created_at);
      return isNaN(t) ? 0 : t;
    }

    function emitEvent(name, detail) {
      try { window.dispatchEvent(new CustomEvent(name, { detail: detail || {} })); } catch (_e) {}
      listeners.forEach(function (fn) {
        try { fn(name, detail || {}); } catch (_e2) {}
      });
    }

    function notify() {
      Store.emit("jobs");
      emitEvent("copper-jobs-changed", { jobs: listSorted(), busy: busyMap() });
    }

    function remember(job) {
      if (!job || !job.id) return false;
      var byId = Store.state.jobs.byId;
      var prev = byId[job.id];
      var prevStatus = prev && prev.status;
      byId[job.id] = job;
      var changed = !prev || prev.status !== job.status || prev.phase !== job.phase || prev.progress !== job.progress;
      if (prevStatus && prevStatus !== job.status) {
        emitEvent("copper-job-status", { prev: prevStatus, job: job, result: parseResult(job) });
      }
      if ((job.status === "ok" || job.status === "error" || job.status === "cancelled") && prevStatus !== job.status) {
        emitEvent("copper-job-done", { job: job, result: parseResult(job) });
      }
      return changed;
    }

    function track(jobOrId) {
      var id = typeof jobOrId === "string" ? jobOrId : jobOrId && jobOrId.id;
      if (!id) return;
      var byId = Store.state.jobs.byId;
      if (!byId[id]) {
        byId[id] = {
          id: id,
          status: (jobOrId && jobOrId.status) || "queued",
          type: (jobOrId && jobOrId.type) || "",
          server_id: jobOrId && jobOrId.server_id,
          server_name: jobOrId && jobOrId.server_name,
          created_at: (jobOrId && jobOrId.created_at) || new Date().toISOString(),
          phase: (jobOrId && jobOrId.phase) || "queued",
        };
      } else if (jobOrId && typeof jobOrId === "object") {
        remember(Object.assign({}, byId[id], jobOrId, { id: id }));
      }
      bumpPoll();
      notify();
    }

    function trackMany(list) {
      (list || []).forEach(function (j) {
        if (!j) return;
        if (typeof j === "string") track(j);
        else track(j.job_id || j.id || j);
      });
    }

    function applyBusy(busy) {
      var cur = Store.state.jobs.lockHolders;
      var next = Object.create(null);
      if (busy && typeof busy === "object") {
        Object.keys(busy).forEach(function (k) { next[String(k)] = String(busy[k]); });
      }
      var same =
        Object.keys(next).length === Object.keys(cur).length &&
        Object.keys(next).every(function (k) { return cur[k] === next[k]; });
      Store.state.jobs.lockHolders = next;
      return !same;
    }

    function listSorted(filter) {
      filter = filter || {};
      var byId = Store.state.jobs.byId;
      var out = Object.keys(byId).map(function (id) { return byId[id]; });
      if (filter.status) out = out.filter(function (j) { return j.status === filter.status; });
      if (filter.type) out = out.filter(function (j) { return j.type === filter.type; });
      if (filter.server_id) {
        var sid = Number(filter.server_id);
        out = out.filter(function (j) { return Number(j.server_id) === sid; });
      }
      if (filter.activeOnly) out = out.filter(isActive);
      out.sort(function (a, b) {
        var d = createdMs(b) - createdMs(a);
        if (d !== 0) return d;
        return String(b.id).localeCompare(String(a.id));
      });
      if (filter.limit > 0 && out.length > filter.limit) out = out.slice(0, filter.limit);
      return out;
    }

    function busyMap() {
      var map = {};
      var lh = Store.state.jobs.lockHolders;
      var byId = Store.state.jobs.byId;
      Object.keys(lh).forEach(function (sid) {
        var h = lh[sid];
        map[sid] = {
          server_id: Number(sid),
          holder: h,
          sync: String(h).indexOf("sync:") === 0,
          job: byId[h] || null,
          type: (byId[h] && byId[h].type) || "sync",
          phase: (byId[h] && byId[h].phase) || "busy",
          status: (byId[h] && byId[h].status) || "running",
        };
      });
      listSorted({ activeOnly: true }).forEach(function (job) {
        if (!job.server_id) return;
        var sid = String(job.server_id);
        if (map[sid]) return;
        map[sid] = {
          server_id: job.server_id,
          holder: job.id,
          sync: false,
          job: job,
          type: job.type,
          phase: job.phase || job.status,
          status: job.status,
        };
      });
      return map;
    }

    function list(params) {
      if (!Store.state.session.authed) return Promise.resolve([]);
      var q = new URLSearchParams();
      params = params || {};
      if (params.status) q.set("status", params.status);
      if (params.type) q.set("type", params.type);
      if (params.server_id) q.set("server_id", String(params.server_id));
      if (params.limit) q.set("limit", String(params.limit));
      var url = "/api/jobs" + (q.toString() ? "?" + q.toString() : "");
      return api("GET", url).then(function (data) {
        var changed = applyBusy(data.busy);
        (data.jobs || []).forEach(function (j) {
          if (remember(j)) changed = true;
        });
        if (changed) notify();
        return data.jobs || [];
      });
    }

    function hydrate(reason) {
      if (!Store.state.session.authed) {
        return Promise.resolve({ reason: reason || "hydrate", jobs: [], active: [], busy: {}, activeCount: 0 });
      }
      return list({ limit: 100 }).then(function () {
        var active = listSorted({ activeOnly: true });
        var detail = {
          reason: reason || "hydrate",
          jobs: listSorted(),
          active: active,
          busy: busyMap(),
          activeCount: active.length,
        };
        emitEvent("copper-jobs-hydrated", detail);
        notify();
        return detail;
      });
    }

    function pollUntilDone(jobId, timeoutMs, onUpdate) {
      track(jobId);
      var deadline = Date.now() + (timeoutMs > 0 ? timeoutMs : 600000);
      return (async function () {
        for (;;) {
          var data = await api("GET", "/api/jobs/" + encodeURIComponent(jobId));
          var job = data.job || {};
          remember(job);
          notify();
          if (typeof onUpdate === "function") onUpdate(job);
          if (job.status === "ok") return job;
          if (job.status === "error" || job.status === "cancelled") {
            throw new Error(job.error || "job " + job.status);
          }
          if (Date.now() > deadline) {
            throw new Error("job timed out after " + Math.round((timeoutMs || 600000) / 1000) + "s");
          }
          await sleep(1000);
        }
      })();
    }

    function hasActive() {
      return listSorted({ activeOnly: true }).length > 0 || Object.keys(Store.state.jobs.lockHolders).length > 0;
    }

    function tick() {
      if (!started || !Store.state.session.authed) return;
      if (pollInFlight) { pollTimer = setTimeout(tick, 500); return; }
      pollInFlight = true;
      list({ limit: 100 })
        .catch(function () {})
        .finally(function () {
          pollInFlight = false;
          if (!started) return;
          pollTimer = setTimeout(tick, hasActive() ? 2000 : 8000);
        });
    }

    function bumpPoll() {
      if (!Store.state.session.authed) return;
      if (!started) start();
      else {
        if (pollTimer) { clearTimeout(pollTimer); pollTimer = null; }
        pollTimer = setTimeout(tick, 200);
      }
    }

    function bindReconnect() {
      if (reconnectBound) return;
      reconnectBound = true;
      document.addEventListener("visibilitychange", function () {
        if (document.visibilityState === "visible" && Store.state.session.authed) hydrate("visible");
      });
      window.addEventListener("online", function () {
        if (Store.state.session.authed) hydrate("online");
      });
    }

    function start() {
      if (!Store.state.session.authed) return Promise.resolve();
      bindReconnect();
      if (!started) {
        started = true;
        tick();
      }
      return hydrate("start");
    }

    function stop() {
      started = false;
      if (pollTimer) { clearTimeout(pollTimer); pollTimer = null; }
    }

    function subscribe(fn) {
      if (typeof fn !== "function") return function () {};
      listeners.push(fn);
      try { fn("copper-jobs-changed", { jobs: listSorted(), busy: busyMap() }); } catch (_e) {}
      return function () { listeners = listeners.filter(function (x) { return x !== fn; }); };
    }

    function get(id) { return Store.state.jobs.byId[id] || null; }

    return {
      track: track,
      trackMany: trackMany,
      remember: remember,
      pollUntilDone: pollUntilDone,
      list: list,
      listSorted: listSorted,
      parseResult: parseResult,
      busyMap: busyMap,
      isActive: isActive,
      subscribe: subscribe,
      start: start,
      stop: stop,
      hydrate: hydrate,
      get: get,
    };
  })();

  window.CopperJobs = Jobs;

  // =========================================================================
  // 6. PERSISTENT CHROME (Nav, Banners, Busy Overlay, Confirm, Jobs Dock,
  //    Busy Bar, Shared Draggable FloatLog, Server Jump Menu, Export Download)
  // =========================================================================

  var busyOverlay = $("busy-overlay");
  var busyLabel = busyOverlay ? busyOverlay.querySelector(".busy-label") : null;

  function showBusy(message) {
    if (!busyOverlay) return;
    if (busyLabel) busyLabel.textContent = message || "Working…";
    busyOverlay.hidden = false;
    document.body.classList.add("is-busy");
  }

  function hideBusy() {
    if (!busyOverlay) return;
    busyOverlay.hidden = true;
    document.body.classList.remove("is-busy");
  }

  function confirmDialog(title, body, cmd) {
    var d = $("copper-confirm");
    if (!d || typeof d.showModal !== "function") {
      return Promise.resolve(window.confirm(title + "\n\n" + body + (cmd ? "\n\n" + cmd : "")));
    }
    return new Promise(function (resolve) {
      $("cc-title").textContent = title || "Confirm";
      $("cc-body").textContent = body || "";
      var cmdEl = $("cc-cmd");
      if (cmd) { cmdEl.hidden = false; cmdEl.textContent = cmd; }
      else { cmdEl.hidden = true; cmdEl.textContent = ""; }
      d.showModal();
      function done(val) {
        if (d.open) d.close();
        $("cc-yes").onclick = null;
        $("cc-no").onclick = null;
        d.oncancel = null;
        resolve(val);
      }
      $("cc-yes").onclick = function () { done(true); };
      $("cc-no").onclick = function () { done(false); };
      d.oncancel = function () { done(false); };
    });
  }

  function renderBanners() {
    var el = $("app-banners");
    if (!el) return;
    var html = "";
    if (Store.state.ui.flash) html += '<p class="flash">' + esc(Store.state.ui.flash) + "</p>";
    if (Store.state.ui.error) html += '<p class="error">' + esc(Store.state.ui.error) + "</p>";
    el.innerHTML = html;
  }

  function renderChromeAuth() {
    var authed = !!Store.state.session.authed;
    var nav = $("app-nav");
    var brand = $("app-brand");
    var dock = $("jobs-dock");
    if (nav) nav.hidden = !authed;
    if (brand) brand.setAttribute("href", authed ? "/" : "/login");
    if (dock) dock.hidden = !authed;
    if (!authed) {
      var bar = $("server-busy-bar");
      if (bar) { bar.hidden = true; bar.textContent = ""; }
      var fl = $("float-log");
      if (fl) fl.hidden = true;
    }
    var route = Store.state.ui.routeName;
    if (nav) {
      nav.querySelectorAll("a[data-nav]").forEach(function (a) {
        a.classList.toggle("is-active", a.getAttribute("data-nav") === route);
      });
    }
  }

  Store.subscribe("ui", function () {
    renderBanners();
    renderChromeAuth();
  });
  Store.subscribe("session", renderChromeAuth);

  // Global Jobs Dock
  var JobsDock = (function () {
    var dock = $("jobs-dock");
    var toggle = $("jobs-dock-toggle");
    var panel = $("jobs-dock-panel");
    var countEl = $("jobs-dock-count");
    var statusEl = $("jobs-dock-status");
    var listEl = $("jobs-dock-list");
    var minimize = $("jobs-dock-minimize");
    var rowEls = Object.create(null);
    var emptyEl = null;

    function setOpen(on) {
      Store.state.jobs.dockOpen = !!on;
      if (panel) panel.hidden = !on;
      if (dock) dock.classList.toggle("is-open", !!on);
    }

    function ensureEmpty() {
      if (emptyEl) return emptyEl;
      emptyEl = document.createElement("p");
      emptyEl.className = "muted";
      emptyEl.textContent = "No jobs yet. Batch / Deploy / Storage actions enqueue here.";
      return emptyEl;
    }

    function fillRow(el, j) {
      el.className = "jobs-dock-item st-" + (j.status || "");
      el.setAttribute("href", "/jobs?id=" + encodeURIComponent(j.id));
      el.setAttribute("data-copper-nav", "");
      el.setAttribute("data-job-id", j.id);
      var title = (j.server_name || "job") + " · " + shortType(j.type);
      var phase = j.phase || j.status || "";
      var titleEl = el.querySelector(".jobs-dock-item-title");
      var pillEl = el.querySelector(".pill");
      var phaseEl = el.querySelector(".jobs-dock-item-phase");
      if (!titleEl) {
        el.innerHTML =
          '<span class="jobs-dock-item-title"></span>' +
          '<span class="pill"></span>' +
          '<span class="jobs-dock-item-phase"></span>';
        titleEl = el.querySelector(".jobs-dock-item-title");
        pillEl = el.querySelector(".pill");
        phaseEl = el.querySelector(".jobs-dock-item-phase");
      }
      titleEl.textContent = title;
      pillEl.className = "pill st-" + (j.status || "");
      pillEl.textContent = j.status || "";
      phaseEl.textContent = phase;
    }

    function render() {
      if (!dock || !Store.state.session.authed) return;
      var jobs = Jobs.listSorted({ limit: 40 });
      var active = jobs.filter(Jobs.isActive);
      if (countEl) {
        countEl.hidden = !active.length;
        if (active.length) countEl.textContent = String(active.length);
      }
      dock.classList.toggle("has-active", active.length > 0);
      if (statusEl) {
        statusEl.textContent = active.length
          ? active.length + " active · newest first"
          : jobs.length
            ? "queue idle · " + jobs.length + " recent"
            : "no jobs yet";
      }
      if (!listEl) return;
      var show = jobs.slice(0, 16);
      var keep = Object.create(null);
      if (!show.length) {
        Object.keys(rowEls).forEach(function (id) { rowEls[id].remove(); delete rowEls[id]; });
        listEl.innerHTML = "";
        listEl.appendChild(ensureEmpty());
        return;
      }
      if (emptyEl && emptyEl.parentNode) emptyEl.remove();
      show.forEach(function (j, idx) {
        keep[j.id] = true;
        var el = rowEls[j.id];
        if (!el) { el = document.createElement("a"); rowEls[j.id] = el; }
        fillRow(el, j);
        var current = listEl.children[idx];
        if (current !== el) listEl.insertBefore(el, current || null);
      });
      Object.keys(rowEls).forEach(function (id) {
        if (!keep[id]) { rowEls[id].remove(); delete rowEls[id]; }
      });
    }

    if (toggle) toggle.addEventListener("click", function () { setOpen(panel.hidden); });
    if (minimize) minimize.addEventListener("click", function () { setOpen(false); });
    Jobs.subscribe(render);
    window.addEventListener("copper-jobs-hydrated", function (ev) {
      render();
      var n = (ev.detail && ev.detail.activeCount) || 0;
      if (n > 0) setOpen(true);
    });
    return { setOpen: setOpen, render: render };
  })();

  // Global server-busy strip & per-page busy banner
  var BusyBar = (function () {
    var bar = $("server-busy-bar");
    var pageServerIdsFn = function () { return []; };

    function setPageServerIdsProvider(fn) {
      pageServerIdsFn = typeof fn === "function" ? fn : function () { return []; };
      paint();
    }

    function paint() {
      if (!bar || !Store.state.session.authed) return;
      var busy = Jobs.busyMap() || {};
      var ids = Object.keys(busy);
      if (!ids.length) {
        bar.hidden = true;
        bar.textContent = "";
        document.body.classList.remove("has-server-busy");
      } else {
        document.body.classList.add("has-server-busy");
        bar.hidden = false;
        bar.innerHTML = ids.map(function (id) {
          var info = busy[id] || {};
          var name = (info.job && info.job.server_name) || "";
          if (!name) {
            var hit = Store.state.servers.list.find(function (s) { return String(s.id) === String(id); });
            if (hit) name = hit.name;
          }
          if (!name) name = "server #" + id;
          var label = shortType(info.type) + " · " + (info.phase || info.status || "busy");
          return '<span class="server-busy-chip">' + esc(name) + " <em>" + esc(label) + "</em></span>";
        }).join("");
      }

      var note = $("copper-page-busy");
      if (note) {
        var local = (pageServerIdsFn() || []).map(String).filter(function (id) { return !!busy[id]; });
        if (!local.length) {
          note.hidden = true;
          note.textContent = "";
        } else {
          note.hidden = false;
          note.textContent = "Busy: " + local.map(function (id) {
            var info = busy[id];
            return ((info.job && info.job.server_name) || ("#" + id)) +
              " · " + shortType(info.type) + " · " + (info.phase || info.status);
          }).join(" · ");
        }
      }
    }

    Jobs.subscribe(paint);
    return { setPageServerIdsProvider: setPageServerIdsProvider, paint: paint };
  })();

  // Session reconnect banner
  var SessionNote = (function () {
    var note = $("copper-session-note");
    var timer = null;
    function show(html, ms) {
      if (!note) return;
      note.innerHTML = html;
      note.hidden = false;
      if (timer) clearTimeout(timer);
      timer = setTimeout(function () { note.hidden = true; note.innerHTML = ""; }, ms > 0 ? ms : 8000);
    }
    window.addEventListener("copper-jobs-hydrated", function (ev) {
      var detail = ev.detail || {};
      var n = detail.activeCount || 0;
      var reason = detail.reason || "";
      if (n <= 0) return;
      if (reason === "start" || reason === "visible" || reason === "online") {
        show(
          "Restored <b>" + n + "</b> active job" + (n === 1 ? "" : "s") +
            ' from the control plane. <a href="/jobs" data-copper-nav>Open Jobs</a>',
          10000
        );
      }
    });
    return { show: show };
  })();

  // Shared persistent draggable floating log (used by Servers batch + Storage + HostPartitions)
  var FloatLog = (function () {
    var el = $("float-log");
    var titleEl = $("float-log-title");
    var bodyEl = $("float-log-body");
    var clearBtn = $("float-log-clear");
    var toggleBtn = $("float-log-toggle");
    var closeBtn = $("float-log-close");
    var handle = $("float-log-drag");
    var activityTimer = null;

    function render() {
      if (!el || !bodyEl) return;
      var fl = Store.state.floatLog;
      el.hidden = !fl.visible || !Store.state.session.authed;
      el.classList.toggle("is-minimized", !!fl.minimized);
      if (toggleBtn) toggleBtn.textContent = fl.minimized ? "Expand" : "Minimize";
      if (titleEl) titleEl.textContent = fl.title || "Batch / activity";
      var html = '<div class="float-log-status log-line' +
        (fl.statusErr ? " is-error level-error" : "") + '">' + esc(fl.status || "idle") + "</div>";
      fl.lines.forEach(function (l) {
        html += '<div class="log-line level-' + esc(l.level || "local") + '">' + esc(l.text) + "</div>";
      });
      bodyEl.innerHTML = html;
      bodyEl.scrollTop = bodyEl.scrollHeight;
    }

    function show(title) {
      var fl = Store.state.floatLog;
      fl.visible = true;
      if (title) fl.title = title;
      render();
    }

    function hide() {
      Store.state.floatLog.visible = false;
      render();
    }

    function setStatus(text, isError) {
      var fl = Store.state.floatLog;
      fl.visible = true;
      fl.status = text || "idle";
      fl.statusErr = !!isError;
      render();
    }

    function append(tag, msg, level) {
      var fl = Store.state.floatLog;
      fl.visible = true;
      var t = new Date().toISOString().replace("T", " ").replace("Z", "Z");
      fl.lines.push({ text: t + "  [" + (tag || "local") + "]  " + msg, level: level || "local" });
      if (fl.lines.length > 400) fl.lines = fl.lines.slice(-400);
      render();
    }

    function clear() {
      var fl = Store.state.floatLog;
      fl.lines = [];
      fl.status = "idle";
      fl.statusErr = false;
      render();
    }

    function startAgentFeed() {
      show();
      if (activityTimer) return;
      function poll() {
        if (!Store.state.session.authed || !Store.state.floatLog.visible) {
          stopAgentFeed();
          return;
        }
        var since = Store.state.floatLog.activitySince || 0;
        var q = since === 0 ? "since=0&limit=40" : ("since=" + encodeURIComponent(String(since)) + "&limit=100");
        api("GET", "/api/agent/activity?" + q)
          .then(function (body) {
            var events = body.events || [];
            var fl = Store.state.floatLog;
            events.forEach(function (ev) {
              var t = ev.time ? String(ev.time).replace("T", " ").replace("Z", "Z") : "";
              fl.lines.push({
                text: t + "  [" + (ev.component || "?") + "]  " + (ev.message || ""),
                level: ev.level || "info",
              });
            });
            if (fl.lines.length > 400) fl.lines = fl.lines.slice(-400);
            if (typeof body.next_since === "number" && body.next_since > fl.activitySince) {
              fl.activitySince = body.next_since;
            } else if (events.length) {
              fl.activitySince = events[events.length - 1].id;
            }
            if (!Store.state.servers.runningBatch && !Store.state.storage.running) {
              fl.status = "live · last id " + fl.activitySince;
              fl.statusErr = false;
            }
            render();
          })
          .catch(function (err) {
            setStatus(err && err.message ? err.message : String(err), true);
          });
      }
      poll();
      activityTimer = setInterval(poll, 2000);
    }

    function stopAgentFeed() {
      if (activityTimer) { clearInterval(activityTimer); activityTimer = null; }
    }

    if (clearBtn) clearBtn.addEventListener("click", clear);
    if (toggleBtn) toggleBtn.addEventListener("click", function () {
      Store.state.floatLog.minimized = !Store.state.floatLog.minimized;
      render();
    });
    if (closeBtn) closeBtn.addEventListener("click", function () {
      stopAgentFeed();
      hide();
    });

    // Draggable float log with saved position
    if (el && handle) {
      var posKey = "copper_float_log_pos";
      var dragging = false, sx = 0, sy = 0, ol = 0, ot = 0;
      function clamp(n, lo, hi) { return Math.max(lo, Math.min(hi, n)); }
      function applyPos(left, top) {
        var r = el.getBoundingClientRect();
        left = clamp(left, 0, Math.max(0, window.innerWidth - r.width));
        top = clamp(top, 0, Math.max(0, window.innerHeight - r.height));
        el.style.left = left + "px"; el.style.top = top + "px";
        el.style.right = "auto"; el.style.bottom = "auto";
        return { left: left, top: top };
      }
      function restore() {
        if (el.dataset.posReady === "1") return;
        el.dataset.posReady = "1";
        try {
          var raw = localStorage.getItem(posKey);
          if (!raw) return;
          var pos = JSON.parse(raw);
          if (typeof pos.left === "number" && typeof pos.top === "number") applyPos(pos.left, pos.top);
        } catch (_e) {}
      }
      new MutationObserver(function () { if (!el.hidden) restore(); }).observe(el, { attributes: true, attributeFilter: ["hidden"] });
      handle.addEventListener("pointerdown", function (e) {
        if (e.button != null && e.button !== 0) return;
        if (e.target && e.target.closest && e.target.closest("button, a, input, select, textarea")) return;
        restore();
        var r = el.getBoundingClientRect();
        applyPos(r.left, r.top);
        dragging = true; el.classList.add("is-dragging");
        sx = e.clientX; sy = e.clientY; ol = r.left; ot = r.top;
        handle.setPointerCapture(e.pointerId);
        e.preventDefault();
      });
      handle.addEventListener("pointermove", function (e) {
        if (!dragging) return;
        applyPos(ol + (e.clientX - sx), ot + (e.clientY - sy));
      });
      function endDrag(e) {
        if (!dragging) return;
        dragging = false; el.classList.remove("is-dragging");
        try { handle.releasePointerCapture(e.pointerId); } catch (_e) {}
        var pos = applyPos(el.getBoundingClientRect().left, el.getBoundingClientRect().top);
        try { localStorage.setItem(posKey, JSON.stringify(pos)); } catch (_e) {}
      }
      handle.addEventListener("pointerup", endDrag);
      handle.addEventListener("pointercancel", endDrag);
    }

    Store.subscribe("floatLog", render);
    return { show: show, hide: hide, setStatus: setStatus, append: append, clear: clear, startAgentFeed: startAgentFeed, stopAgentFeed: stopAgentFeed, render: render };
  })();

  // Server jump popup menu (Data DHCP leases & host NIC accordions)
  (function initServerJumpMenu() {
    var menu = null, openBtn = null;
    function ensureMenu() {
      if (menu) return menu;
      menu = document.createElement("div");
      menu.id = "server-jump-menu";
      menu.className = "server-jump-menu";
      menu.hidden = true;
      menu.setAttribute("role", "menu");
      document.body.appendChild(menu);
      return menu;
    }
    function closeMenu() {
      if (!menu || menu.hidden) return;
      menu.hidden = true;
      menu.innerHTML = "";
      if (openBtn) { openBtn.setAttribute("aria-expanded", "false"); openBtn = null; }
    }
    function openMenu(btn) {
      var id = btn.getAttribute("data-server-id") || "";
      var name = btn.getAttribute("data-server-name") || "server";
      if (!id) return;
      var m = ensureMenu();
      if (openBtn === btn && !m.hidden) { closeMenu(); return; }
      closeMenu();
      openBtn = btn;
      btn.setAttribute("aria-expanded", "true");
      m.innerHTML =
        '<span class="server-jump-title">' + esc(name) + "</span>" +
        '<a role="menuitem" data-copper-nav href="/servers/' + encodeURIComponent(id) + '">Server</a>' +
        '<a role="menuitem" data-copper-nav href="/servers/' + encodeURIComponent(id) + '/storage">Storage</a>' +
        '<a role="menuitem" data-copper-nav href="/servers/' + encodeURIComponent(id) + '/softraid">Soft RAID</a>' +
        '<a role="menuitem" data-copper-nav href="/servers/' + encodeURIComponent(id) + '/deploy">Deploy</a>';
      m.hidden = false;
      var rect = btn.getBoundingClientRect();
      var pad = 8;
      m.style.top = Math.max(pad, rect.bottom + 6) + "px";
      m.style.left = Math.max(pad, rect.left) + "px";
      requestAnimationFrame(function () {
        var box = m.getBoundingClientRect();
        if (box.right > window.innerWidth - pad) m.style.left = Math.max(pad, window.innerWidth - box.width - pad) + "px";
        if (box.bottom > window.innerHeight - pad) m.style.top = Math.max(pad, rect.top - box.height - 6) + "px";
      });
    }
    document.addEventListener("click", function (ev) {
      var btn = ev.target && ev.target.closest && ev.target.closest(".server-jump-btn");
      if (btn) { ev.preventDefault(); ev.stopPropagation(); openMenu(btn); return; }
      if (menu && !menu.hidden && ev.target && menu.contains(ev.target)) {
        closeMenu();
        return;
      }
      closeMenu();
    }, true);
    document.addEventListener("keydown", function (ev) { if (ev.key === "Escape") closeMenu(); });
    window.addEventListener("scroll", closeMenu, true);
    window.addEventListener("resize", closeMenu);
  })();

  // Fetch-based JSON export download (inventory.json)
  document.addEventListener("click", function (e) {
    var btn = e.target && e.target.closest && e.target.closest("[data-export-url]");
    if (!btn) return;
    e.preventDefault();
    var url = btn.getAttribute("data-export-url");
    if (!url) return;
    showBusy(btn.getAttribute("data-busy") || "Exporting…");
    fetch(url, { credentials: "same-origin" })
      .then(function (resp) {
        if (!resp.ok) {
          return resp.text().then(function (t) { throw new Error(t || resp.statusText || "export failed"); });
        }
        var cd = resp.headers.get("Content-Disposition") || "";
        var match = /filename\*?=(?:UTF-8''|")?([^\";]+)/i.exec(cd);
        var filename = match ? decodeURIComponent(match[1].replace(/"/g, "")) : "inventory.json";
        return resp.blob().then(function (blob) { return { blob: blob, filename: filename }; });
      })
      .then(function (file) {
        var objectUrl = URL.createObjectURL(file.blob);
        var a = document.createElement("a");
        a.href = objectUrl;
        a.download = file.filename;
        document.body.appendChild(a);
        a.click();
        a.remove();
        URL.revokeObjectURL(objectUrl);
      })
      .catch(function (err) { window.alert(err && err.message ? err.message : String(err)); })
      .finally(hideBusy);
  });

  // =========================================================================
  // 7. SHARED HOST PARTITIONS COMPONENT (state persisted in Store slice)
  // =========================================================================

  var HostPartitions = (function () {
    var ROW_H = 36;
    var SCAN_CONCURRENCY = 8;

    function htmlMarkup() {
      return (
        '<section class="host-parts panel" data-copper-host-parts>' +
        "<h2>Host partitions</h2>" +
        '<p class="sub">Scan every OS-visible disk — HBA, JBOD, NVMe, md arrays, and RAID logical drives — and clear leftover partition tables (including ESP) so old OS/EFI volumes cannot compete after Deploy. This zaps GPT/MBR signatures — it does <b>not</b> zero the whole disk. The live-OS / install-media disk is always skipped. In batch mode, check the servers you want to wipe; only the focused server’s table is shown (list stays fast at 1000+ hosts).</p>' +
        '<div class="btnrow">' +
          '<button class="btn" type="button" data-hp="scan">Scan partitions</button>' +
          '<button class="btn" type="button" data-hp="select-all" disabled>Select all scanned</button>' +
          '<button class="btn" type="button" data-hp="select-esp" disabled>Select with ESP</button>' +
          '<button class="btn" type="button" data-hp="select-none" disabled>Select none</button>' +
          '<button class="btn danger" type="button" data-hp="wipe" disabled>Clear selected partitions</button>' +
        "</div>" +
        '<div class="parts-toolbar" data-hp="toolbar" hidden>' +
          '<input type="search" data-hp="filter" placeholder="Filter servers…" autocomplete="off">' +
          '<span class="stat" data-hp="stats"></span>' +
        "</div>" +
        '<div data-hp="view" class="parts-empty">Scan to list disks and partitions on the live OS.</div>' +
        "</section>"
      );
    }

    function mount(opts) {
      opts = opts || {};
      var root = opts.root;
      if (!root) return null;
      var st = opts.state; // persisted slice in CopperStore!
      var serverIds = (opts.serverIds || []).slice();
      var nameById = opts.nameById || {};
      var mounted = true;
      var partsListEls = null;

      function q(sel) { return root.querySelector(sel); }
      function isBusy() { return opts.isBusy ? !!opts.isBusy() : !!st.busy; }
      function setBusy(v) { st.busy = !!v; if (opts.setBusy) opts.setBusy(!!v); }
      function log(msg, level) { if (opts.log) opts.log(msg, level || "local"); }
      function notify(msg, isError) { if (opts.notify) opts.notify(msg, !!isError); }
      function showActivity() { if (opts.showActivity) opts.showActivity(); }
      function setActivityStatus(text, isError) { if (opts.setActivityStatus) opts.setActivityStatus(text, !!isError); }
      function clearBanner() { if (opts.clearBanner) opts.clearBanner(); }
      function confirmWipe(title, body, cmd) {
        if (opts.confirm) return Promise.resolve(opts.confirm(title, body, cmd));
        return confirmDialog(title, body, cmd);
      }
      function diskExtraHTML(d) { return opts.diskExtraHTML ? (opts.diskExtraHTML(d) || "") : ""; }
      function footerHTML(scan) { return opts.footerHTML ? (opts.footerHTML(scan) || "") : ""; }

      function summary(scan) {
        var disks = 0, parts = 0, esp = 0, wipeable = false;
        (scan && scan.disks ? scan.disks : []).forEach(function (d) {
          disks++;
          if (!d.protected) wipeable = true;
          (d.partitions || []).forEach(function (p) {
            parts++;
            if (p.esp) esp++;
          });
        });
        return { disks: disks, parts: parts, esp: esp, wipeable: wipeable };
      }

      function entryMeta(entry) {
        if (!entry) return { cls: "", text: "—" };
        if (entry.error) return { cls: "err", text: "error" };
        if (!entry.scan) return { cls: "", text: "…" };
        if (entry.esp) return { cls: "esp", text: entry.esp + " ESP" };
        if (entry.parts) return { cls: "ok", text: entry.parts + " part" + (entry.parts === 1 ? "" : "s") };
        return { cls: "ok", text: entry.disks + " disk" + (entry.disks === 1 ? "" : "s") };
      }

      function filteredIds() {
        var f = (st.filter || "").trim().toLowerCase();
        var out = [];
        for (var i = 0; i < serverIds.length; i++) {
          var id = serverIds[i];
          if (!st.byId[id]) continue;
          if (!f) { out.push(id); continue; }
          var nm = (nameById[id] || String(id)).toLowerCase();
          var err = (st.byId[id].error || "").toLowerCase();
          if (nm.indexOf(f) >= 0 || String(id).indexOf(f) >= 0 || err.indexOf(f) >= 0) out.push(id);
        }
        return out;
      }

      function updateStats() {
        if (!mounted) return;
        var scanned = 0, errors = 0, withEsp = 0, wipeableN = 0;
        Object.keys(st.byId).forEach(function (k) {
          var e = st.byId[k];
          scanned++;
          if (e.error) errors++;
          if (e.esp) withEsp++;
          if (e.wipeable) wipeableN++;
        });
        var checked = st.checked.size;
        var el = q('[data-hp="stats"]');
        if (el) {
          el.innerHTML =
            "<b>" + checked + "</b> selected · <b>" + scanned + "</b>/" + serverIds.length + " scanned" +
            (errors ? " · <b>" + errors + "</b> errors" : "") +
            (withEsp ? " · <b>" + withEsp + "</b> with ESP" : "") +
            " · <b>" + wipeableN + "</b> wipeable";
        }
        var hasScanned = scanned > 0;
        ['[data-hp="select-all"]', '[data-hp="select-esp"]', '[data-hp="select-none"]'].forEach(function (s) {
          var b = q(s);
          if (b) b.disabled = !hasScanned;
        });
        var wipeBtn = q('[data-hp="wipe"]');
        if (wipeBtn) {
          var can = false;
          st.checked.forEach(function (id) {
            var e = st.byId[id];
            if (e && e.wipeable && !e.error) can = true;
          });
          wipeBtn.disabled = !can;
          wipeBtn.textContent = checked ? ("Clear selected partitions (" + checked + ")") : "Clear selected partitions";
        }
        var tb = q('[data-hp="toolbar"]');
        if (tb) tb.hidden = !hasScanned;
      }

      function tableHTML(scan) {
        if (!scan || !(scan.disks || []).length) return '<p class="parts-empty">No disks reported by lsblk.</p>';
        var rows = [];
        scan.disks.forEach(function (d) {
          var link = diskExtraHTML(d);
          var prot = d.protected
            ? ' <span class="prot">protected' + (d.protect_reason ? ": " + esc(d.protect_reason) : "") + "</span>"
            : "";
          rows.push(
            '<tr class="disk-row"><td colspan="6"><code>' + esc(d.path) + "</code> · " + esc(d.size || "?") +
            (d.model ? " · " + esc(d.model) : "") + (d.tran ? " · " + esc(d.tran) : "") + link + prot + "</td></tr>"
          );
          var parts = d.partitions || [];
          if (!parts.length) {
            rows.push('<tr><td colspan="6" class="sub">no partitions</td></tr>');
            return;
          }
          parts.forEach(function (p) {
            var tags = [];
            if (p.esp) tags.push('<span class="esp">ESP</span>');
            if (p.mountpoint) tags.push("mnt " + esc(p.mountpoint));
            rows.push(
              "<tr><td><code>" + esc(p.path) + "</code></td><td>" + esc(p.size || "") + "</td><td>" +
              esc(p.fstype || p.type || "") + "</td><td>" + esc(p.partlabel || p.label || "") + "</td><td><code>" +
              esc(p.partuuid || "") + "</code></td><td>" + tags.join(" · ") + "</td></tr>"
            );
          });
        });
        return (
          '<table class="parts-table"><thead><tr><th>Device</th><th>Size</th><th>FS/type</th><th>Label</th><th>PARTUUID</th><th></th></tr></thead><tbody>' +
          rows.join("") + "</tbody></table>" +
          (scan.live_disk ? '<p class="hint">Live disk: <code>' + esc(scan.live_disk) + "</code></p>" : "") +
          footerHTML(scan)
        );
      }

      function renderDetail() {
        if (!mounted || !partsListEls || !partsListEls.detail) return;
        var detail = partsListEls.detail;
        var id = st.focusId;
        if (id == null) {
          detail.innerHTML = '<p class="parts-empty">Select a server in the list to inspect partitions.</p>';
          return;
        }
        var entry = st.byId[id];
        var title = "<h3>" + esc(nameById[id] || String(id)) + ' <span class="sub">#' + id + "</span></h3>";
        if (!entry) { detail.innerHTML = title + '<p class="parts-empty">Not scanned yet.</p>'; return; }
        if (entry.error) { detail.innerHTML = title + '<p class="error">' + esc(entry.error) + "</p>"; return; }
        detail.innerHTML = title + tableHTML(entry.scan);
      }

      function paintList() {
        if (!mounted || !partsListEls || !partsListEls.list || !partsListEls.inner) return;
        var ids = filteredIds();
        var list = partsListEls.list;
        var inner = partsListEls.inner;
        inner.style.height = ids.length * ROW_H + "px";
        var scrollTop = list.scrollTop;
        var viewH = list.clientHeight || 280;
        var start = Math.max(0, Math.floor(scrollTop / ROW_H) - 4);
        var end = Math.min(ids.length, Math.ceil((scrollTop + viewH) / ROW_H) + 4);
        var html = [];
        for (var i = start; i < end; i++) {
          var id = ids[i];
          var entry = st.byId[id];
          var meta = entryMeta(entry);
          var checked = st.checked.has(id);
          var active = id === st.focusId;
          html.push(
            '<div class="parts-row' + (active ? " active" : "") + '" data-id="' + id + '" style="top:' + (i * ROW_H) + "px;height:" + ROW_H + 'px">' +
            '<input type="checkbox" data-check="' + id + '"' + (checked ? " checked" : "") +
            (entry && entry.wipeable && !entry.error ? "" : " disabled") + ' aria-label="Select for wipe">' +
            '<span class="nm" title="' + esc(nameById[id] || String(id)) + '">' + esc(nameById[id] || String(id)) + "</span>" +
            '<span class="meta ' + meta.cls + '">' + esc(meta.text) + "</span></div>"
          );
        }
        inner.innerHTML = html.join("");
      }

      function ensureShell() {
        if (!mounted) return;
        var el = q('[data-hp="view"]');
        if (!el) return;
        if (el.dataset.shell === "1" && partsListEls) return;
        el.className = "";
        el.dataset.shell = "1";
        el.innerHTML =
          '<div class="parts-layout">' +
            '<div class="parts-list-wrap">' +
              '<div class="parts-list-head"><label><input type="checkbox" data-hp="head-check"> visible</label><span>Click a row to inspect · check to wipe</span></div>' +
              '<div class="parts-list" data-hp="list"><div class="parts-list-inner" data-hp="list-inner"></div></div>' +
            "</div>" +
            '<div class="parts-detail" data-hp="detail"></div>' +
          "</div>";
        partsListEls = {
          list: q('[data-hp="list"]'),
          inner: q('[data-hp="list-inner"]'),
          detail: q('[data-hp="detail"]'),
        };
        partsListEls.list.addEventListener("scroll", paintList, { passive: true });
        partsListEls.list.addEventListener("click", function (e) {
          var t = e.target;
          if (t && t.getAttribute && t.getAttribute("data-check") != null) {
            var cid = +t.getAttribute("data-check");
            if (t.checked) st.checked.add(cid); else st.checked.delete(cid);
            updateStats();
            e.stopPropagation();
            return;
          }
          var row = t && t.closest ? t.closest(".parts-row") : null;
          if (!row) return;
          st.focusId = +row.getAttribute("data-id");
          paintList();
          renderDetail();
        });
        var head = q('[data-hp="head-check"]');
        if (head) {
          head.addEventListener("change", function () {
            var ids = filteredIds();
            if (head.checked) {
              ids.forEach(function (id) {
                var e = st.byId[id];
                if (e && e.wipeable && !e.error) st.checked.add(id);
              });
            } else {
              ids.forEach(function (id) { st.checked.delete(id); });
            }
            updateStats();
            paintList();
          });
        }
      }

      function refreshUI() {
        if (!mounted) return;
        if (Object.keys(st.byId).length > 0) {
          ensureShell();
          updateStats();
          paintList();
          renderDetail();
        }
      }

      function storeResult(id, scan, error, storeOpts) {
        storeOpts = storeOpts || {};
        if (error) {
          st.byId[id] = { scan: null, error: String(error), disks: 0, parts: 0, esp: 0, wipeable: false };
          st.checked.delete(id);
          return;
        }
        var sum = summary(scan);
        st.byId[id] = { scan: scan, error: null, disks: sum.disks, parts: sum.parts, esp: sum.esp, wipeable: sum.wipeable };
        if (storeOpts.autoCheck && sum.wipeable) st.checked.add(id);
        else if (!sum.wipeable) st.checked.delete(id);
      }

      async function scanOnServer(id) {
        var j = await api("GET", "/api/servers/" + id + "/host/partitions");
        return j.scan || {};
      }

      async function scanParts() {
        if (isBusy()) return;
        setBusy(true);
        clearBanner();
        showActivity();
        var gen = ++st.gen;
        st.byId = Object.create(null);
        st.checked = new Set();
        st.focusId = serverIds[0] || null;
        serverIds.forEach(function (id) {
          st.byId[id] = { scan: null, error: null, disks: 0, parts: 0, esp: 0, wipeable: false };
        });
        refreshUI();
        setActivityStatus("scanning partitions…", false);
        var done = 0, okN = 0, failN = 0, total = serverIds.length;
        try {
          log("scanning partitions on " + total + " server(s) (concurrency " + SCAN_CONCURRENCY + ")…", "local");
          var lastPaint = 0;
          await mapPool(serverIds.slice(), SCAN_CONCURRENCY, async function (id) {
            if (gen !== st.gen) return;
            var name = nameById[id] || String(id);
            try {
              var scan = await scanOnServer(id);
              if (gen !== st.gen) return;
              storeResult(id, scan, null, { autoCheck: total <= 20 });
              okN++;
              var sum = summary(scan);
              if (total <= 40 || okN === 1 || okN === total || okN % 25 === 0 || sum.esp) {
                log(name + " — " + sum.disks + " disks / " + sum.parts + " parts" + (sum.esp ? " · " + sum.esp + " ESP" : ""), "local");
              }
            } catch (e) {
              if (gen !== st.gen) return;
              storeResult(id, null, e.message || e, {});
              failN++;
              log(name + " — scan failed: " + (e.message || e), "error");
            }
            done++;
            setActivityStatus("scan " + done + "/" + total + (failN ? " · " + failN + " failed" : ""), failN > 0);
            var now = Date.now();
            if (now - lastPaint > 200 || done === total) {
              lastPaint = now;
              updateStats();
              paintList();
              if (st.focusId === id) renderDetail();
            }
          });
          if (gen !== st.gen) return;
          if (st.focusId == null || !st.byId[st.focusId]) st.focusId = serverIds[0] || null;
          refreshUI();
          notify("Scanned " + okN + " server(s)" + (failN ? " · " + failN + " failed" : "") + " — check servers to wipe, then Clear selected");
          log("scan finished: " + okN + " ok, " + failN + " failed", failN ? "warn" : "local");
          setActivityStatus("scan done · " + okN + " ok · " + failN + " failed", failN > 0);
        } catch (e) {
          notify(String(e.message || e), true);
          log(String(e.message || e), "error");
          setActivityStatus("scan failed", true);
          refreshUI();
        } finally {
          setBusy(false);
        }
      }

      async function wipeOnServer(id) {
        try {
          var j = await api("POST", "/api/servers/" + id + "/storage/wipe-partitions", {});
          if (j.job_id) await Jobs.pollUntilDone(j.job_id, 600000);
          return { ok: true };
        } catch (e) {
          return { ok: false, error: String(e && e.message ? e.message : e) };
        }
      }

      async function wipeParts() {
        if (isBusy()) return;
        var ids = [];
        st.checked.forEach(function (id) {
          var e = st.byId[id];
          if (e && e.wipeable && !e.error) ids.push(id);
        });
        if (!ids.length) {
          notify("No wipeable servers selected — scan first, then check servers in the list", true);
          return;
        }
        var body = "Deletes ALL partition tables (including ESP) on every non-protected disk on " +
          ids.length + " selected server(s). Live-OS / install media is skipped. Does not zero the whole disk. This cannot be undone.";
        var ok = await confirmWipe("Clear partitions on " + ids.length + " server(s)?", body, "sgdisk -Z / wipefs -a on each disk (except live)");
        if (!ok) return;
        setBusy(true);
        clearBanner();
        showActivity();
        setActivityStatus("wiping partitions…", false);
        try {
          var okN = 0, failN = 0, done = 0, total = ids.length;
          log("wiping partitions on " + total + " server(s) (concurrency " + SCAN_CONCURRENCY + ")…", "local");
          await mapPool(ids.slice(), SCAN_CONCURRENCY, async function (id) {
            var name = nameById[id] || String(id);
            log(name + " — wipe partitions started", "local");
            var res = await wipeOnServer(id);
            if (res.ok) {
              okN++;
              log(name + " — wipe ok", "local");
              try {
                var scan = await scanOnServer(id);
                storeResult(id, scan, null, { autoCheck: false });
                st.checked.delete(id);
              } catch (e) {
                storeResult(id, null, e.message || e, {});
              }
            } else {
              failN++;
              log(name + " — wipe failed: " + (res.error || "error"), "error");
            }
            done++;
            setActivityStatus("wipe " + done + "/" + total + (failN ? " · " + failN + " failed" : ""), failN > 0);
            updateStats();
            paintList();
            if (st.focusId === id) renderDetail();
          });
          log("wipe finished: " + okN + " ok, " + failN + " failed", failN ? "warn" : "local");
          setActivityStatus("wipe done · " + okN + " ok · " + failN + " failed", failN > 0);
          if (failN) notify("Partition wipe finished with errors — see log", true);
          else notify("Partitions cleared on " + okN + " server(s)");
          refreshUI();
        } finally {
          setBusy(false);
        }
      }

      var scanBtn = q('[data-hp="scan"]');
      var wipeBtn = q('[data-hp="wipe"]');
      var selAll = q('[data-hp="select-all"]');
      var selEsp = q('[data-hp="select-esp"]');
      var selNone = q('[data-hp="select-none"]');
      if (scanBtn) scanBtn.addEventListener("click", scanParts);
      if (wipeBtn) wipeBtn.addEventListener("click", wipeParts);
      if (selAll) selAll.addEventListener("click", function () {
        Object.keys(st.byId).forEach(function (k) {
          var id = +k, e = st.byId[id];
          if (e && e.wipeable && !e.error) st.checked.add(id);
        });
        updateStats(); paintList();
      });
      if (selEsp) selEsp.addEventListener("click", function () {
        st.checked = new Set();
        Object.keys(st.byId).forEach(function (k) {
          var id = +k, e = st.byId[id];
          if (e && e.wipeable && !e.error && e.esp > 0) st.checked.add(id);
        });
        updateStats(); paintList();
      });
      if (selNone) selNone.addEventListener("click", function () {
        st.checked = new Set();
        updateStats(); paintList();
      });
      var filterEl = q('[data-hp="filter"]');
      if (filterEl) {
        filterEl.value = st.filter || "";
        var ft = null;
        filterEl.addEventListener("input", function () {
          st.filter = filterEl.value || "";
          if (ft) clearTimeout(ft);
          ft = setTimeout(paintList, 80);
        });
      }

      // Immediately restore any persisted scan results from Store!
      refreshUI();

      return {
        refreshAnnotations: function () { if (st.focusId != null) renderDetail(); },
        unmount: function () { mounted = false; },
      };
    }

    return { htmlMarkup: htmlMarkup, mount: mount };
  })();


  // =========================================================================
  // 8. VIEWS — PART A: Login, Servers, ServerForm, ServerDetail, Import
  // =========================================================================

  // --- LOGIN VIEW ---
  var LoginView = {
    mount: function (container, params) {
      document.title = "Login · copper control plane";
      var next = (params.query && params.query.get("next")) || "";
      if (!next || next === "/") {
        try {
          var saved = localStorage.getItem("copper_last_path") || "";
          if (saved.charAt(0) === "/" && saved.indexOf("/login") !== 0 && saved.indexOf("//") !== 0) {
            next = saved;
          }
        } catch (_e) {}
      }
      container.innerHTML =
        '<section class="auth">' +
          "<h1>Control plane</h1>" +
          '<p class="muted">Enter the master password from <code>config.yaml</code>.</p>' +
          '<form id="login-form" class="stack">' +
            '<input type="hidden" id="login-next" value="' + esc(next) + '">' +
            '<label>Master password<input type="password" id="login-password" required autofocus></label>' +
            '<button type="submit">Sign in</button>' +
          "</form>" +
        "</section>";
      var form = $("login-form");
      var pw = $("login-password");
      if (pw) pw.focus();
      if (form) {
        form.addEventListener("submit", async function (ev) {
          ev.preventDefault();
          Store.clearBanner();
          var val = pw ? pw.value : "";
          var dest = ($("login-next") && $("login-next").value) || "/";
          try {
            var res = await api("POST", "/api/login", { password: val, next: dest }, { allowUnauth: true });
            Store.state.session = {
              checked: true,
              authed: true,
              agent_mode: res.agent_mode || "",
              agent_url: res.agent_url || "",
              agent_last_seen: res.agent_last_seen || "",
              agent_os: res.agent_os || "",
            };
            Store.emit("session");
            Jobs.start();
            RouterRef.go(res.next || "/", { replace: true });
          } catch (err) {
            Store.setBanner("", err && err.message ? err.message : "Login failed");
            if (pw) { pw.value = ""; pw.focus(); }
          }
        });
      }
      return function () {};
    },
  };

  // --- SERVERS LIST VIEW ---
  var ServersView = (function () {
    function filtersFromQuery(q) {
      var hwNotRaw = String(q.get("hw_not") || "").toLowerCase();
      var f = {
        q: q.get("q") || "",
        status: q.get("status") || "",
        labels: q.getAll("label").filter(Boolean),
        not_labels: q.getAll("not_label").filter(Boolean),
        cpu: q.get("cpu") || "",
        cpu_not: q.get("cpu_not") || "",
        cpu_min: q.get("cpu_min") || "",
        ram_min: q.get("ram_min") || "",
        ram_max: q.get("ram_max") || "",
        gpu: q.get("gpu") || "",
        gpu_type: q.get("gpu_type") || "",
        gpu_type_not: q.get("gpu_type_not") || "",
        nic_min: q.get("nic_min") || "",
        psu_min: q.get("psu_min") || "",
        hdd_min: q.get("hdd_min") || "",
        nvme_min: q.get("nvme_min") || "",
        ssd_min: q.get("ssd_min") || "",
        hw_not: hwNotRaw === "1" || hwNotRaw === "true" || hwNotRaw === "yes",
      };
      return f;
    }

    function queryFromFilters(f) {
      var q = new URLSearchParams();
      if (f.q) q.set("q", f.q);
      if (f.status) q.set("status", f.status);
      (f.labels || []).forEach(function (l) { q.append("label", l); });
      (f.not_labels || []).forEach(function (l) { q.append("not_label", l); });
      ["cpu", "cpu_not", "cpu_min", "ram_min", "ram_max", "gpu", "gpu_type", "gpu_type_not", "nic_min", "psu_min", "hdd_min", "nvme_min", "ssd_min"].forEach(function (k) {
        if (f[k]) q.set(k, String(f[k]));
      });
      if (f.hw_not && countActiveHWFilters(f) > 0) q.set("hw_not", "1");
      return q;
    }

    function countActiveHWFilters(f) {
      var n = 0;
      ["cpu", "cpu_not", "cpu_min", "ram_min", "ram_max", "gpu", "gpu_type", "gpu_type_not", "nic_min", "psu_min", "hdd_min", "nvme_min", "ssd_min"].forEach(function (k) {
        if (f[k]) n++;
      });
      return n;
    }

    function isFilterActive(f) {
      return !!(f.q || f.status || (f.labels && f.labels.length) || (f.not_labels && f.not_labels.length) || countActiveHWFilters(f) > 0);
    }

    function isPowerCycleAction(action) {
      return action === "reboot" || action === "power-on" || action === "power-off" || action === "convert-uefi";
    }

    function powerCycleWarn(n, label) {
      return label + " " + n + " selected server(s)?\n\n" +
        "Power-cycle actions run at most 16 at a time (even if Settings executors are higher), " +
        "so a large inventory concurrency setting cannot stampede BMC resets.";
    }

    function defaultBatchSettings() {
      return {
        executors: 3,
        timeouts: { inventory: 180, reboot: 60, mount: 180, probe: 60, delete: 30, detect: 90 },
        limits: { max_executors: 1000, max_power_executors: 16 },
      };
    }

    function loadBatchSettings() {
      return api("GET", "/api/settings/batch")
        .then(function (body) {
          var s = body.settings || defaultBatchSettings();
          s.limits = body.limits || defaultBatchSettings().limits;
          return s;
        })
        .catch(function () { return defaultBatchSettings(); });
    }

    function mergeLabels(existing, add, mode) {
      var map = {};
      (existing || []).forEach(function (l) { map[String(l).toLowerCase()] = l; });
      (add || []).forEach(function (l) {
        var k = String(l).toLowerCase();
        if (mode === "remove") delete map[k];
        else map[k] = l;
      });
      return Object.keys(map).sort().map(function (k) { return map[k]; });
    }

    // Global job-done listener keeps Store.state.servers fresh even when user is on another view!
    window.addEventListener("copper-job-done", function (ev) {
      var detail = ev.detail || {};
      var job = detail.job || {};
      var result = detail.result || {};
      var sid = job.server_id;
      if (!sid) return;
      var st = Store.state.servers;
      var srv = st.list.find(function (x) { return String(x.id) === String(sid); });
      if (job.status === "ok") {
        if (job.type === "redfish.probe" && srv) srv.status = "bound";
        if (job.type === "storage.detect" && result.family) {
          var fam = String(result.family || "").trim();
          st.raidFamily[String(sid)] = (fam && fam !== "unknown" && fam !== "none") ? fam : "";
        }
        if (job.type === "redfish.inventory") {
          if (st.zipIds.indexOf(String(sid)) < 0) st.zipIds.push(String(sid));
        }
        st.rowStatus[String(sid)] = {
          busy: false,
          msg: shortType(job.type) + " ok",
          fullError: "",
          jobId: job.id || "",
          jobType: job.type || "",
          ok: true,
          expanded: false,
        };
      } else if (job.status === "error" || job.status === "cancelled") {
        var fullErr = String(job.error || job.status || "failed").trim();
        st.rowStatus[String(sid)] = {
          busy: false,
          msg: fullErr.split("\n")[0],
          fullError: fullErr,
          jobId: job.id || "",
          jobType: job.type || "",
          ok: false,
          expanded: true,
        };
      }
      Store.emit("servers");
    });

    function mount(container, params) {
      document.title = "Servers · copper control plane";
      var st = Store.state.servers;
      var mounted = true;
      var qs = params.query || new URLSearchParams();
      if (Array.from(qs.keys()).length > 0) {
        st.filters = filtersFromQuery(qs);
      }

      async function fetchServers(opts) {
        opts = opts || {};
        var q = queryFromFilters(st.filters);
        if (opts.reconcile === false) q.set("reconcile", "0");
        var url = "/api/servers" + (q.toString() ? "?" + q.toString() : "");
        try {
          var data = await api("GET", url);
          st.loaded = true;
          st.list = data.servers || [];
          st.totalCount = data.total_count || st.list.length;
          st.allLabels = data.all_labels || [];
          st.raidFamily = data.raid_family || {};
          st.dataIPs = data.data_ips || {};
          Store.state.session.agent_mode = data.agent_mode || Store.state.session.agent_mode;
          Store.state.session.agent_url = data.agent_url || Store.state.session.agent_url;
          Store.state.session.agent_last_seen = data.agent_last_seen || "";
          Store.state.session.agent_os = data.agent_os || "";
          // Drop selectedIds that are no longer in the filtered list
          var present = new Set(st.list.map(function (s) { return String(s.id); }));
          st.selectedIds.forEach(function (id) { if (!present.has(id)) st.selectedIds.delete(id); });
          if (st.selectedIds.size === 0) st.selectedOnly = false;
          if (mounted) render();
        } catch (err) {
          if (err && err.status !== 401) Store.setBanner("", err.message || String(err));
        }
      }

      function refreshRuntimeHint() {
        loadBatchSettings().then(function (s) {
          var maxE = (s.limits && s.limits.max_executors) || 1000;
          var maxP = (s.limits && s.limits.max_power_executors) || 16;
          st.runtimeHint =
            '<a href="/settings" data-copper-nav>Settings</a>' +
            " · executors " + s.executors + " (max " + maxE + "; power-cycle ≤" + maxP + ")" +
            " · timeouts inv/reboot/mount/probe " +
            s.timeouts.inventory + "/" + s.timeouts.reboot + "/" + s.timeouts.mount + "/" + (s.timeouts.probe || 60) + "s";
          var el = $("batch-runtime-hint");
          if (el) el.innerHTML = st.runtimeHint;
        });
      }

      function selectedServers() {
        return st.list.filter(function (s) { return st.selectedIds.has(String(s.id)); });
      }

      function selectionCaps(sel) {
        var n = sel.length;
        var caps = { delete: n > 0, labels: n > 0, probe: n > 0, boundOps: n > 0, detectRaid: n > 0, storage: n > 0, softRaid: n > 0, deploy: n > 0 };
        sel.forEach(function (s) {
          if (!(s.endpoint || "").trim()) caps.probe = false;
          if (s.status !== "bound" || !(s.endpoint || "").trim()) caps.boundOps = false;
        });
        return caps;
      }

      function updateBatchControls() {
        if (!mounted) return;
        var sel = selectedServers();
        var n = sel.length;
        var countEl = $("batch-count");
        if (countEl) countEl.textContent = n + " selected";
        var caps = selectionCaps(sel);
        var map = [
          ["batch-delete", caps.delete],
          ["batch-labels", caps.labels],
          ["batch-probe", caps.probe],
          ["batch-inventory", caps.boundOps],
          ["batch-power-on", caps.boundOps],
          ["batch-power-off", caps.boundOps],
          ["batch-reboot", caps.boundOps],
          ["batch-convert-uefi", caps.boundOps],
          ["batch-mount", caps.boundOps],
          ["batch-detect-raid", caps.detectRaid],
          ["batch-storage", caps.storage],
          ["batch-softraid", caps.softRaid],
          ["batch-deploy", caps.deploy],
        ];
        map.forEach(function (pair) {
          var b = $(pair[0]);
          if (!b) return;
          b.hidden = !pair[1];
          b.disabled = st.runningBatch || !pair[1];
        });
        var selAll = $("batch-select-all");
        if (selAll) {
          selAll.checked = st.list.length > 0 && n === st.list.length;
          selAll.indeterminate = n > 0 && n < st.list.length;
        }
        var selOnlyBtn = $("toggle-selected-only");
        if (selOnlyBtn) {
          var active = !!(st.selectedOnly && n > 0);
          selOnlyBtn.disabled = !active && n === 0;
          selOnlyBtn.classList.toggle("is-active", active);
          selOnlyBtn.setAttribute("aria-pressed", active ? "true" : "false");
          selOnlyBtn.textContent = active ? "# ✓" : "#";
          selOnlyBtn.title = active
            ? ("Showing " + n + " selected server" + (n === 1 ? "" : "s") + " only — click to show all")
            : (n > 0 ? ("Click to show only the " + n + " selected server" + (n === 1 ? "" : "s")) : "Select servers to filter by checked");
        }
        var zip = $("batch-zip");
        if (zip) {
          if (st.zipIds.length) {
            zip.hidden = false;
            zip.href = "/api/servers/inventory.zip?ids=" + st.zipIds.join(",");
          } else {
            zip.hidden = true;
          }
        }
      }

      function paintBusyRows() {
        if (!mounted) return;
        var tbl = $("servers-table");
        if (!tbl) return;
        var busy = Jobs.busyMap();
        var errCount = 0;
        var openErrCount = 0;
        tbl.querySelectorAll("tr[data-server-id]").forEach(function (row) {
          var id = row.getAttribute("data-server-id");
          var info = busy[id];
          var rs = st.rowStatus[id];
          var spin = row.querySelector(".row-status");
          var slot = row.querySelector(".srv-status-slot");
          var errRow = tbl.querySelector('tr.srv-error-row[data-error-for="' + id + '"]');
          if (info) {
            row.classList.add("is-server-busy");
            row.classList.remove("has-error-open");
            if (spin) { spin.hidden = false; spin.setAttribute("aria-hidden", "false"); }
            if (slot) {
              slot.hidden = false;
              var busyLabel = shortType(info.type) + " · " + (info.phase || info.status || "busy");
              slot.innerHTML = '<span class="srv-row-pill" title="' + esc(busyLabel) + '">' + esc(busyLabel) + "</span>";
            }
            if (errRow) errRow.hidden = true;
          } else {
            row.classList.remove("is-server-busy");
            if (spin) { spin.hidden = true; spin.setAttribute("aria-hidden", "true"); }
            if (rs && rs.ok === false && (rs.fullError || rs.msg)) {
              errCount++;
              var isOpen = rs.expanded !== false;
              if (isOpen) openErrCount++;
              var errKind = rs.jobType ? shortType(rs.jobType) : "error";
              var fullText = rs.fullError || rs.msg || "failed";
              row.classList.toggle("has-error-open", isOpen);
              if (slot) {
                slot.hidden = false;
                slot.innerHTML =
                  '<button type="button" class="srv-row-pill is-error srv-error-toggle" data-id="' + esc(id) + '" aria-expanded="' + (isOpen ? "true" : "false") + '" title="' + esc(fullText) + '">' +
                    "Error · " + esc(errKind) + (isOpen ? " ▾" : " ▸") +
                  "</button>";
              }
              if (errRow) {
                errRow.hidden = !isOpen;
                var td = errRow.querySelector("td");
                if (td) {
                  var jobLink = rs.jobId
                    ? '<a class="btn ghost" href="/jobs?id=' + encodeURIComponent(rs.jobId) + '" data-copper-nav>View job</a>'
                    : "";
                  td.innerHTML =
                    '<div class="srv-error-box">' +
                      '<div class="srv-error-main">' +
                        '<span class="srv-error-tag">' + esc(errKind) + " failed</span>" +
                        '<pre class="srv-error-text">' + esc(fullText) + "</pre>" +
                      "</div>" +
                      '<div class="srv-error-acts">' +
                        jobLink +
                        '<button type="button" class="btn ghost srv-error-dismiss" data-id="' + esc(id) + '" title="Dismiss error">Dismiss</button>' +
                      "</div>" +
                    "</div>";
                }
              }
            } else {
              row.classList.remove("has-error-open");
              if (errRow) errRow.hidden = true;
              if (slot) {
                if (rs && rs.msg) {
                  slot.hidden = false;
                  slot.innerHTML =
                    '<span class="srv-row-pill' + (rs.ok === true ? " is-ok" : "") + '" title="' + esc(rs.msg) + '">' + esc(rs.msg) + "</span>" +
                    (rs.ok === true ? '<button type="button" class="srv-row-pill-clear srv-error-dismiss" data-id="' + esc(id) + '" title="Clear status">×</button>' : "");
                } else {
                  slot.hidden = true;
                  slot.innerHTML = "";
                }
              }
            }
          }
        });

        var errWrap = $("batch-errors-wrap");
        if (errWrap) {
          errWrap.hidden = errCount === 0;
          var errBadge = $("batch-errors-badge");
          if (errBadge) errBadge.textContent = errCount + " error" + (errCount === 1 ? "" : "s");
          var toggleBtn = $("batch-toggle-errors");
          if (toggleBtn) toggleBtn.textContent = openErrCount > 0 ? "Collapse errors" : "Show errors";
        }
      }

      function loadMediaCatalog() {
        var sel = $("batch-media-select");
        var meta = $("batch-media-meta");
        var baseWrap = $("batch-media-base-wrap");
        var baseInp = $("batch-media-base");
        if (sel) sel.innerHTML = '<option value="">— loading —</option>';
        return api("GET", "/api/media/files")
          .then(function (body) {
            var cat = body.catalog || {};
            st.mediaCatalog = cat;
            var baseURL = (cat.base_url || "").replace(/\/+$/, "");
            if (meta) {
              meta.textContent = "Folder " + (cat.folder || "?") + (baseURL ? " · base " + baseURL : "") + (cat.note ? " — " + cat.note : "");
            }
            if (baseWrap) baseWrap.hidden = !!baseURL;
            if (baseInp && baseURL) { baseInp.value = baseURL; st.mountDraft.base = baseURL; }
            if (sel) {
              var files = cat.files || [];
              sel.innerHTML = '<option value="">' + (files.length ? "— select a file —" : "— no files —") + "</option>" +
                files.map(function (f) {
                  var full = baseURL ? (baseURL + "/" + String(f.path).replace(/^\/+/, "")) : "";
                  var sz = typeof f.size === "number" ? (" (" + Math.round(f.size / (1024 * 1024)) + " MiB)") : "";
                  return '<option value="' + esc(f.path) + '" data-url="' + esc(full) + '" data-path="' + esc(f.path) + '"' +
                    (st.mountDraft.file === f.path ? " selected" : "") + ">" + esc(f.path + sz) + "</option>";
                }).join("");
            }
          })
          .catch(function (err) {
            if (sel) sel.innerHTML = '<option value="">— failed to load —</option>';
            if (meta) meta.textContent = err && err.message ? err.message : String(err);
            FloatLog.append("batch", "media catalog: " + (err && err.message ? err.message : String(err)), "error");
          });
      }

      async function runBatch(label, action, actionFn) {
        if (st.runningBatch) return;
        var sel = selectedServers();
        if (!sel.length) return;
        st.runningBatch = true;
        updateBatchControls();
        FloatLog.show("Batch / activity");
        FloatLog.startAgentFeed();
        var settings = await loadBatchSettings();
        var maxExec = (settings.limits && settings.limits.max_executors) || 1000;
        var maxPower = (settings.limits && settings.limits.max_power_executors) || 16;
        var executors = Math.max(1, Math.min(settings.executors || 3, maxExec));
        if (isPowerCycleAction(action)) executors = Math.min(executors, maxPower);
        FloatLog.append("batch", "queueing " + label + " on " + sel.length + " server(s) · submit pool ×" + executors +
          (isPowerCycleAction(action) ? " (power-cycle cap " + maxPower + ")" : "") + " (jobs continue in background)", "local");
        FloatLog.setStatus("queueing " + label + "…", false);
        var queuedIds = [], fail = 0, done = 0;
        await mapPool(sel, executors, async function (srv) {
          var id = String(srv.id);
          st.rowStatus[id] = { busy: true, msg: "queueing…", fullError: "", jobId: "", jobType: label, ok: null, expanded: false };
          paintBusyRows();
          try {
            var data = await actionFn(srv);
            if (data && data.job_id) Jobs.track(data.job_id);
            if (data && data.jobs) Jobs.trackMany(data.jobs);
            var jobId = data && data.job_id;
            st.rowStatus[id] = {
              busy: !!jobId,
              msg: jobId ? ("queued · " + String(jobId).slice(0, 8)) : "ok",
              fullError: "",
              jobId: jobId || "",
              jobType: label,
              ok: jobId ? null : true,
              expanded: false,
            };
            queuedIds.push(id);
            FloatLog.append("batch", srv.name + " — queued" + (jobId ? " job " + jobId : ""), "local");
          } catch (err) {
            fail++;
            var msg = err && err.message ? err.message : String(err);
            st.rowStatus[id] = {
              busy: false,
              msg: msg.split("\n")[0],
              fullError: msg,
              jobId: "",
              jobType: label,
              ok: false,
              expanded: true,
            };
            FloatLog.append("batch", srv.name + " — queue failed: " + msg, "error");
          } finally {
            done++;
            FloatLog.setStatus("queued " + label + " · " + done + "/" + sel.length, false);
            paintBusyRows();
          }
        });
        st.runningBatch = false;
        updateBatchControls();
        FloatLog.append("batch", label + " submitted: " + queuedIds.length + " queued, " + fail + " failed — follow progress under Jobs", fail ? "warn" : "local");
        FloatLog.setStatus("queued · " + queuedIds.length + " · open Jobs dock", fail > 0);
      }

      function render() {
        if (!mounted) return;
        var f = st.filters;
        var active = isFilterActive(f);
        var sess = Store.state.session;
        var agentSub = "Agent: <code>" + esc(sess.agent_url || "") + "</code>" +
          (sess.agent_mode === "poll" && sess.agent_last_seen
            ? " — last seen <code>" + esc(sess.agent_last_seen) + "</code>" + (sess.agent_os ? " (" + esc(sess.agent_os) + ")" : "")
            : "");
        var labelSet = {};
        (f.labels || []).forEach(function (l) { labelSet[l.toLowerCase()] = true; });
        var notLabelSet = {};
        (f.not_labels || []).forEach(function (l) { notLabelSet[l.toLowerCase()] = true; });

        var labelsHTML = "";
        if (st.allLabels.length) {
          labelsHTML =
            '<fieldset class="filter-labels"><legend>Labels <span class="muted">(click: AND · click again: NOT · click again: off)</span></legend><div class="label-chip-row">' +
            st.allLabels.map(function (l) {
              var low = l.toLowerCase();
              var state = notLabelSet[low] ? "exclude" : (labelSet[low] ? "include" : "off");
              var cls = state === "include" ? "is-on" : (state === "exclude" ? "is-not" : "");
              var prefix = state === "include" ? '<span class="chip-op">+</span>' : (state === "exclude" ? '<span class="chip-op">NOT</span>' : "");
              var hiddenInp = state === "include"
                ? '<input type="hidden" name="label" value="' + esc(l) + '">'
                : (state === "exclude" ? '<input type="hidden" name="not_label" value="' + esc(l) + '">' : "");
              return '<span class="label-chip-wrap">' +
                '<button type="button" class="label-chip label-chip-toggle ' + cls + '" data-label="' + esc(l) + '" data-state="' + state + '" aria-pressed="' + (state !== "off" ? "true" : "false") + '">' +
                  prefix + "<span>" + esc(l) + "</span>" +
                "</button>" +
                hiddenInp +
                '<button type="button" class="label-chip-del" data-label="' + esc(l) + '" title="Delete label “' + esc(l) + '” from all servers" aria-label="Delete label ' + esc(l) + '">×</button>' +
              "</span>";
            }).join("") +
            "</div></fieldset>";
        }

        var tableHTML = "";
        if (!st.loaded) {
          tableHTML = '<p class="muted">Loading servers…</p>';
        } else if (!st.list.length) {
          tableHTML = active
            ? '<p class="empty">No servers match these filters. <a href="/" id="clear-filters-empty">Clear filters</a>.</p>'
            : '<p class="empty">No servers yet. Add BMC endpoints manually or <a href="/servers/import" data-copper-nav>import data</a> (CSV / NetBox). Imported rows stay <em>declared</em> until you Probe with credentials or OOB DHCP matches MAC/IP.</p>';
        } else {
          if (st.selectedIds.size === 0 && st.selectedOnly) st.selectedOnly = false;
          var visibleList = (st.selectedOnly && st.selectedIds.size > 0)
            ? st.list.filter(function (s) { return st.selectedIds.has(String(s.id)); })
            : st.list;
          var rows = visibleList.map(function (srv, idx) {
            var sid = String(srv.id);
            var dip = st.dataIPs[sid] || "";
            var rf = st.raidFamily[sid] || "";
            var hw = srv.hardware;
            var checked = st.selectedIds.has(sid);
            var labelsHTMLRow = (srv.labels && srv.labels.length)
              ? '<div class="srv-labels label-chip-row">' + srv.labels.map(function (l) {
                  return '<span class="badge badge-label' + (l === "installed" ? " badge-installed" : "") + '">' + esc(l) + "</span>";
                }).join("") + "</div>"
              : "";
            var subBits = [];
            if (srv.chassis_id) subBits.push('<span>chassis <code>' + esc(srv.chassis_id) + "</code></span>");
            if (srv.username) subBits.push("<span>user " + esc(srv.username) + "</span>");
            var subHTML = subBits.length ? ('<div class="srv-sub">' + subBits.join("") + "</div>") : "";

            var statusBadge = (srv.status === "declared"
              ? '<span class="badge badge-declared">declared</span>'
              : '<span class="badge badge-bound">bound</span>') +
              (srv.source === "import" ? '<span class="srv-source">· csv</span>' : srv.source === "netbox" ? '<span class="srv-source">· netbox</span>' : "");

            var hwLine1 = [];
            var hwLine2 = [];
            if (hw) {
              if (hw.cpu_summary) hwLine1.push('<span class="badge badge-hw" title="' + esc(hw.cpu_summary) + '">' + esc(hw.cpu_summary) + "</span>");
              if (hw.ram_summary) hwLine1.push('<span class="badge badge-hw">' + esc(hw.ram_summary) + "</span>");
              if (hw.storage && hw.storage.length) {
                hw.storage.forEach(function (b) {
                  hwLine2.push('<span class="badge badge-hw" title="' + esc(hw.storage_summary || "") + '">' + esc(b.key) + "×" + b.count + "</span>");
                });
              }
              if (hw.nic_count) hwLine2.push('<span class="badge badge-hw">NIC×' + hw.nic_count + "</span>");
              if (hw.has_gpu && hw.gpu_summary) hwLine2.push('<span class="badge badge-hw" title="' + esc(hw.gpu_summary) + '">' + esc(hw.gpu_summary) + "</span>");
              if (hw.psu_count) hwLine2.push('<span class="badge badge-hw">PSU×' + hw.psu_count + "</span>");
            }
            var raidSpan = '<span class="raid-cell">' + (rf ? '<span class="badge badge-raid">' + esc(rf) + "</span>" : "") + "</span>";
            var hwHTML;
            if (!hwLine1.length && !hwLine2.length && !rf) {
              hwHTML = '<div class="srv-hw"><span class="muted" title="Run Inventory to fill hardware facts">—</span>' + raidSpan + "</div>";
            } else {
              hwHTML =
                '<div class="srv-hw">' +
                  (hwLine1.length ? '<div class="srv-hw-row">' + hwLine1.join("") + "</div>" : "") +
                  '<div class="srv-hw-row">' + hwLine2.join("") + raidSpan + "</div>" +
                "</div>";
            }

            var netHTML =
              '<div class="srv-net">' +
                '<span class="srv-net-k">Data</span><span class="srv-net-v data-ip-cell" title="Live Data DHCP lease — SSH / RAID / deploy target">' +
                  (dip ? '<code class="data-ip">' + esc(dip) + "</code>" : '<span class="muted">—</span>') +
                "</span>" +
                '<span class="srv-net-k">BMC</span><span class="srv-net-v">' +
                  (srv.endpoint ? "<code>" + esc(srv.endpoint) + "</code>" : '<span class="muted">pending</span>') +
                "</span>" +
                (srv.mac ? ('<span class="srv-net-k">MAC</span><span class="srv-net-v"><code>' + esc(srv.mac) + "</code></span>") : "") +
              "</div>";

            return (
              '<tr data-server-id="' + sid + '" data-server-name="' + esc(srv.name) + '" data-status="' + esc(srv.status) + '" data-raid="' + esc(rf) + '">' +
                '<td class="col-num muted">' + (idx + 1) + "</td>" +
                '<td class="col-check"><input type="checkbox" class="batch-check" value="' + sid + '"' + (checked ? " checked" : "") + ' title="Select for batch actions"></td>' +
                '<td class="col-server">' +
                  '<div class="srv-head">' +
                    '<span class="row-status" hidden aria-hidden="true"><svg class="row-spinner" viewBox="0 0 24 24" width="16" height="16" aria-hidden="true"><circle class="busy-track" cx="12" cy="12" r="9" fill="none" stroke-width="2.5"/><circle class="busy-arc row-arc" cx="12" cy="12" r="9" fill="none" stroke-width="2.5" stroke-linecap="round" stroke-dasharray="40 56"/></svg></span>' +
                    '<a class="srv-name" href="/servers/' + sid + '" data-copper-nav>' + esc(srv.name) + "</a>" +
                    statusBadge +
                  "</div>" +
                  subHTML +
                  labelsHTMLRow +
                  '<div class="srv-status-slot" hidden></div>' +
                "</td>" +
                '<td class="col-network">' + netHTML + "</td>" +
                '<td class="col-hardware">' + hwHTML + "</td>" +
                '<td class="col-actions"><div class="srv-actions">' +
                  '<a href="/servers/' + sid + '" data-copper-nav>Open</a>' +
                  '<a href="/servers/' + sid + '/storage" data-copper-nav>Storage</a>' +
                  '<a href="/servers/' + sid + '/softraid" data-copper-nav>Soft RAID</a>' +
                  '<a href="/servers/' + sid + '/deploy" data-copper-nav>Deploy</a>' +
                  '<button type="button" class="linkish row-delete-btn" data-id="' + sid + '" data-name="' + esc(srv.name) + '">Delete</button>' +
                "</div></td>" +
              "</tr>" +
              '<tr class="srv-error-row" data-error-for="' + sid + '" hidden><td colspan="6"></td></tr>'
            );
          }).join("");

          tableHTML =
            '<div class="batch-bar" id="batch-bar">' +
              '<div class="batch-select">' +
                '<label class="check"><input type="checkbox" id="batch-select-all" title="Select all servers"> Select</label>' +
                '<button type="button" class="btn ghost" id="batch-select-none">None</button>' +
                '<button type="button" class="btn ghost" id="batch-select-bound">Bound only</button>' +
                '<button type="button" class="btn ghost" id="batch-select-declared">Declared only</button>' +
                '<span class="muted" id="batch-count">0 selected</span>' +
                '<span class="batch-errors-wrap" id="batch-errors-wrap" hidden>' +
                  '<span class="batch-errors-badge" id="batch-errors-badge"></span>' +
                  '<button type="button" class="btn ghost btn-sm" id="batch-toggle-errors">Collapse errors</button>' +
                  '<button type="button" class="btn ghost btn-sm" id="batch-clear-errors">Clear errors</button>' +
                "</span>" +
                '<span class="muted" id="batch-runtime-hint">' + (st.runtimeHint || '<a href="/settings" data-copper-nav>Settings</a>') + "</span>" +
              "</div>" +
              '<div class="batch-actions">' +
                '<button type="button" class="btn" id="batch-probe" disabled>Probe</button>' +
                '<button type="button" class="btn" id="batch-inventory" disabled>Inventory</button>' +
                '<button type="button" class="btn" id="batch-power-on" disabled title="Redfish ResetType=On">Power on</button>' +
                '<button type="button" class="btn" id="batch-power-off" disabled title="Redfish ResetType=ForceOff">Power off</button>' +
                '<button type="button" class="btn" id="batch-reboot" disabled title="Redfish ResetType=ForceRestart">Reboot</button>' +
                '<button type="button" class="btn" id="batch-convert-uefi" disabled title="Persistent BIOS boot mode → UEFI via Redfish, then reboot">Convert to UEFI</button>' +
                '<button type="button" class="btn" id="batch-mount" disabled title="Mount ISO and one-time boot in UEFI mode">Mount &amp; boot</button>' +
                '<button type="button" class="btn" id="batch-detect-raid" disabled title="Requires live OS booted (Data DHCP lease) and live-OS SSH in Settings">Detect RAID</button>' +
                '<button type="button" class="btn" id="batch-storage" disabled title="Open storage console for selected servers">Storage</button>' +
                '<button type="button" class="btn" id="batch-softraid" disabled title="Open Soft RAID (mdadm) console for selected servers">Soft RAID</button>' +
                '<button type="button" class="btn" id="batch-deploy" disabled title="Provision Ubuntu cloud image (requires persisted HDD layout)">Deploy OS</button>' +
                '<button type="button" class="btn" id="batch-labels" disabled title="Add or remove labels on selected servers">Labels…</button>' +
                '<button type="button" class="btn danger" id="batch-delete" disabled>Delete</button>' +
                '<a class="btn ghost" id="batch-zip" hidden href="#">Download inventories ZIP</a>' +
              "</div>" +
            "</div>" +
            '<div id="batch-labels-panel" class="panel stack batch-mount-panel"' + (st.labelsPanelOpen ? "" : " hidden") + ">" +
              '<div class="row"><h2>Batch labels</h2><button type="button" class="btn ghost" id="batch-labels-cancel">Cancel</button></div>' +
              '<p class="muted">Add or remove as many labels as you want on every selected server. New names are created automatically. Separate with commas or newlines.</p>' +
              '<label>Labels<textarea id="batch-labels-input" rows="3" placeholder="prod, gpu&#10;rack-1" list="known-labels">' + esc(st.labelsDraft.text) + "</textarea></label>" +
              (st.allLabels.length ? '<datalist id="known-labels">' + st.allLabels.map(function (l) { return '<option value="' + esc(l) + '">'; }).join("") + "</datalist>" : "") +
              '<fieldset class="mount-source"><legend class="sr-only">Mode</legend>' +
                '<label class="check"><input type="radio" name="batch_label_mode" value="add"' + (st.labelsDraft.mode !== "remove" ? " checked" : "") + "> Add labels (keep existing)</label>" +
                '<label class="check"><input type="radio" name="batch_label_mode" value="remove"' + (st.labelsDraft.mode === "remove" ? " checked" : "") + "> Remove labels</label>" +
              "</fieldset>" +
              '<button type="button" class="btn" id="batch-labels-run">Apply to selected</button>' +
            "</div>" +
            '<div class="table-wrap"><table id="servers-table"><thead><tr>' +
              '<th class="col-num"><button type="button" id="toggle-selected-only" class="col-num-filter-btn' + (st.selectedOnly && st.selectedIds.size > 0 ? " is-active" : "") + '"' + (!st.selectedOnly && st.selectedIds.size === 0 ? " disabled" : "") + ' aria-pressed="' + (st.selectedOnly && st.selectedIds.size > 0 ? "true" : "false") + '" title="' + (st.selectedOnly && st.selectedIds.size > 0 ? "Showing selected only — click to show all" : (st.selectedIds.size > 0 ? "Click to show only selected servers" : "Select servers to filter by checked")) + '">' + (st.selectedOnly && st.selectedIds.size > 0 ? "# ✓" : "#") + "</button></th>" +
              '<th class="col-check"></th><th>Server</th><th>Network</th><th>Hardware</th><th>Actions</th>' +
            "</tr></thead><tbody>" + rows + "</tbody></table></div>" +
            '<div id="batch-mount-panel" class="panel stack batch-mount-panel"' + (st.mountPanelOpen ? "" : " hidden") + ">" +
              '<div class="row"><h2>Batch Mount &amp; boot</h2><button type="button" class="btn ghost" id="batch-mount-cancel">Cancel</button></div>' +
              '<p class="muted">Same image URL is sent to every selected server. BMC must reach the OOB media plane. One-time boot uses <code>BootSourceOverrideMode=UEFI</code>. If a host is pure Legacy, run <strong>Convert to UEFI</strong> first.</p>' +
              '<fieldset class="mount-source"><legend class="sr-only">Image source</legend>' +
                '<label class="check"><input type="radio" name="batch_url_source" value="library"' + (st.mountDraft.source !== "manual" ? " checked" : "") + "> Pick from copper_bmc media folder</label>" +
                '<label class="check"><input type="radio" name="batch_url_source" value="manual"' + (st.mountDraft.source === "manual" ? " checked" : "") + "> Enter URL manually</label>" +
              "</fieldset>" +
              '<div id="batch-mount-library" class="stack"' + (st.mountDraft.source === "manual" ? " hidden" : "") + ">" +
                '<p class="muted" id="batch-media-meta"></p>' +
                '<label>File<select id="batch-media-select"><option value="">— loading —</option></select></label>' +
                '<label id="batch-media-base-wrap" hidden>OOB media base URL (BMC-reachable)<input id="batch-media-base" type="url" value="' + esc(st.mountDraft.base) + '" placeholder="http://192.168.10.20:8080" autocomplete="off"></label>' +
              "</div>" +
              '<div id="batch-mount-manual" class="stack"' + (st.mountDraft.source !== "manual" ? " hidden" : "") + ">" +
                '<label>Image URL<input id="batch-image-url-manual" type="url" value="' + esc(st.mountDraft.manual) + '" placeholder="http://&lt;oob-ip&gt;:8080/os.iso" autocomplete="off"></label>' +
              "</div>" +
              '<label class="check"><input type="checkbox" id="batch-mount-boot-once"' + (st.mountDraft.bootOnce ? " checked" : "") + "> Boot once to media</label>" +
              '<label class="check"><input type="checkbox" id="batch-mount-reboot"' + (st.mountDraft.reboot ? " checked" : "") + "> Reboot after mount</label>" +
              '<button type="button" class="btn" id="batch-mount-run">Mount &amp; boot selected</button>' +
            "</div>";
        }

        var hwActiveCount = countActiveHWFilters(f);
        var hwOpen = st.hwFilterOpen || hwActiveCount > 0;
        container.innerHTML =
          '<section id="servers-page">' +
            '<div class="row">' +
              '<div><h1>Bare-metal servers</h1><p class="muted">' + agentSub + "</p></div>" +
              '<div class="actions">' +
                '<a class="btn" href="/servers/import" data-copper-nav>Import data</a>' +
                '<a class="btn" href="/servers/new" data-copper-nav>Add server</a>' +
                '<button type="button" class="btn" id="btn-sync-dhcp">Sync OOB DHCP + LLDP</button>' +
              "</div>" +
            "</div>" +
            '<form class="filter-bar" id="servers-filter">' +
              '<label class="filter-q">Search<input type="search" name="q" value="' + esc(f.q) + '" placeholder="name, chassis, MAC, label, CPU…" autocomplete="off"></label>' +
              '<label class="filter-status">Status<select name="status">' +
                '<option value=""' + (f.status === "" ? " selected" : "") + ">Any</option>" +
                '<option value="bound"' + (f.status === "bound" ? " selected" : "") + ">Bound</option>" +
                '<option value="declared"' + (f.status === "declared" ? " selected" : "") + ">Declared</option>" +
              "</select></label>" +
              '<div class="filter-actions"><button type="submit" class="btn">Filter</button>' +
                (active ? '<button type="button" class="btn ghost" id="btn-clear-filters">Clear</button>' : "") +
              "</div>" +
              labelsHTML +
              '<details class="filter-hw-details" id="filter-hw-details"' + (hwOpen ? " open" : "") + ">" +
                '<summary class="filter-hw-summary">Hardware filters <span class="muted">(from inventory · AND / NOT)</span>' +
                  (hwActiveCount > 0 ? '<span class="filter-hw-count">' + (f.hw_not ? "NOT · " : "") + hwActiveCount + " active</span>" : "") +
                "</summary>" +
                '<div class="filter-hw-grid">' +
                  '<label>CPU type<input type="text" name="cpu" value="' + esc(f.cpu) + '" placeholder="Xeon, EPYC…" autocomplete="off"></label>' +
                  '<label>Exclude CPU (NOT)<input type="text" name="cpu_not" value="' + esc(f.cpu_not) + '" placeholder="e.g. EPYC" autocomplete="off"></label>' +
                  '<label>Min CPUs<input type="number" name="cpu_min" min="0" value="' + esc(f.cpu_min) + '" placeholder="e.g. 2"></label>' +
                  '<label>Min RAM (GiB)<input type="number" name="ram_min" min="0" value="' + esc(f.ram_min) + '" placeholder="e.g. 128"></label>' +
                  '<label>Max RAM (GiB)<input type="number" name="ram_max" min="0" value="' + esc(f.ram_max) + '"></label>' +
                  '<label>GPU<select name="gpu"><option value=""' + (f.gpu === "" ? " selected" : "") + '>Any</option><option value="any"' + (/^(any|yes|1)$/i.test(f.gpu) ? " selected" : "") + '>Has GPU</option><option value="none"' + (/^(none|no|0)$/i.test(f.gpu) ? " selected" : "") + ">No GPU</option></select></label>" +
                  '<label>GPU type<input type="text" name="gpu_type" value="' + esc(f.gpu_type) + '" placeholder="A100, H100…" autocomplete="off"></label>' +
                  '<label>Exclude GPU (NOT)<input type="text" name="gpu_type_not" value="' + esc(f.gpu_type_not) + '" placeholder="e.g. A100" autocomplete="off"></label>' +
                  '<label>Min NICs<input type="number" name="nic_min" min="0" value="' + esc(f.nic_min) + '"></label>' +
                  '<label>Min PSUs<input type="number" name="psu_min" min="0" value="' + esc(f.psu_min) + '"></label>' +
                  '<label>Min HDDs<input type="number" name="hdd_min" min="0" value="' + esc(f.hdd_min) + '"></label>' +
                  '<label>Min NVMe<input type="number" name="nvme_min" min="0" value="' + esc(f.nvme_min) + '"></label>' +
                  '<label>Min SSDs<input type="number" name="ssd_min" min="0" value="' + esc(f.ssd_min) + '" placeholder="any SSD/NVMe"></label>' +
                  '<label class="check filter-hw-not"><input type="checkbox" name="hw_not" value="1"' + (f.hw_not ? " checked" : "") + '><span>Invert hardware match (NOT)</span></label>' +
                "</div>" +
              "</details>" +
            "</form>" +
            tableHTML +
          "</section>";

        bindEvents();
        updateBatchControls();
        paintBusyRows();
        if (st.mountPanelOpen) loadMediaCatalog();
      }

      function clearFilters() {
        st.filters = {
          q: "", status: "", labels: [], not_labels: [],
          cpu: "", cpu_not: "", cpu_min: "", ram_min: "", ram_max: "",
          gpu: "", gpu_type: "", gpu_type_not: "", nic_min: "", psu_min: "",
          hdd_min: "", nvme_min: "", ssd_min: "", hw_not: false,
        };
        history.replaceState({ copperSPA: true }, "", "/");
        fetchServers({ reconcile: false });
      }

      function bindEvents() {
        var filterForm = $("servers-filter");
        if (filterForm) {
          filterForm.addEventListener("submit", function (ev) {
            ev.preventDefault();
            var fd = new FormData(filterForm);
            st.filters = {
              q: String(fd.get("q") || "").trim(),
              status: String(fd.get("status") || ""),
              labels: fd.getAll("label").map(String).filter(Boolean),
              not_labels: fd.getAll("not_label").map(String).filter(Boolean),
              cpu: String(fd.get("cpu") || "").trim(),
              cpu_not: String(fd.get("cpu_not") || "").trim(),
              cpu_min: String(fd.get("cpu_min") || "").trim(),
              ram_min: String(fd.get("ram_min") || "").trim(),
              ram_max: String(fd.get("ram_max") || "").trim(),
              gpu: String(fd.get("gpu") || ""),
              gpu_type: String(fd.get("gpu_type") || "").trim(),
              gpu_type_not: String(fd.get("gpu_type_not") || "").trim(),
              nic_min: String(fd.get("nic_min") || "").trim(),
              psu_min: String(fd.get("psu_min") || "").trim(),
              hdd_min: String(fd.get("hdd_min") || "").trim(),
              nvme_min: String(fd.get("nvme_min") || "").trim(),
              ssd_min: String(fd.get("ssd_min") || "").trim(),
              hw_not: fd.get("hw_not") === "1",
            };
            var q = queryFromFilters(st.filters);
            history.replaceState({ copperSPA: true }, "", q.toString() ? "/?" + q.toString() : "/");
            fetchServers({ reconcile: false });
          });
          filterForm.addEventListener("click", async function (ev) {
            var toggleBtn = ev.target && ev.target.closest && ev.target.closest(".label-chip-toggle");
            if (toggleBtn) {
              ev.preventDefault();
              var cur = toggleBtn.getAttribute("data-state") || "off";
              var next = cur === "off" ? "include" : (cur === "include" ? "exclude" : "off");
              var lbl = toggleBtn.getAttribute("data-label") || "";
              toggleBtn.setAttribute("data-state", next);
              toggleBtn.setAttribute("aria-pressed", next !== "off" ? "true" : "false");
              toggleBtn.classList.toggle("is-on", next === "include");
              toggleBtn.classList.toggle("is-not", next === "exclude");
              var opEl = toggleBtn.querySelector(".chip-op");
              if (next === "off") {
                if (opEl) opEl.remove();
              } else {
                if (!opEl) {
                  opEl = document.createElement("span");
                  opEl.className = "chip-op";
                  toggleBtn.insertBefore(opEl, toggleBtn.firstChild);
                }
                opEl.textContent = next === "include" ? "+" : "NOT";
              }
              var wrap = toggleBtn.closest(".label-chip-wrap");
              if (wrap) {
                wrap.querySelectorAll('input[type="hidden"]').forEach(function (el) { el.remove(); });
                if (next !== "off" && lbl) {
                  var inp = document.createElement("input");
                  inp.type = "hidden";
                  inp.name = next === "include" ? "label" : "not_label";
                  inp.value = lbl;
                  wrap.appendChild(inp);
                }
              }
              return;
            }
            var delBtn = ev.target && ev.target.closest && ev.target.closest(".label-chip-del");
            if (!delBtn || delBtn.disabled) return;
            ev.preventDefault();
            ev.stopPropagation();
            var labelName = delBtn.getAttribute("data-label") || "";
            if (!labelName) return;
            var ok = window.confirm(
              'Delete label "' + labelName + '"?\n\n' +
              'This will permanently delete "' + labelName + '" and remove it from all servers that have it.'
            );
            if (!ok) return;
            delBtn.disabled = true;
            Store.clearBanner();
            showBusy('Deleting label "' + labelName + '"…');
            try {
              var res = await api("DELETE", "/api/labels", { name: labelName });
              var low = labelName.toLowerCase();
              st.filters.labels = (st.filters.labels || []).filter(function (x) {
                return String(x).toLowerCase() !== low;
              });
              st.filters.not_labels = (st.filters.not_labels || []).filter(function (x) {
                return String(x).toLowerCase() !== low;
              });
              var q = queryFromFilters(st.filters);
              history.replaceState({ copperSPA: true }, "", q.toString() ? "/?" + q.toString() : "/");
              var n = (res && typeof res.removed_from_servers === "number") ? res.removed_from_servers : 0;
              Store.setBanner(
                'Deleted label "' + labelName + '" (removed from ' + n + " server" + (n === 1 ? "" : "s") + ").",
                ""
              );
              await fetchServers({ reconcile: false });
            } catch (err) {
              Store.setBanner("", err.message || String(err));
              delBtn.disabled = false;
            } finally {
              hideBusy();
            }
          });
        }
        var clearBtn = $("btn-clear-filters");
        if (clearBtn) clearBtn.addEventListener("click", clearFilters);
        var clearEmpty = $("clear-filters-empty");
        if (clearEmpty) clearEmpty.addEventListener("click", function (ev) { ev.preventDefault(); clearFilters(); });

        var syncBtn = $("btn-sync-dhcp");
        if (syncBtn) {
          syncBtn.addEventListener("click", async function () {
            Store.clearBanner();
            showBusy("Syncing OOB DHCP + LLDP…");
            try {
              var res = await api("POST", "/api/servers/sync-dhcp");
              Store.setBanner(res.flash || "Synced", "");
              await fetchServers({ reconcile: false });
            } catch (err) {
              Store.setBanner("", err.message || String(err));
            } finally {
              hideBusy();
            }
          });
        }

        var hwDet = $("filter-hw-details");
        if (hwDet) hwDet.addEventListener("toggle", function () { st.hwFilterOpen = !!hwDet.open; });

        var tbl = $("servers-table");
        if (!tbl) return;

        tbl.addEventListener("change", function (ev) {
          var cb = ev.target && ev.target.closest && ev.target.closest(".batch-check");
          if (!cb) return;
          if (cb.checked) st.selectedIds.add(cb.value);
          else st.selectedIds.delete(cb.value);
          if (st.selectedOnly) {
            if (st.selectedIds.size === 0) st.selectedOnly = false;
            render();
            return;
          }
          updateBatchControls();
        });

        tbl.addEventListener("click", async function (ev) {
          var selOnlyToggle = ev.target && ev.target.closest && ev.target.closest("#toggle-selected-only");
          if (selOnlyToggle) {
            if (st.selectedOnly) {
              st.selectedOnly = false;
              render();
            } else if (st.selectedIds.size > 0) {
              st.selectedOnly = true;
              render();
            }
            return;
          }
          var toggleErr = ev.target && ev.target.closest && ev.target.closest(".srv-error-toggle");
          if (toggleErr) {
            var tid = toggleErr.getAttribute("data-id");
            if (tid && st.rowStatus[tid]) {
              st.rowStatus[tid].expanded = st.rowStatus[tid].expanded === false ? true : false;
              paintBusyRows();
            }
            return;
          }
          var dismissErr = ev.target && ev.target.closest && ev.target.closest(".srv-error-dismiss");
          if (dismissErr) {
            var did = dismissErr.getAttribute("data-id");
            if (did) {
              delete st.rowStatus[did];
              paintBusyRows();
            }
            return;
          }
          var del = ev.target && ev.target.closest && ev.target.closest(".row-delete-btn");
          if (!del) return;
          var id = del.getAttribute("data-id");
          var name = del.getAttribute("data-name") || id;
          if (!window.confirm("Delete " + name + "?")) return;
          try {
            await api("POST", "/api/servers/" + encodeURIComponent(id) + "/delete");
            st.selectedIds.delete(String(id));
            st.list = st.list.filter(function (s) { return String(s.id) !== String(id); });
            render();
          } catch (err) {
            Store.setBanner("", err.message || String(err));
          }
        });

        var toggleAllErrBtn = $("batch-toggle-errors");
        if (toggleAllErrBtn) toggleAllErrBtn.addEventListener("click", function () {
          var anyOpen = Object.keys(st.rowStatus).some(function (k) {
            var r = st.rowStatus[k];
            return r && r.ok === false && r.expanded !== false;
          });
          Object.keys(st.rowStatus).forEach(function (k) {
            var r = st.rowStatus[k];
            if (r && r.ok === false) r.expanded = !anyOpen;
          });
          paintBusyRows();
        });
        var clearAllErrBtn = $("batch-clear-errors");
        if (clearAllErrBtn) clearAllErrBtn.addEventListener("click", function () {
          Object.keys(st.rowStatus).forEach(function (k) {
            if (st.rowStatus[k] && st.rowStatus[k].ok === false) delete st.rowStatus[k];
          });
          paintBusyRows();
        });

        var selAll = $("batch-select-all");
        if (selAll) selAll.addEventListener("change", function () {
          st.selectedIds.clear();
          if (selAll.checked) st.list.forEach(function (s) { st.selectedIds.add(String(s.id)); });
          if (st.selectedOnly) {
            if (st.selectedIds.size === 0) st.selectedOnly = false;
            render();
            return;
          }
          tbl.querySelectorAll(".batch-check").forEach(function (c) { c.checked = selAll.checked; });
          updateBatchControls();
        });
        var selNone = $("batch-select-none");
        if (selNone) selNone.addEventListener("click", function () {
          st.selectedIds.clear();
          if (st.selectedOnly) {
            st.selectedOnly = false;
            render();
            return;
          }
          tbl.querySelectorAll(".batch-check").forEach(function (c) { c.checked = false; });
          updateBatchControls();
        });
        var selBound = $("batch-select-bound");
        if (selBound) selBound.addEventListener("click", function () {
          st.selectedIds.clear();
          st.list.forEach(function (s) { if (s.status === "bound") st.selectedIds.add(String(s.id)); });
          if (st.selectedOnly) {
            if (st.selectedIds.size === 0) st.selectedOnly = false;
            render();
            return;
          }
          tbl.querySelectorAll(".batch-check").forEach(function (c) { c.checked = st.selectedIds.has(c.value); });
          updateBatchControls();
        });
        var selDecl = $("batch-select-declared");
        if (selDecl) selDecl.addEventListener("click", function () {
          st.selectedIds.clear();
          st.list.forEach(function (s) { if (s.status === "declared") st.selectedIds.add(String(s.id)); });
          if (st.selectedOnly) {
            if (st.selectedIds.size === 0) st.selectedOnly = false;
            render();
            return;
          }
          tbl.querySelectorAll(".batch-check").forEach(function (c) { c.checked = st.selectedIds.has(c.value); });
          updateBatchControls();
        });

        var btnProbe = $("batch-probe");
        if (btnProbe) btnProbe.addEventListener("click", function () {
          runBatch("probe", "probe", function (s) { return api("POST", "/api/servers/" + s.id + "/actions/probe", null, { timeoutMs: 60000 }); });
        });
        var btnInv = $("batch-inventory");
        if (btnInv) btnInv.addEventListener("click", function () {
          runBatch("inventory", "inventory", function (s) { return api("POST", "/api/servers/" + s.id + "/actions/inventory", null, { timeoutMs: 60000 }); });
        });
        var btnOn = $("batch-power-on");
        if (btnOn) btnOn.addEventListener("click", function () {
          var sel = selectedServers();
          if (!window.confirm(powerCycleWarn(sel.length, "Power on"))) return;
          runBatch("power on", "power-on", function (s) { return api("POST", "/api/servers/" + s.id + "/actions/reset", { reset_type: "On" }, { timeoutMs: 60000 }); });
        });
        var btnOff = $("batch-power-off");
        if (btnOff) btnOff.addEventListener("click", function () {
          var sel = selectedServers();
          if (!window.confirm(powerCycleWarn(sel.length, "Power off") + "\nUses ForceOff (immediate).")) return;
          if (!Installed.confirmDestructive(Installed.installedNamesFromMeta(sel), "Force power-off")) return;
          runBatch("power off", "power-off", function (s) { return api("POST", "/api/servers/" + s.id + "/actions/reset", { reset_type: "ForceOff" }, { timeoutMs: 60000 }); });
        });
        var btnReboot = $("batch-reboot");
        if (btnReboot) btnReboot.addEventListener("click", function () {
          var sel = selectedServers();
          if (!window.confirm(powerCycleWarn(sel.length, "Reboot"))) return;
          if (!Installed.confirmDestructive(Installed.installedNamesFromMeta(sel), "Reboot")) return;
          runBatch("reboot", "reboot", function (s) { return api("POST", "/api/servers/" + s.id + "/actions/reset", { reset_type: "ForceRestart" }, { timeoutMs: 60000 }); });
        });
        var btnUEFI = $("batch-convert-uefi");
        if (btnUEFI) btnUEFI.addEventListener("click", function () {
          var sel = selectedServers();
          if (!window.confirm(powerCycleWarn(sel.length, "Convert to UEFI and reboot") +
            "\n\nSupermicro may require SFT-DCMS / OOB license for BIOS Redfish; if rejected, set Boot Mode in the BIOS UI.")) return;
          if (!Installed.confirmDestructive(Installed.installedNamesFromMeta(sel), "UEFI convert + reboot")) return;
          runBatch("convert-uefi", "convert-uefi", function (s) { return api("POST", "/api/servers/" + s.id + "/actions/convert-uefi", { reboot: true }, { timeoutMs: 60000 }); });
        });
        var btnDetect = $("batch-detect-raid");
        if (btnDetect) btnDetect.addEventListener("click", function () {
          runBatch("detect RAID", "detect", function (s) { return api("POST", "/api/servers/" + s.id + "/actions/detect-raid", null, { timeoutMs: 60000 }); });
        });
        var btnDel = $("batch-delete");
        if (btnDel) btnDel.addEventListener("click", function () {
          var sel = selectedServers();
          if (!window.confirm("Delete " + sel.length + " selected server(s) from inventory?\nThis cannot be undone.")) return;
          runBatch("delete", "delete", function (s) {
            return api("POST", "/api/servers/" + s.id + "/delete", null, { timeoutMs: 30000 }).then(function (data) {
              st.selectedIds.delete(String(s.id));
              st.list = st.list.filter(function (x) { return x.id !== s.id; });
              if (mounted) render();
              return data;
            });
          });
        });

        var btnStorage = $("batch-storage");
        if (btnStorage) btnStorage.addEventListener("click", function () {
          var sel = selectedServers();
          if (!sel.length) return;
          if (!Installed.confirmDestructive(Installed.installedNamesFromMeta(sel), "Opening Storage / changing RAID layout")) return;
          if (sel.length === 1) { RouterRef.go("/servers/" + sel[0].id + "/storage"); return; }
          var missing = [], families = {};
          sel.forEach(function (s) {
            var fam = (st.raidFamily[String(s.id)] || "").trim();
            if (!fam || fam === "unknown" || fam === "none") missing.push(s.name);
            else families[fam] = true;
          });
          if (missing.length) {
            window.alert("Run Detect RAID on every selected server first (and ensure a controller was found).\n\nStill missing: " + missing.join(", "));
            return;
          }
          if (Object.keys(families).length > 1) {
            window.alert("Selected servers have different RAID families (" + Object.keys(families).join(", ") + "). Batch storage needs the same controller family.");
            return;
          }
          RouterRef.go("/storage?ids=" + sel.map(function (s) { return s.id; }).join(","));
        });

        var btnSR = $("batch-softraid");
        if (btnSR) btnSR.addEventListener("click", function () {
          var sel = selectedServers();
          if (!sel.length) return;
          if (!Installed.confirmDestructive(Installed.installedNamesFromMeta(sel), "Opening Soft RAID (layout changes can destroy a provisioned OS)")) return;
          RouterRef.go(sel.length === 1 ? ("/servers/" + sel[0].id + "/softraid") : ("/softraid?ids=" + sel.map(function (s) { return s.id; }).join(",")));
        });

        var btnDeploy = $("batch-deploy");
        if (btnDeploy) btnDeploy.addEventListener("click", function () {
          var sel = selectedServers();
          if (!sel.length) return;
          if (!Installed.confirmDestructive(Installed.installedNamesFromMeta(sel), "Opening Deploy OS (can overwrite disks)")) return;
          RouterRef.go(sel.length === 1 ? ("/servers/" + sel[0].id + "/deploy") : ("/deploy?ids=" + sel.map(function (s) { return s.id; }).join(",")));
        });

        // Batch labels panel
        var btnLabels = $("batch-labels");
        var labelsPanel = $("batch-labels-panel");
        var labelsInput = $("batch-labels-input");
        if (btnLabels) btnLabels.addEventListener("click", function () {
          if (!selectedServers().length) return;
          st.mountPanelOpen = false;
          st.labelsPanelOpen = true;
          if ($("batch-mount-panel")) $("batch-mount-panel").hidden = true;
          if (labelsPanel) { labelsPanel.hidden = false; if (labelsInput) labelsInput.focus(); }
        });
        if ($("batch-labels-cancel")) $("batch-labels-cancel").addEventListener("click", function () {
          st.labelsPanelOpen = false;
          if (labelsPanel) labelsPanel.hidden = true;
        });
        if (labelsInput) labelsInput.addEventListener("input", function () { st.labelsDraft.text = labelsInput.value; });
        container.querySelectorAll('input[name="batch_label_mode"]').forEach(function (r) {
          r.addEventListener("change", function () { if (r.checked) st.labelsDraft.mode = r.value; });
        });
        if ($("batch-labels-run")) $("batch-labels-run").addEventListener("click", async function () {
          var sel = selectedServers();
          if (!sel.length) return;
          var labels = parseLabelInput(st.labelsDraft.text);
          if (!labels.length) { window.alert("Enter at least one label."); return; }
          var mode = st.labelsDraft.mode === "remove" ? "remove" : "add";
          if (mode === "remove" && Installed.hasLabel(labels)) {
            if (!Installed.confirmRemoveInstalled(sel.map(function (s) { return s.name; }))) return;
          }
          var ids = sel.map(function (s) { return s.id; });
          FloatLog.show("Batch / activity");
          FloatLog.setStatus((mode === "remove" ? "Removing" : "Adding") + " labels on " + ids.length + " server(s)…", false);
          FloatLog.append("batch", mode + " labels [" + labels.join(", ") + "] → " + ids.length + " server(s)", "local");
          try {
            await api("POST", "/api/servers/labels", { ids: ids, labels: labels, mode: mode }, { timeoutMs: 30000 });
            sel.forEach(function (s) { s.labels = mergeLabels(s.labels, labels, mode); });
            st.labelsPanelOpen = false;
            st.labelsDraft.text = "";
            FloatLog.setStatus("labels updated", false);
            FloatLog.append("batch", "labels ok", "local");
            render();
            fetchServers({ reconcile: false });
          } catch (err) {
            FloatLog.setStatus(err.message || String(err), true);
            FloatLog.append("batch", err.message || String(err), "error");
          }
        });

        // Batch mount panel
        var btnMount = $("batch-mount");
        var mountPanel = $("batch-mount-panel");
        if (btnMount) btnMount.addEventListener("click", function () {
          st.labelsPanelOpen = false;
          st.mountPanelOpen = true;
          if (labelsPanel) labelsPanel.hidden = true;
          if (mountPanel) { mountPanel.hidden = false; mountPanel.scrollIntoView({ behavior: "smooth", block: "nearest" }); }
          FloatLog.startAgentFeed();
          loadMediaCatalog();
        });
        if ($("batch-mount-cancel")) $("batch-mount-cancel").addEventListener("click", function () {
          st.mountPanelOpen = false;
          if (mountPanel) mountPanel.hidden = true;
        });
        container.querySelectorAll('input[name="batch_url_source"]').forEach(function (r) {
          r.addEventListener("change", function () {
            if (!r.checked) return;
            st.mountDraft.source = r.value;
            var lib = r.value === "library";
            if ($("batch-mount-library")) $("batch-mount-library").hidden = !lib;
            if ($("batch-mount-manual")) $("batch-mount-manual").hidden = lib;
          });
        });
        if ($("batch-media-select")) $("batch-media-select").addEventListener("change", function (e) { st.mountDraft.file = e.target.value; });
        if ($("batch-media-base")) $("batch-media-base").addEventListener("input", function (e) { st.mountDraft.base = e.target.value; });
        if ($("batch-image-url-manual")) $("batch-image-url-manual").addEventListener("input", function (e) { st.mountDraft.manual = e.target.value; });
        if ($("batch-mount-boot-once")) $("batch-mount-boot-once").addEventListener("change", function (e) { st.mountDraft.bootOnce = e.target.checked; });
        if ($("batch-mount-reboot")) $("batch-mount-reboot").addEventListener("change", function (e) { st.mountDraft.reboot = e.target.checked; });
        if ($("batch-mount-run")) $("batch-mount-run").addEventListener("click", function () {
          var imageURL = "";
          if (st.mountDraft.source === "manual") {
            imageURL = (st.mountDraft.manual || "").trim();
          } else {
            var s = $("batch-media-select");
            var opt = s && s.options[s.selectedIndex];
            if (opt && opt.value) {
              imageURL = opt.getAttribute("data-url") || "";
              if (!imageURL) {
                var base = (st.mountDraft.base || "").replace(/\/+$/, "");
                var path = (opt.getAttribute("data-path") || opt.value).replace(/^\/+/, "");
                if (base && path) imageURL = base + "/" + path;
              }
            }
          }
          if (!imageURL) {
            window.alert(st.mountDraft.source === "library" ? "Select a media file (and OOB base URL if prompted)." : "Enter an image URL.");
            return;
          }
          var sel = selectedServers();
          if (!window.confirm("Mount & boot on " + sel.length + " server(s)?\n" + imageURL)) return;
          if (!Installed.confirmDestructive(Installed.installedNamesFromMeta(sel), "Mount ISO + one-time boot (may reboot)")) return;
          st.mountPanelOpen = false;
          if (mountPanel) mountPanel.hidden = true;
          runBatch("mount & boot", "mount", function (sv) {
            return api("POST", "/api/servers/" + sv.id + "/actions/mount", {
              image_url: imageURL, boot_once: !!st.mountDraft.bootOnce, reboot: !!st.mountDraft.reboot,
            }, { timeoutMs: 60000 });
          });
        });
      }

      render();
      refreshRuntimeHint();
      fetchServers({ reconcile: true });

      var unsubJobs = Jobs.subscribe(paintBusyRows);
      var unsubSrv = Store.subscribe("servers", function () {
        if (!mounted) return;
        var ae = document.activeElement;
        if (ae && container.contains(ae) && /^(INPUT|TEXTAREA|SELECT)$/.test(ae.tagName)) {
          paintBusyRows();
          updateBatchControls();
          // Patch status / RAID cells in place so typing is never interrupted.
          var tbl = $("servers-table");
          if (tbl) {
            st.list.forEach(function (srv) {
              var row = tbl.querySelector('tr[data-server-id="' + srv.id + '"]');
              if (!row) return;
              if (srv.status === "bound") {
                row.setAttribute("data-status", "bound");
                var b = row.querySelector(".badge-declared");
                if (b) { b.className = "badge badge-bound"; b.textContent = "bound"; }
              }
              var fam = st.raidFamily[String(srv.id)] || "";
              row.setAttribute("data-raid", fam);
              var rc = row.querySelector(".raid-cell");
              if (rc) rc.innerHTML = fam ? ('<span class="badge badge-raid">' + esc(fam) + "</span>") : "";
            });
          }
          return;
        }
        render();
      });
      return function unmount() {
        mounted = false;
        unsubJobs();
        unsubSrv();
      };
    }

    return { mount: mount };
  })();

  // --- SERVER FORM VIEW (Add + Edit) ---
  var ServerFormView = {
    mount: function (container, params) {
      var editing = !!params.editing;
      var id = editing ? String(params.id) : "";
      var key = editing ? ("edit:" + id) : "new";
      document.title = (editing ? "Edit server" : "Add server") + " · copper control plane";
      var mounted = true;
      var drafts = Store.state.serverForm.byKey;
      if (!drafts[key]) {
        drafts[key] = {
          loaded: !editing,
          editing: editing,
          id: id,
          hadInstalled: false,
          origName: "",
          name: "", chassis_id: "", endpoint: "", mac: "",
          username: "", password: "", insecure: true,
          labels: "", notes: "",
          provisioned_hostname: "", provisioned_ip_cidr: "", provisioned_gw: "", provisioned_dns: "", provisioned_ntp: "",
          allLabels: Store.state.servers.allLabels.slice(),
        };
      }
      var d = drafts[key];

      function render() {
        if (!mounted) return;
        if (editing && !d.loaded) {
          container.innerHTML = '<section class="narrow"><h1>Edit server</h1><p class="muted">Loading…</p></section>';
          return;
        }
        container.innerHTML =
          '<section class="narrow">' +
            "<h1>" + (editing ? "Edit" : "Add") + " server</h1>" +
            (!editing ? '<p class="muted">Name, BMC username, and BMC password are required. Also fill <strong>at least one</strong> of chassis ID, Redfish endpoint, or iLO MAC — the others can stay empty. Saving creates a <strong>declared</strong> server. Open it and use <strong>Probe</strong> (or wait for OOB DHCP) to bind before Inventory / Boot / Reboot unlock.</p>' : "") +
            '<form id="server-edit-form" class="stack">' +
              '<label>Name<input name="name" required value="' + esc(d.name) + '" placeholder="rack1-node3"></label>' +
              '<label>Chassis ID<input name="chassis_id" value="' + esc(d.chassis_id) + '" placeholder="system serial (filled from Inventory)"></label>' +
              '<label>Redfish / iLO endpoint<input name="endpoint" value="' + esc(d.endpoint) + '" placeholder="https://192.168.0.100"></label>' +
              '<label>iLO / BMC MAC<input name="mac" value="' + esc(d.mac) + '" placeholder="aa:bb:cc:dd:ee:01"></label>' +
              '<label>BMC username<input name="username" required value="' + esc(d.username) + '"></label>' +
              '<label>BMC password<input type="password" name="password"' + (editing ? "" : " required") + ' value="' + esc(d.password) + '" placeholder="' + (editing ? "leave blank to keep" : "") + '"></label>' +
              '<label class="check"><input type="checkbox" name="insecure"' + (d.insecure ? " checked" : "") + "> Skip TLS certificate verify</label>" +
              '<label>Labels<textarea name="labels" rows="2" placeholder="prod, gpu, rack-1 (comma or newline; leave empty for none)" list="known-labels">' + esc(d.labels) + "</textarea></label>" +
              (d.allLabels.length ? '<datalist id="known-labels">' + d.allLabels.map(function (l) { return '<option value="' + esc(l) + '">'; }).join("") + "</datalist>" : "") +
              '<p class="muted">Optional. Add as many as you want — zero is fine. New names are created on save. Removing <code>installed</code> requires an extra confirmation.</p>' +
              (d.hadInstalled ? '<p class="error">This server currently has the <code>installed</code> label. Clearing it will silence reboot / storage / deploy cautions.</p>' : "") +
              '<label>Notes<textarea name="notes" rows="3">' + esc(d.notes) + "</textarea></label>" +
              '<fieldset class="stack" style="border:0;padding:0;margin:0">' +
                '<h2 style="font-size:1rem;margin:0.5rem 0 0">Provisioned OS network (optional)</h2>' +
                '<p class="muted">Used by Deploy OS. Non-empty values win over the Deploy form unless you clear them here.</p>' +
                '<label>Provisioned hostname<input name="provisioned_hostname" value="' + esc(d.provisioned_hostname) + '" placeholder="node-01" spellcheck="false"></label>' +
                '<label>Provisioned IP (CIDR)<input name="provisioned_ip_cidr" value="' + esc(d.provisioned_ip_cidr) + '" placeholder="10.0.0.20/24" spellcheck="false"></label>' +
                '<label>Provisioned gateway<input name="provisioned_gw" value="' + esc(d.provisioned_gw) + '" placeholder="10.0.0.1" spellcheck="false"></label>' +
                '<label>Provisioned DNS (comma-separated)<input name="provisioned_dns" value="' + esc(d.provisioned_dns) + '" placeholder="1.1.1.1, 8.8.8.8" spellcheck="false"></label>' +
                '<label>Provisioned NTP servers (one per line or comma-separated)<textarea name="provisioned_ntp" rows="2" placeholder="10.0.0.10&#10;10.0.0.11" spellcheck="false">' + esc(d.provisioned_ntp) + "</textarea></label>" +
              "</fieldset>" +
              '<div class="actions"><button type="submit">Save</button>' +
                '<a class="btn ghost" href="' + (editing ? ("/servers/" + id) : "/") + '" data-copper-nav>Cancel</a></div>' +
            "</form>" +
            (editing
              ? '<div class="stack panel" style="margin-top:1.25rem">' +
                  "<h2>Resolve iLO MAC from IP</h2>" +
                  '<p class="muted">Uses <code>copper_bmc</code> on the OOB network to ARP the endpoint host (IP → MAC). Edit the endpoint above and Save first if you changed it.</p>' +
                  '<button type="button" id="btn-edit-lookup-mac">Lookup MAC from endpoint IP</button>' +
                "</div>"
              : "") +
          "</section>";

        var form = $("server-edit-form");
        if (form) {
          form.addEventListener("input", function (ev) {
            var t = ev.target;
            if (!t || !t.name) return;
            d[t.name] = t.type === "checkbox" ? t.checked : t.value;
          });
          form.addEventListener("change", function (ev) {
            var t = ev.target;
            if (!t || !t.name) return;
            d[t.name] = t.type === "checkbox" ? t.checked : t.value;
          });
          form.addEventListener("submit", async function (ev) {
            ev.preventDefault();
            Store.clearBanner();
            if (d.hadInstalled && !Installed.hasLabel(d.labels)) {
              if (!Installed.confirmRemoveInstalled([d.origName || d.name || "this server"])) return;
            }
            var payload = {
              name: d.name, chassis_id: d.chassis_id, endpoint: d.endpoint, mac: d.mac,
              username: d.username, password: d.password, insecure: !!d.insecure,
              labels: d.labels, notes: d.notes,
              provisioned_hostname: d.provisioned_hostname,
              provisioned_ip_cidr: d.provisioned_ip_cidr,
              provisioned_gw: d.provisioned_gw,
              provisioned_dns: d.provisioned_dns,
              provisioned_ntp: d.provisioned_ntp,
            };
            showBusy("Saving server…");
            try {
              var res = editing
                ? await api("PUT", "/api/servers/" + encodeURIComponent(id), payload)
                : await api("POST", "/api/servers", payload);
              delete drafts[key];
              var destId = (res.server && res.server.id) || res.id || id;
              delete Store.state.serverDetail.byId[String(destId)];
              Store.setBanner(editing ? "Server updated" : "Server created", "");
              RouterRef.go("/servers/" + destId);
            } catch (err) {
              Store.setBanner("", err.message || String(err));
            } finally {
              hideBusy();
            }
          });
        }
        var btnArp = $("btn-edit-lookup-mac");
        if (btnArp) {
          btnArp.addEventListener("click", async function () {
            Store.clearBanner();
            showBusy("Looking up MAC via agent…");
            try {
              var res = await api("POST", "/api/servers/" + encodeURIComponent(id) + "/actions/lookup-mac");
              if (res.server) d.mac = res.server.mac || "";
              delete Store.state.serverDetail.byId[String(id)];
              Store.setBanner(res.flash || "MAC updated", "");
              RouterRef.go("/servers/" + id);
            } catch (err) {
              Store.setBanner("", err.message || String(err));
            } finally {
              hideBusy();
            }
          });
        }
      }

      render();
      if (editing && !d.loaded) {
        api("GET", "/api/servers/" + encodeURIComponent(id))
          .then(function (data) {
            var s = data.server;
            d.loaded = true;
            d.origName = s.name || "";
            d.name = s.name || "";
            d.chassis_id = s.chassis_id || "";
            d.endpoint = s.endpoint || "";
            d.mac = s.mac || "";
            d.username = s.username || "";
            d.password = "";
            d.insecure = !!s.insecure;
            d.labels = (s.labels || []).join(", ");
            d.hadInstalled = Installed.hasLabel(s.labels);
            d.notes = s.notes || "";
            d.provisioned_hostname = s.provisioned_hostname || "";
            d.provisioned_ip_cidr = s.provisioned_ip_cidr || "";
            d.provisioned_gw = s.provisioned_gw || "";
            d.provisioned_dns = s.provisioned_dns || "";
            d.provisioned_ntp = (s.provisioned_ntp || "").split(",").map(function (x) { return x.trim(); }).filter(Boolean).join("\n");
            d.allLabels = data.all_labels || [];
            if (mounted) render();
          })
          .catch(function (err) {
            if (err && err.status !== 401) Store.setBanner("", err.message || String(err));
          });
      }
      return function () { mounted = false; };
    },
  };

  // --- SERVER DETAIL VIEW ---
  var ServerDetailView = {
    mount: function (container, params) {
      var id = String(params.id);
      var mounted = true;
      var byId = Store.state.serverDetail.byId;
      if (!byId[id]) {
        byId[id] = {
          loaded: false,
          server: null,
          dataIP: "",
          result: "",
          resultKind: "",
          resultFetchedAt: "",
          media: null,
          mediaErr: "",
          mountDraft: { source: "library", file: "", base: "", manual: "", bootOnce: true, reboot: true },
          macDraft: "",
        };
      }
      var st = byId[id];
      BusyBar.setPageServerIdsProvider(function () { return [id]; });

      function loadMedia() {
        api("GET", "/api/media/files")
          .then(function (body) {
            st.media = body.catalog || {};
            st.mediaErr = "";
            if (st.media.base_url && !st.mountDraft.base) st.mountDraft.base = st.media.base_url.replace(/\/+$/, "");
            if (mounted) render();
          })
          .catch(function (err) {
            st.mediaErr = err && err.message ? err.message : String(err);
            if (mounted) render();
          });
      }

      async function fetchDetail() {
        try {
          var data = await api("GET", "/api/servers/" + encodeURIComponent(id));
          st.loaded = true;
          st.server = data.server;
          st.dataIP = data.data_ip || "";
          if (!st.macDraft && st.server) st.macDraft = st.server.mac || "";
          if (!st.result && data.snapshot) {
            st.result = data.snapshot.payload || "";
            st.resultKind = data.snapshot.kind || "inventory";
            st.resultFetchedAt = data.snapshot.fetched_at || "";
          }
          document.title = ((st.server && st.server.name) || ("Server #" + id)) + " · copper control plane";
          if (mounted) render();
          if (st.server && st.server.status !== "declared") loadMedia();
        } catch (err) {
          if (err && err.status !== 401) Store.setBanner("", err.message || String(err));
        }
      }

      async function runSyncAction(kind, label, body) {
        Store.clearBanner();
        showBusy(label);
        try {
          var res = await api("POST", "/api/servers/" + encodeURIComponent(id) + "/actions/sync/" + encodeURIComponent(kind), body || {});
          if (res.server) st.server = res.server;
          st.result = res.result || "";
          st.resultKind = res.kind || kind;
          st.resultFetchedAt = res.fetched_at || "";
          if (res.flash) Store.setBanner(res.flash, "");
          if (res.warning) Store.setBanner("", res.warning);
          if (mounted) {
            render();
            if (kind === "probe") loadMedia();
          }
        } catch (err) {
          Store.setBanner("", err.message || String(err));
        } finally {
          hideBusy();
        }
      }

      function render() {
        if (!mounted) return;
        if (!st.loaded || !st.server) {
          container.innerHTML = '<section><p class="muted">Loading server…</p></section>';
          return;
        }
        var srv = st.server;
        var hasInstalled = Installed.hasLabel(srv.labels);
        var cautionPrefix = hasInstalled ? ("CAUTION: " + srv.name + " is labeled installed (OS provisioned).\n\n") : "";

        var labelsRow = (srv.labels && srv.labels.length)
          ? '<p class="label-chip-row">' + srv.labels.map(function (l) {
              return '<span class="badge badge-label' + (l === "installed" ? " badge-installed" : "") + '">' + esc(l) + "</span>";
            }).join("") + "</p>"
          : "";

        var opsSection = "";
        if (srv.status === "declared") {
          opsSection =
            '<div class="panel stack"><h2>Declared — verify before ops</h2>' +
            (!srv.endpoint
              ? '<p class="muted">No BMC IP yet. Either wait for OOB DHCP to match MAC/chassis, or <a href="/servers/' + id + '/edit" data-copper-nav>Edit</a> and set the Redfish endpoint, then Probe.</p>'
              : '<p class="muted">Endpoint is set. Probe talks to the BMC with the stored username/password. On success this server becomes <strong>bound</strong> and Redfish actions unlock. OOB DHCP sync can also bind automatically when a lease matches.</p>' +
                '<div><button type="button" class="btn" id="btn-detail-probe">Probe BMC (verify credentials)</button></div>') +
            "</div>";
        } else {
          var md = st.mountDraft;
          var cat = st.media;
          var baseURL = (cat && cat.base_url ? cat.base_url.replace(/\/+$/, "") : "");
          var files = (cat && cat.files) || [];
          var libBody = "";
          if (st.mediaErr) {
            libBody = '<p class="error">Could not list agent media files: ' + esc(st.mediaErr) + '</p><p class="muted">Switch to “Enter URL manually”, or check that copper_bmc is up.</p>';
          } else if (!cat) {
            libBody = '<p class="muted">Loading agent media folder…</p>';
          } else if (files.length) {
            libBody =
              '<p class="muted cache-meta">Folder <code>' + esc(cat.folder || "") + "</code>" + (baseURL ? " · base <code>" + esc(baseURL) + "</code>" : "") + "</p>" +
              (cat.note ? '<p class="muted">' + esc(cat.note) + "</p>" : "") +
              '<label>File<select id="media-file-select"><option value="">— select a file —</option>' +
                files.map(function (f) {
                  var full = baseURL ? (baseURL + "/" + String(f.path).replace(/^\/+/, "")) : "";
                  var sz = typeof f.size === "number" ? (" (" + Math.round(f.size / (1024 * 1024)) + " MiB)") : "";
                  return '<option value="' + esc(f.path) + '" data-url="' + esc(full) + '" data-path="' + esc(f.path) + '"' + (md.file === f.path ? " selected" : "") + ">" + esc(f.path + sz) + "</option>";
                }).join("") +
              "</select></label>" +
              (!baseURL ? '<label>OOB media base URL (BMC-reachable)<input id="media-base-url" type="url" value="' + esc(md.base) + '" placeholder="http://192.168.10.20:8080" autocomplete="off"></label>' : "");
          } else {
            libBody = '<p class="muted">No files in agent media folder' + (cat.folder ? " (<code>" + esc(cat.folder) + "</code>)" : "") + ". Add ISOs there, or enter a URL manually.</p>" +
              (cat.note ? '<p class="muted">' + esc(cat.note) + "</p>" : "");
          }

          opsSection =
            '<div class="ops">' +
              '<button type="button" class="btn" id="act-inventory">Inventory</button>' +
              '<button type="button" class="btn" id="act-boot">Boot status</button>' +
              '<button type="button" class="btn" id="act-vmedia">Virtual media</button>' +
              '<button type="button" class="btn" id="act-power-on">Power on</button>' +
              '<button type="button" class="btn danger" id="act-power-off">Power off</button>' +
              '<button type="button" class="btn danger" id="act-reboot">Reboot</button>' +
              '<button type="button" class="btn" id="act-uefi" title="PATCH Bios Attributes → UEFI, then ForceRestart">Convert to UEFI</button>' +
              '<a class="btn" href="/servers/' + id + '/storage" data-copper-nav>Storage / RAID</a>' +
              '<a class="btn" href="/servers/' + id + '/softraid" data-copper-nav>Soft RAID</a>' +
              '<a class="btn" href="/servers/' + id + '/deploy" data-copper-nav>Deploy OS</a>' +
            "</div>" +
            '<form id="mount-form" class="stack panel">' +
              "<h2>Mount ISO + one-time boot (UEFI)</h2>" +
              '<p class="muted">image_url must be reachable by the BMC on the OOB/media plane (copper_bmc media port). Boot override uses <code>BootSourceOverrideMode=UEFI</code> so the live OS has EFI variables for <code>efibootmgr</code>. If the box is pure Legacy, use <strong>Convert to UEFI</strong> first.</p>' +
              '<fieldset class="mount-source"><legend class="sr-only">Image source</legend>' +
                '<label class="check"><input type="radio" name="url_source" value="library"' + (md.source !== "manual" ? " checked" : "") + "> Pick from copper_bmc media folder</label>" +
                '<label class="check"><input type="radio" name="url_source" value="manual"' + (md.source === "manual" ? " checked" : "") + "> Enter URL manually</label>" +
              "</fieldset>" +
              '<div id="mount-library" class="stack"' + (md.source === "manual" ? " hidden" : "") + ">" + libBody + "</div>" +
              '<div id="mount-manual" class="stack"' + (md.source !== "manual" ? " hidden" : "") + '>' +
                '<label>Image URL<input id="image-url-manual" type="url" value="' + esc(md.manual) + '" placeholder="http://&lt;oob-ip&gt;:8080/os.iso" autocomplete="off"></label>' +
              "</div>" +
              '<label class="check"><input type="checkbox" id="mount-boot-once"' + (md.bootOnce ? " checked" : "") + "> Boot once to media</label>" +
              '<label class="check"><input type="checkbox" id="mount-reboot"' + (md.reboot ? " checked" : "") + "> Reboot after mount</label>" +
              '<div><button type="submit">Mount &amp; boot</button></div>' +
            "</form>";
        }

        var resultHTML = st.result
          ? '<div class="row result-head"><div><h2>Result</h2>' +
              (st.resultFetchedAt ? '<p class="muted cache-meta">Cached ' + esc(st.resultFetchedAt) + " · download uses this snapshot (no Redfish call)</p>" : "") +
            "</div>" +
            (st.resultKind === "inventory" ? '<button type="button" class="btn export-json" data-export-url="/servers/' + id + '/export/inventory.json">Download JSON</button>' : "") +
            '</div><pre class="result">' + esc(st.result) + "</pre>"
          : "";

        container.innerHTML =
          '<section data-server-id="' + id + '" data-server-name="' + esc(srv.name) + '">' +
            '<p id="copper-page-busy" class="flash" hidden></p>' +
            '<div class="row"><div><h1>' + esc(srv.name) + '</h1><p class="muted">' +
              (srv.status === "declared" ? '<span class="badge badge-declared">declared</span>' : '<span class="badge badge-bound">bound</span>') +
              (srv.chassis_id ? " · chassis <code>" + esc(srv.chassis_id) + "</code>" : "") +
              " · " + (srv.endpoint ? "BMC <code>" + esc(srv.endpoint) + "</code>" : "<em>no BMC IP yet</em>") +
              " · Data IP " + (st.dataIP ? '<code class="data-ip">' + esc(st.dataIP) + "</code>" : '<span class="muted">—</span>') +
              " · user " + esc(srv.username) +
              (srv.mac ? " · BMC MAC <code>" + esc(srv.mac) + "</code>" : "") +
            "</p>" + labelsRow + '</div><div class="actions"><a href="/servers/' + id + '/edit" data-copper-nav>Edit</a><a href="/" data-copper-nav>Back</a></div></div>' +
            (hasInstalled ? '<p class="error">CAUTION: this server is labeled <code>installed</code> (OS already provisioned). Reboot, power-off, storage layout changes, mount/boot, or Deploy OS can interrupt or destroy a running system.</p>' : "") +
            opsSection +
            '<div class="panel stack"><h2>iLO / BMC MAC &amp; chassis</h2>' +
              '<p class="muted">MAC is used for DHCP allow lists and binding. Chassis ID is the system serial from Inventory (Redfish), or LLDP / CSV / Edit if set earlier.</p>' +
              '<form id="detail-mac-form" class="stack"><label>MAC address<input id="detail-mac-input" value="' + esc(st.macDraft) + '" placeholder="aa:bb:cc:dd:ee:01"></label><div><button type="submit">Save MAC</button></div></form>' +
              '<div class="actions">' +
                (srv.endpoint ? '<button type="button" class="btn" id="act-lookup-mac">Lookup MAC (ARP)</button>' : "") +
                '<button type="button" class="btn" id="act-lookup-chassis">Lookup chassis (LLDP)</button>' +
              "</div>" +
            "</div>" +
            resultHTML +
          "</section>";

        BusyBar.paint();

        if ($("btn-detail-probe")) $("btn-detail-probe").addEventListener("click", function () { runSyncAction("probe", "Probing BMC…"); });
        if ($("act-inventory")) $("act-inventory").addEventListener("click", function () { runSyncAction("inventory", "Fetching inventory…"); });
        if ($("act-boot")) $("act-boot").addEventListener("click", function () { runSyncAction("boot", "Fetching boot status…"); });
        if ($("act-vmedia")) $("act-vmedia").addEventListener("click", function () { runSyncAction("virtual-media", "Fetching virtual media…"); });
        if ($("act-power-on")) $("act-power-on").addEventListener("click", function () {
          if (!window.confirm("Power on " + srv.name + "?")) return;
          runSyncAction("reset", "Sending power on…", { reset_type: "On" });
        });
        if ($("act-power-off")) $("act-power-off").addEventListener("click", function () {
          if (!window.confirm(cautionPrefix + "Power off " + srv.name + " (ForceOff)?")) return;
          runSyncAction("reset", "Sending power off…", { reset_type: "ForceOff" });
        });
        if ($("act-reboot")) $("act-reboot").addEventListener("click", function () {
          if (!window.confirm(cautionPrefix + "Reboot " + srv.name + "?")) return;
          runSyncAction("reset", "Sending reboot…", { reset_type: "ForceRestart" });
        });
        if ($("act-uefi")) $("act-uefi").addEventListener("click", function () {
          if (!window.confirm(cautionPrefix + "Set persistent BIOS boot mode to UEFI on " + srv.name + " and reboot?\n\nSupermicro may reject this without an SFT-DCMS / OOB Redfish license — then set Boot Mode in the BIOS UI.")) return;
          runSyncAction("convert-uefi", "Converting BIOS to UEFI…", { reboot: true });
        });

        var mf = $("mount-form");
        if (mf) {
          mf.querySelectorAll('input[name="url_source"]').forEach(function (r) {
            r.addEventListener("change", function () {
              if (!r.checked) return;
              st.mountDraft.source = r.value;
              var lib = r.value === "library";
              if ($("mount-library")) $("mount-library").hidden = !lib;
              if ($("mount-manual")) $("mount-manual").hidden = lib;
            });
          });
          if ($("media-file-select")) $("media-file-select").addEventListener("change", function (e) { st.mountDraft.file = e.target.value; });
          if ($("media-base-url")) $("media-base-url").addEventListener("input", function (e) { st.mountDraft.base = e.target.value; });
          if ($("image-url-manual")) $("image-url-manual").addEventListener("input", function (e) { st.mountDraft.manual = e.target.value; });
          if ($("mount-boot-once")) $("mount-boot-once").addEventListener("change", function (e) { st.mountDraft.bootOnce = e.target.checked; });
          if ($("mount-reboot")) $("mount-reboot").addEventListener("change", function (e) { st.mountDraft.reboot = e.target.checked; });
          mf.addEventListener("submit", function (ev) {
            ev.preventDefault();
            var url = "";
            if (st.mountDraft.source === "manual") {
              url = (st.mountDraft.manual || "").trim();
            } else {
              var s = $("media-file-select");
              var opt = s && s.options[s.selectedIndex];
              if (opt && opt.value) {
                url = opt.getAttribute("data-url") || "";
                if (!url) {
                  var b = (st.mountDraft.base || "").replace(/\/+$/, "");
                  var p = (opt.getAttribute("data-path") || opt.value).replace(/^\/+/, "");
                  if (b && p) url = b + "/" + p;
                }
              }
            }
            if (!url) {
              window.alert(st.mountDraft.source === "library" ? "Select a media file (and OOB base URL if prompted)." : "Enter an image URL.");
              return;
            }
            if (hasInstalled && !window.confirm(cautionPrefix + "Mount ISO + one-time boot anyway?")) return;
            runSyncAction("mount", "Mounting media…", { image_url: url, boot_once: !!st.mountDraft.bootOnce, reboot: !!st.mountDraft.reboot });
          });
        }

        if ($("detail-mac-input")) $("detail-mac-input").addEventListener("input", function (e) { st.macDraft = e.target.value; });
        if ($("detail-mac-form")) $("detail-mac-form").addEventListener("submit", async function (ev) {
          ev.preventDefault();
          Store.clearBanner();
          try {
            var res = await api("POST", "/api/servers/" + encodeURIComponent(id) + "/mac", { mac: st.macDraft });
            if (res.server) { st.server = res.server; st.macDraft = res.server.mac || ""; }
            Store.setBanner(res.flash || "MAC saved", "");
            render();
          } catch (err) { Store.setBanner("", err.message || String(err)); }
        });
        if ($("act-lookup-mac")) $("act-lookup-mac").addEventListener("click", async function () {
          Store.clearBanner();
          showBusy("Looking up MAC via agent…");
          try {
            var res = await api("POST", "/api/servers/" + encodeURIComponent(id) + "/actions/lookup-mac");
            if (res.server) { st.server = res.server; st.macDraft = res.server.mac || ""; }
            Store.setBanner(res.flash || "MAC updated", "");
            render();
          } catch (err) { Store.setBanner("", err.message || String(err)); }
          finally { hideBusy(); }
        });
        if ($("act-lookup-chassis")) $("act-lookup-chassis").addEventListener("click", async function () {
          Store.clearBanner();
          showBusy("Looking up chassis via LLDP…");
          try {
            var res = await api("POST", "/api/servers/" + encodeURIComponent(id) + "/actions/lookup-chassis");
            if (res.server) { st.server = res.server; st.macDraft = res.server.mac || ""; }
            Store.setBanner(res.flash || "Chassis updated", "");
            render();
          } catch (err) { Store.setBanner("", err.message || String(err)); }
          finally { hideBusy(); }
        });
      }

      render();
      fetchDetail();
      return function () {
        mounted = false;
        BusyBar.setPageServerIdsProvider(null);
      };
    },
  };

  // --- IMPORT DATA VIEW (CSV + NetBox) ---
  var ImportView = {
    mount: function (container) {
      document.title = "Import data · copper control plane";
      var st = Store.state.importData;
      var mounted = true;

      var MAP_ROWS = [
        { field: "chassis_id", key: "chassis_id" },
        { field: "bmc_ip", key: "bmc_ip" },
        { field: "mac_address", key: "mac_address" },
        { field: "provisioned_hostname", key: "provisioned_hostname" },
        { field: "provisioned_ip_cidr", key: "provisioned_ip_cidr" },
        { field: "provisioned_gw", key: "provisioned_gw" },
        { field: "provisioned_dns", key: "provisioned_dns" },
        { field: "provisioned_ntp", key: "provisioned_ntp" },
        { field: "labels", key: "labels" },
      ];

      function srcAt(arr, idx) {
        if (!Array.isArray(arr) || !arr[idx]) return { kind: "empty", key: "" };
        return { kind: arr[idx].kind || "empty", key: arr[idx].key || "" };
      }

      function initDraftFromNetBox(nb) {
        var fm = (nb && nb.field_map) || {};
        var mapObj = {};
        MAP_ROWS.forEach(function (r) {
          mapObj[r.key] = { primary: srcAt(fm[r.key], 0), fallback: srcAt(fm[r.key], 1) };
        });
        return {
          base_url: (nb && nb.base_url) || "",
          token: "",
          has_token: !!(nb && nb.has_token),
          insecure: !!(nb && nb.insecure),
          default_bmc_username: (nb && nb.default_bmc_username) || "",
          default_bmc_password: "",
          has_bmc_password: !!(nb && nb.has_bmc_password),
          filter_site: (nb && nb.filter_site) || "",
          filter_tag: (nb && nb.filter_tag) || "",
          filter_role: (nb && nb.filter_role) || "",
          filter_status: (nb && nb.filter_status) || "active",
          map: mapObj,
        };
      }

      function buildNetBoxPayload(d) {
        var fm = {};
        MAP_ROWS.forEach(function (r) {
          var row = d.map[r.key];
          var arr = [];
          if (row.primary.kind && row.primary.kind !== "empty") arr.push({ kind: row.primary.kind, key: row.primary.key || "" });
          if (row.fallback.kind && row.fallback.kind !== "empty") arr.push({ kind: row.fallback.kind, key: row.fallback.key || "" });
          if (!arr.length) arr.push({ kind: "empty" });
          fm[r.key] = arr;
        });
        return {
          base_url: d.base_url,
          token: d.token,
          insecure: !!d.insecure,
          default_bmc_username: d.default_bmc_username,
          default_bmc_password: d.default_bmc_password,
          filter_site: d.filter_site,
          filter_tag: d.filter_tag,
          filter_role: d.filter_role,
          filter_status: d.filter_status,
          field_map: fm,
        };
      }

      function renderSelect(name, cur) {
        return '<select data-nb-map="' + esc(name) + '">' +
          (st.sources || []).map(function (o) {
            return '<option value="' + esc(o.value) + '"' + (o.value === cur ? " selected" : "") + ">" + esc(o.label) + "</option>";
          }).join("") + "</select>";
      }

      function render() {
        if (!mounted) return;
        if (!st.loaded || !st.draft) {
          container.innerHTML = '<section class="import-page"><h1>Import data</h1><p class="muted">Loading…</p></section>';
          return;
        }
        var d = st.draft;
        var mapRowsHTML = MAP_ROWS.map(function (r) {
          var m = d.map[r.key];
          return (
            "<tr><td><code>" + esc(r.field) + "</code></td>" +
            "<td>" + renderSelect(r.key + ".primary.kind", m.primary.kind) + "</td>" +
            '<td><input data-nb-map="' + esc(r.key + ".primary.key") + '" value="' + esc(m.primary.key) + '" placeholder="cf key" spellcheck="false"></td>' +
            "<td>" + renderSelect(r.key + ".fallback.kind", m.fallback.kind) + "</td>" +
            '<td><input data-nb-map="' + esc(r.key + ".fallback.key") + '" value="' + esc(m.fallback.key) + '" placeholder="cf key" spellcheck="false"></td></tr>'
          );
        }).join("");

        var resHTML = st.lastResult
          ? '<div class="panel"><h2>Result</h2><p>Created: ' + st.lastResult.created + " · Updated: " + st.lastResult.updated +
            " · Row errors: " + ((st.lastResult.row_errs || []).length) + "</p>" +
            ((st.lastResult.row_errs && st.lastResult.row_errs.length)
              ? '<ul class="import-errors">' + st.lastResult.row_errs.map(function (e) { return "<li>Line " + e.line + ": " + esc(e.err) + "</li>"; }).join("") + "</ul>"
              : "") +
            '<p><a href="/" data-copper-nav>Back to servers</a></p></div>'
          : "";

        container.innerHTML =
          '<section class="import-page">' +
            "<h1>Import data</h1>" +
            '<p class="muted">Declared inventory only — rows are not assumed online. Bind later by <strong>Probe</strong> (Redfish with stored BMC credentials once a BMC IP is known) or by OOB DHCP on <code>copper_bmc</code> matching MAC / BMC IP. Until bound, Inventory / Boot / Virtual media / Reboot stay locked.</p>' +
            '<div class="panel stack"><h2>Import from CSV</h2>' +
              '<pre class="result">' + esc(st.csvSample) + "</pre>" +
              '<p class="muted"><code>username</code> and <code>password</code> are required. Each row also needs <strong>at least one</strong> of <code>chassis_id</code>, <code>bmc_ip</code>, or <code>mac_address</code>. Optional Deploy fields: <code>provisioned_hostname</code>, <code>provisioned_ip_cidr</code>, <code>provisioned_gw</code>, <code>provisioned_dns</code>, <code>provisioned_ntp</code> — when set, Deploy OS prefers them over the form.</p>' +
              '<form id="csv-import-form" class="stack"><label>CSV file<input type="file" id="csv-file" accept=".csv,text/csv" required></label><div><button type="submit">Import CSV</button></div></form>' +
            "</div>" +
            '<div class="panel stack"><h2>Import from NetBox</h2>' +
              '<p class="muted">Pull devices via the NetBox REST API, map fields into Copper columns, and apply the same declared-import rules as CSV. NetBox typically has no BMC secrets — set a datacenter-wide default iDRAC/iLO/IPMI username and password below.</p>' +
              '<form id="netbox-import-form" class="stack">' +
                '<h3 class="import-subhead">Connection</h3>' +
                '<div class="import-grid">' +
                  '<label>NetBox URL<input data-nb="base_url" value="' + esc(d.base_url) + '" placeholder="https://netbox.example.com" spellcheck="false" autocomplete="off"></label>' +
                  '<label>API token<input data-nb="token" type="password" value="' + esc(d.token) + '" placeholder="' + (d.has_token ? "•••••••• (leave blank to keep)" : "token") + '" spellcheck="false" autocomplete="off"></label>' +
                "</div>" +
                '<label class="check"><input type="checkbox" data-nb="insecure"' + (d.insecure ? " checked" : "") + "> Skip TLS verify (lab only)</label>" +
                '<h3 class="import-subhead">Default BMC credentials</h3>' +
                '<p class="muted">Applied to every imported device (iDRAC / iLO / IPMI / BMC). Required for NetBox import.</p>' +
                '<div class="import-grid">' +
                  '<label>BMC username<input data-nb="default_bmc_username" value="' + esc(d.default_bmc_username) + '" placeholder="root" spellcheck="false" autocomplete="off"></label>' +
                  '<label>BMC password<input data-nb="default_bmc_password" type="password" value="' + esc(d.default_bmc_password) + '" placeholder="' + (d.has_bmc_password ? "•••••••• (leave blank to keep)" : "password") + '" spellcheck="false" autocomplete="new-password"></label>' +
                "</div>" +
                '<h3 class="import-subhead">Filters (optional)</h3>' +
                '<div class="import-grid">' +
                  '<label>Site slug<input data-nb="filter_site" value="' + esc(d.filter_site) + '" placeholder="dc1" spellcheck="false"></label>' +
                  '<label>Tag slug<input data-nb="filter_tag" value="' + esc(d.filter_tag) + '" placeholder="baremetal" spellcheck="false"></label>' +
                  '<label>Device role slug<input data-nb="filter_role" value="' + esc(d.filter_role) + '" placeholder="server" spellcheck="false"></label>' +
                  '<label>Status<input data-nb="filter_status" value="' + esc(d.filter_status) + '" placeholder="active" spellcheck="false"></label>' +
                "</div>" +
                '<h3 class="import-subhead">Field mapping</h3>' +
                '<p class="muted">Primary source is tried first; fallback only if primary is empty. Choose <strong>Custom field…</strong> and enter the NetBox custom field key (e.g. <code>host_cidr</code>).</p>' +
                '<div class="map-table-wrap"><table class="map-table"><thead><tr><th>Copper field</th><th>Primary source</th><th>Custom field key</th><th>Fallback source</th><th>Fallback key</th></tr></thead><tbody>' + mapRowsHTML + "</tbody></table></div>" +
                '<div class="actions"><button type="button" id="btn-nb-save">Save NetBox settings</button><button type="button" id="btn-nb-import">Import from NetBox</button></div>' +
              "</form>" +
            "</div>" +
            resHTML +
          "</section>";

        var csvForm = $("csv-import-form");
        if (csvForm) {
          csvForm.addEventListener("submit", async function (ev) {
            ev.preventDefault();
            var fi = $("csv-file");
            if (!fi || !fi.files || !fi.files[0]) { Store.setBanner("", "choose a CSV file"); return; }
            Store.clearBanner();
            showBusy("Importing CSV…");
            try {
              var fd = new FormData();
              fd.append("csv", fi.files[0]);
              var res = await api("POST", "/api/import/csv", fd, { returnBodyOnError: true });
              st.lastResult = res.result || null;
              if (res.ok) Store.setBanner(res.flash || "CSV imported", "");
              else Store.setBanner("", res.error || "CSV import failed");
              render();
            } catch (err) {
              if (err.data && err.data.result) st.lastResult = err.data.result;
              Store.setBanner("", err.message || String(err));
              render();
            } finally { hideBusy(); }
          });
        }

        var nbForm = $("netbox-import-form");
        if (nbForm) {
          function syncInput(ev) {
            var t = ev.target;
            if (!t) return;
            var f = t.getAttribute("data-nb");
            if (f) { d[f] = t.type === "checkbox" ? t.checked : t.value; return; }
            var mp = t.getAttribute("data-nb-map");
            if (mp) {
              var parts = mp.split(".");
              if (d.map[parts[0]] && d.map[parts[0]][parts[1]]) d.map[parts[0]][parts[1]][parts[2]] = t.value;
            }
          }
          nbForm.addEventListener("input", syncInput);
          nbForm.addEventListener("change", syncInput);
        }

        if ($("btn-nb-save")) $("btn-nb-save").addEventListener("click", async function () {
          Store.clearBanner();
          showBusy("Saving NetBox settings…");
          try {
            var res = await api("POST", "/api/import/netbox/save", buildNetBoxPayload(d));
            if (res.netbox) { st.netbox = res.netbox; st.draft = initDraftFromNetBox(res.netbox); }
            Store.setBanner(res.flash || "NetBox settings saved.", "");
            render();
          } catch (err) { Store.setBanner("", err.message || String(err)); }
          finally { hideBusy(); }
        });

        if ($("btn-nb-import")) $("btn-nb-import").addEventListener("click", async function () {
          Store.clearBanner();
          showBusy("Importing from NetBox…");
          try {
            var res = await api("POST", "/api/import/netbox", buildNetBoxPayload(d), { returnBodyOnError: true });
            if (res.netbox) { st.netbox = res.netbox; st.draft = initDraftFromNetBox(res.netbox); }
            st.lastResult = res.result || null;
            if (res.ok) Store.setBanner(res.flash || "NetBox imported", "");
            else Store.setBanner("", res.error || "NetBox import failed");
            render();
          } catch (err) {
            if (err.data && err.data.result) st.lastResult = err.data.result;
            Store.setBanner("", err.message || String(err));
            render();
          } finally { hideBusy(); }
        });
      }

      render();
      if (!st.loaded) {
        api("GET", "/api/import")
          .then(function (data) {
            st.loaded = true;
            st.csvSample = data.csv_sample || "";
            st.sources = data.netbox_sources || [];
            st.netbox = data.netbox || {};
            st.draft = initDraftFromNetBox(st.netbox);
            if (mounted) render();
          })
          .catch(function (err) {
            if (err && err.status !== 401) Store.setBanner("", err.message || String(err));
          });
      }
      return function () { mounted = false; };
    },
  };


  // =========================================================================
  // 9. VIEWS — PART B: Storage (HW RAID), SoftRAID, Deploy OS
  // =========================================================================

  function parseTargetIDsFromParams(params) {
    if (params.id) {
      var n = Number(params.id);
      return n > 0 ? [n] : [];
    }
    var raw = (params.query && params.query.get("ids")) || "";
    var out = [];
    raw.split(",").forEach(function (p) {
      var n = Number(String(p).trim());
      if (n > 0) out.push(n);
    });
    return out;
  }

  // --- STORAGE (HW RAID) VIEW ---
  var StorageView = (function () {
    var RAID_RULES = {
      "0": { min: 1, usable: function (n, s) { return n * s; }, label: "RAID 0 (stripe, no redundancy)" },
      "1": { min: 2, max: 2, usable: function (n, s) { return s; }, label: "RAID 1 (mirror)" },
      "10": { min: 4, even: true, usable: function (n, s) { return n * s / 2; }, label: "RAID 1+0" },
      "5": { min: 3, usable: function (n, s) { return (n - 1) * s; }, label: "RAID 5" },
      "6": { min: 4, usable: function (n, s) { return (n - 2) * s; }, label: "RAID 6 (ADG)" },
    };

    function mount(container, params) {
      var st = Store.state.storage;
      var mounted = true;
      var hostPartsAPI = null;
      var reqIds = parseTargetIDsFromParams(params);
      var key = reqIds.join(",");

      if (!reqIds.length) {
        document.title = "Storage · copper control plane";
        container.innerHTML = '<div class="storage-page"><header><h1>Copper storage</h1><span class="ctl">No server selected.</span><div class="conn"><a class="btn sm" href="/" data-copper-nav>← Servers</a></div></header></div>';
        return function () {};
      }

      if (st.key !== key) {
        st.key = key;
        st.ids = reqIds.slice();
        st.meta = [];
        st.slot = null;
        st.cfg = null;
        st.batchCompatible = reqIds.length <= 1;
        st.batchBlockedReason = "";
        st.sel = new Set();
        st.blinking = new Set();
        st.sliceTarget = null;
        st.vdSizes = [""];
        st.raid = "";
        st.ss = "256";
        st.rawCmd = "";
        st.log = [];
        st.flash = "";
        st.error = "";
        st.loading = false;
        st.running = false;
        st.hostParts = defaultHostPartsState();
      }

      BusyBar.setPageServerIdsProvider(function () { return st.ids; });

      function batchMode() { return st.ids.length > 1; }
      function primaryId() { return st.ids[0]; }
      function nameByIdMap() {
        var m = {};
        st.meta.forEach(function (x) { m[x.id] = x.name || String(x.id); });
        return m;
      }
      function nameFor(id) {
        var hit = st.meta.find(function (m) { return String(m.id) === String(id); });
        return (hit && hit.name) || String(id);
      }

      function clearLocalBanner() {
        st.flash = ""; st.error = "";
        if (!mounted) return;
        var f = $("storage-flash"), e = $("storage-error");
        if (f) { f.hidden = true; f.textContent = ""; }
        if (e) { e.hidden = true; e.textContent = ""; }
      }

      function notify(msg, isError) {
        st.flash = isError ? "" : msg;
        st.error = isError ? msg : "";
        if (!mounted) return;
        var f = $("storage-flash"), e = $("storage-error");
        if (f) { f.hidden = !!isError || !msg; f.textContent = isError ? "" : msg; }
        if (e) { e.hidden = !isError || !msg; e.textContent = isError ? msg : ""; }
        var el = isError ? e : f;
        if (el && !el.hidden) el.scrollIntoView({ block: "nearest", behavior: "smooth" });
      }

      function appendCmdLog(txt, cls) {
        var t = new Date().toLocaleTimeString();
        st.log.push({ ts: t, txt: txt, cls: cls || "" });
        if (st.log.length > 400) st.log = st.log.slice(-400);
        if (!mounted) return;
        var el = $("log");
        if (!el) return;
        var line = document.createElement("div");
        if (cls) line.className = cls;
        line.innerHTML = (cls === "cmd" ? '<span class="ts">' + esc(t) + "</span> $ " : "") + esc(txt);
        el.appendChild(line);
        el.scrollTop = el.scrollHeight;
      }

      function paintCmdLog() {
        var el = $("log");
        if (!el) return;
        el.innerHTML = st.log.map(function (item) {
          return '<div' + (item.cls ? ' class="' + esc(item.cls) + '"' : "") + ">" +
            (item.cls === "cmd" ? '<span class="ts">' + esc(item.ts) + "</span> $ " : "") + esc(item.txt) + "</div>";
        }).join("");
        el.scrollTop = el.scrollHeight;
      }

      function drives() { return st.cfg && st.cfg.drives ? st.cfg.drives : []; }
      function arrays() { return st.cfg && st.cfg.arrays ? st.cfg.arrays : []; }
      function ports() { return st.cfg && st.cfg.ports ? st.cfg.ports : []; }
      function drive(addr) { return drives().find(function (d) { return d.addr === addr; }); }
      function isMegaRAID() { return st.cfg && st.cfg.family === "megaraid"; }
      function isSmartArray() { return st.cfg && st.cfg.family === "smartarray"; }

      function driveOnPortBay(portName, bay) {
        var wp = String(portName == null ? "" : portName), wb = Number(bay);
        return drives().find(function (d) {
          return Number(d.bay) === wb && String(d.addr || "").split(":")[0] === wp;
        }) || null;
      }

      function arraysOf(addr) {
        var byMember = arrays().filter(function (a) { return (a.drives || []).indexOf(addr) >= 0; });
        if (byMember.length) return byMember;
        var d = drive(addr);
        if (d && d.dg != null && String(d.dg) !== "") {
          return arrays().filter(function (a) { return a.dg != null && String(a.dg) === String(d.dg); });
        }
        return [];
      }

      function slicedSiblings(a) {
        if (!a) return [];
        var out = [];
        arrays().forEach(function (o) {
          if (o === a) return;
          if (a.ld && o.ld && a.ld.id === o.ld.id) return;
          var sameDG = a.dg != null && String(a.dg) !== "" && o.dg != null && String(o.dg) === String(a.dg);
          var share = false;
          if (!sameDG) {
            var ad = a.drives || [], od = o.drives || [];
            for (var i = 0; i < ad.length; i++) { if (od.indexOf(ad[i]) >= 0) { share = true; break; } }
          }
          if (sameDG || share) out.push(o);
        });
        return out;
      }

      function shortDev(path) {
        path = String(path || "").trim();
        var i = path.lastIndexOf("/");
        return i >= 0 ? path.slice(i + 1) : path;
      }

      function driveRole(d) {
        if (!d) return { cls: "free", label: "?", kind: "other", pickable: false, os: false, arrays: [], title: "" };
        var arrs = arraysOf(d.addr);
        var s = String(d.status || "").trim(), sU = s.toUpperCase();
        if (arrs.length) {
          var names = arrs.map(function (a) { return a.name; }).filter(Boolean).join(", ");
          var dgBit = (d.dg != null && String(d.dg) !== "") ? ("DG " + d.dg + " · ") : "";
          if (arrs.length === 1) {
            return { cls: "arr", label: "Array " + arrs[0].name, kind: "array", pickable: false, os: false, arrays: arrs, sliced: false,
              title: dgBit + "Array " + arrs[0].name + (arrs[0].ld ? (" · LD " + arrs[0].ld.id) : "") };
          }
          var shortNames = arrs.map(function (a) { return a.name; }).join("+");
          return { cls: "arr sliced", label: shortNames.length <= 16 ? shortNames : (arrs.length + " VDs"), kind: "array", pickable: false, os: false, arrays: arrs, sliced: true,
            title: dgBit + "sliced · " + arrs.length + " VDs: " + names };
        }
        if (sU === "JBOD") return { cls: "jbod", label: d.disk ? ("JBOD · " + shortDev(d.disk)) : "JBOD", kind: "jbod", pickable: true, os: true, arrays: [], title: "" };
        if (sU === "UGOOD") return { cls: "ugood", label: "UGood", kind: "ugood", pickable: true, os: false, arrays: [], title: "" };
        if (sU === "UBAD" || /UNSP|SHLD/i.test(s)) return { cls: "bad", label: s || "UBad", kind: "bad", pickable: true, os: false, arrays: [], title: "" };
        if (sU === "GHS" || sU === "DHS") return { cls: "spare", label: "spare", kind: "spare", pickable: false, os: false, arrays: [], title: "" };
        if (/^(ONLN|OFFLN|RBLD|CPYBCK)$/i.test(s)) {
          var dg = d.dg != null && String(d.dg) !== "" ? ("DG " + d.dg) : s;
          return { cls: "arr", label: dg, kind: "member", pickable: false, os: false, arrays: [], title: dg };
        }
        if (/^(SNTZE|ERASE|PREPRMV)$/i.test(s)) return { cls: "busy", label: s, kind: "busy", pickable: false, os: false, arrays: [], title: "" };
        if (d.disk) return { cls: "jbod", label: shortDev(d.disk), kind: "os", pickable: true, os: true, arrays: [], title: "" };
        if (/^OK$/i.test(s) || s === "") return { cls: "free", label: "free", kind: "free", pickable: true, os: false, arrays: [], title: "" };
        return { cls: "free", label: s, kind: "other", pickable: true, os: !!d.disk, arrays: [], title: "" };
      }

      function anySlicedDG() {
        var seen = Object.create(null), sliced = false;
        arrays().forEach(function (a) {
          if (a.dg == null || String(a.dg) === "") return;
          var k = String(a.dg);
          if (seen[k]) sliced = true; else seen[k] = true;
        });
        return sliced || drives().some(function (d) { return arraysOf(d.addr).length > 1; });
      }

      function driveByOSPath(path) {
        path = String(path || "").trim();
        return path ? (drives().find(function (d) { return d.disk && String(d.disk).trim() === path; }) || null) : null;
      }
      function arrayByOSPath(path) {
        path = String(path || "").trim();
        return path ? (arrays().find(function (a) { return a.ld && a.ld.disk && String(a.ld.disk).trim() === path; }) || null) : null;
      }

      function roleSummary() {
        var c = { jbod: 0, ugood: 0, free: 0, array: 0, bad: 0, spare: 0, other: 0 };
        drives().forEach(function (d) {
          var r = driveRole(d);
          if (r.kind === "array" || r.kind === "member") c.array++;
          else if (r.kind === "jbod" || r.kind === "os") c.jbod++;
          else if (r.kind === "ugood") c.ugood++;
          else if (r.kind === "bad") c.bad++;
          else if (r.kind === "spare") c.spare++;
          else if (r.kind === "free") c.free++;
          else c.other++;
        });
        return c;
      }

      function isHBAOnly() {
        if (!st.cfg) return false;
        if (st.cfg.hba_only) return true;
        if (String(st.cfg.mode || "").toUpperCase() === "HBA") return true;
        var m = String(st.cfg.model || "");
        if (/\bHBA\b/i.test(m) && /95\d{2}|94\d{2}|930[05]/i.test(m)) return true;
        if (/\b9500-\d+[ie]\b/i.test(m)) return true;
        return false;
      }

      function layoutFingerprint(c) {
        var ds = (c.drives || []).slice().sort(function (a, b) { return String(a.addr || "").localeCompare(String(b.addr || "")); });
        var dparts = ds.map(function (d) { return [d.addr || "", d.bay || 0, d.size || "", Math.round(d.gb || 0), d.type || ""].join(":"); });
        var as = (c.arrays || []).slice().sort(function (a, b) { return String(a.name || "").localeCompare(String(b.name || "")); });
        var aparts = as.map(function (a) { return (a.name || "") + "/" + (a.ld && a.ld.raid || "") + "/" + (a.drives || []).slice().sort().join(","); });
        return (c.family || "") + "|slot=" + (c.slot || 0) + "|" + dparts.join(";") + "|" + aparts.join(";");
      }

      function sliceGroupId(a) {
        if (!a) return "";
        if (isMegaRAID() && a.dg != null && String(a.dg) !== "") return String(a.dg);
        return String(a.name || "");
      }

      function parseVolumeSizeArg(raw) {
        var s = String(raw || "").trim();
        if (!s || /^(all|max)$/i.test(s)) return { token: "", error: null };
        var m = s.match(/^(\d+(?:\.\d+)?)\s*(TB|GB|MB|T|G|M)?$/i);
        if (!m) return { token: "", error: "Volume size: use a number (MB) or suffix GB/TB, or leave empty for all remaining." };
        var n = parseFloat(m[1]);
        if (!(n > 0)) return { token: "", error: "Volume size must be greater than zero." };
        var u = (m[2] || "MB").toUpperCase();
        var mb = (u === "TB" || u === "T") ? Math.round(n * 1024 * 1024) : (u === "GB" || u === "G") ? Math.round(n * 1024) : Math.round(n);
        if (!(mb > 0)) return { token: "", error: "Volume size too small." };
        return { token: String(mb), error: null };
      }

      function collectVdPlan() {
        var tokens = [], error = null;
        for (var i = 0; i < st.vdSizes.length; i++) {
          var p = parseVolumeSizeArg(st.vdSizes[i]);
          if (p.error) { error = p.error + " (volume #" + (i + 1) + ")"; break; }
          if (!p.token && i !== st.vdSizes.length - 1) {
            error = "Only the last volume may be “all remaining”; give volume #" + (i + 1) + " an explicit size.";
            break;
          }
          tokens.push(p.token);
        }
        if (!error && tokens.length > 1 && tokens.filter(function (t) { return !t; }).length > 1) {
          error = "At most one volume may use all remaining free space.";
        }
        return { tokens: tokens, error: error };
      }

      function createArgsAt(sizeToken, opts) {
        opts = opts || {};
        var a = ["ctrl", "slot=" + st.cfg.slot];
        var slicing = !!st.sliceTarget && st.sel.size === 0;
        var group = opts.group || (slicing ? String(st.sliceTarget.group) : "");
        var raidVal = st.raid || ($("raid") && $("raid").value) || "";
        var ssVal = st.ss != null ? st.ss : (($("ss") && $("ss").value) || "");
        if (group && (slicing || opts.slice)) a.push("array", group, "create", "type=ld", "raid=" + raidVal);
        else a.push("create", "type=ld", "drives=" + (opts.drives || Array.from(st.sel).join(",")), "raid=" + raidVal);
        if (ssVal) a.push("ss=" + ssVal);
        if (sizeToken) a.push("size=" + sizeToken);
        a.push("forced");
        return a;
      }

      function previewDriveCmds(tool, slot, drivesCSV, suffix) {
        var byEnc = {};
        String(drivesCSV || "").split(",").forEach(function (p) {
          var parts = String(p || "").trim().split(":");
          if (parts.length !== 2) return;
          if (!byEnc[parts[0]]) byEnc[parts[0]] = [];
          var s = +parts[1];
          if (byEnc[parts[0]].indexOf(s) < 0) byEnc[parts[0]].push(s);
        });
        var lines = [];
        Object.keys(byEnc).forEach(function (e) {
          var slots = byEnc[e].slice().sort(function (a, b) { return a - b; });
          var i = 0;
          while (i < slots.length) {
            var start = slots[i], end = start;
            while (i + 1 < slots.length && slots[i + 1] === end + 1) { i++; end = slots[i]; }
            var path = end === start ? ("/c" + slot + "/e" + e + "/s" + start) : ("/c" + slot + "/e" + e + "/s" + start + "-" + end);
            lines.push(tool + " " + path + " " + suffix);
            i++;
          }
        });
        return lines.length ? lines : [tool + " /c" + slot + "/e?/s? " + suffix];
      }

      function previewStorcliLines(tool, args) {
        var joined = args.join(" "), slot = 0, allCtrls = /^ctrl all\b/.test(joined);
        args.forEach(function (a) { if (/^slot=/.test(a)) slot = +a.slice(5) || 0; });
        var cSel = allCtrls ? "/c<each>" : ("/c" + slot);
        if (/\bforeign delete\b/.test(joined)) return [tool + " " + cSel + "/fall del"];
        if (/\bexpose free\b/.test(joined)) return [
          allCtrls ? "# planner: iterate every controller → UGood/UBad to JBOD" : "# planner: every UGood/UBad → JBOD (ctrl jbod/autoconfig/personality as needed)",
          tool + " " + cSel + "/e?/s? set jbod",
        ];
        if (/\brevert jbod\b/.test(joined)) return [
          allCtrls ? "# iterate every discovered controller: disable autoconfig + revert all JBOD → UGood + verify" : "# disable autoconfig + revert all JBOD drives → UGood + verify",
          tool + " " + cSel + " set autoconfig=none",
          tool + " " + cSel + "/eall/sall set good force  (or per-drive when VDs exist)",
          tool + " " + cSel + "/eall/sall show",
        ];
        if (/\bset good\b/.test(joined)) {
          var pd = ""; for (var i = 0; i < args.length; i++) if (args[i] === "pd" && args[i + 1]) { pd = args[i + 1]; break; }
          return ["# planner → UGood (foreign clear / set good as needed)"].concat(previewDriveCmds(tool, slot, pd, "set good force"));
        }
        if (/\bset jbod\b/.test(joined)) {
          var pdj = ""; for (var ij = 0; ij < args.length; ij++) if (args[ij] === "pd" && args[ij + 1]) { pdj = args[ij + 1]; break; }
          return ["# planner → JBOD (enable ctrl passthrough + per-drive set jbod)"].concat(previewDriveCmds(tool, slot, pdj, "set jbod"));
        }
        if (/\bcreate type=ld\b/.test(joined)) {
          var dr = "", rd = "", ss = "", sz = "", grp = "";
          for (var ci = 0; ci < args.length; ci++) {
            var a = args[ci];
            if (a.indexOf("drives=") === 0) dr = a.slice(7);
            else if (a.indexOf("raid=") === 0) rd = a.slice(5);
            else if (a.indexOf("ss=") === 0) ss = a.slice(3);
            else if (a.indexOf("size=") === 0) sz = a.slice(5);
            else if (a === "array" && args[ci + 1]) grp = String(args[ci + 1]);
          }
          if (grp && !dr && st.sliceTarget && String(st.sliceTarget.group) === grp) dr = (st.sliceTarget.drives || []).join(",");
          var create = tool + " /c" + slot + " add vd type=raid" + rd + " " + (sz ? ("size=" + sz + "MB") : "size=all") + (dr ? (" drives=" + dr) : "") + (ss ? (" strip=" + ss) : "") + " force";
          return [grp ? ("# slice group " + grp + " (raidstate CreateVolume):") : "# planner → UGood then (raidstate CreateVolume):", create];
        }
        if (joined === "rescan") return [tool + " /c" + slot + " show"];
        if (/\bld \d+ delete forced\b/.test(joined)) {
          var id = ""; for (var k = 0; k < args.length; k++) if (args[k] === "ld" && args[k + 1]) { id = args[k + 1]; break; }
          return [tool + " /c" + slot + "/v" + id + " del force"];
        }
        if (/\bmodify led=/.test(joined)) {
          var act = /led=on/.test(joined) ? "start" : "stop";
          for (var j = 0; j < args.length; j++) {
            if (args[j] === "pd" && args[j + 1]) { var es = String(args[j + 1]).split(":"); return [tool + " /c" + slot + "/e" + es[0] + "/s" + (es[1] || "") + " " + act + " locate"]; }
            if (args[j] === "ld" && args[j + 1]) return [tool + " /c" + slot + "/v" + args[j + 1] + " " + act + " locate"];
          }
        }
        return [tool + " " + args.join(" ")];
      }

      function previewCmd(args) {
        var fam = (st.cfg && st.cfg.family) || "";
        var tool = (st.cfg && st.cfg.tool) || (fam === "megaraid" ? "storcli" : "ssacli");
        return fam === "megaraid" ? previewStorcliLines(tool, args).join("\n") : (tool + " " + args.join(" "));
      }

      function previewCreatePlan(tokens) {
        var lines = [], drs = Array.from(st.sel), slicing = !!st.sliceTarget && !drs.length;
        var gh = slicing ? String(st.sliceTarget.group) : (isMegaRAID() ? "<new-DG>" : "<new-array>");
        tokens.forEach(function (tok, i) {
          var args = (i === 0 && !slicing) ? createArgsAt(tok, { drives: drs.join(",") }) : createArgsAt(tok, { slice: true, group: slicing ? String(st.sliceTarget.group) : gh });
          lines.push("# volume #" + (i + 1) + (tok ? (" · " + tok + " MB") : " · all remaining"));
          lines.push(previewCmd(args));
        });
        return lines.join("\n");
      }

      function findGroupForMembers(memberAddrs) {
        var want = (memberAddrs || []).slice().sort();
        if (!want.length) return "";
        var best = "", bestScore = -1;
        arrays().forEach(function (a) {
          var have = (a.drives || []).slice().sort(), hit = 0;
          want.forEach(function (w) { if (have.indexOf(w) >= 0) hit++; });
          if (hit === want.length && hit >= bestScore) { bestScore = hit; best = sliceGroupId(a); }
        });
        return best;
      }

      async function waitJob(jobId) {
        return Jobs.pollUntilDone(jobId, 300000, function (job) {
          var bit = (job && (job.progress || job.phase || job.status)) || "";
          if (bit) FloatLog.setStatus("job " + (job.status || "?") + " · " + bit, false);
        });
      }

      async function fetchConfig(id) {
        var label = nameFor(id);
        var url = "/api/servers/" + id + "/storage/config" + (st.slot != null ? ("?slot=" + encodeURIComponent(String(st.slot))) : "");
        var j = await api("GET", url);
        if (j.job_id) {
          FloatLog.append("storage", label + " — storage.config job " + j.job_id.slice(0, 8) + "…", "local");
          FloatLog.setStatus("waiting for storage.config · " + label, false);
          var job = await waitJob(j.job_id);
          var res = Jobs.parseResult(job);
          FloatLog.append("storage", label + " — config ok · " + (res.drives || []).length + " drives · " + (res.arrays || []).length + " arrays", "local");
          return res;
        }
        return j;
      }

      async function loadConfig() {
        if (!batchMode()) {
          st.cfg = await fetchConfig(primaryId());
          st.batchCompatible = true;
          return;
        }
        FloatLog.append("storage", "loading configs for " + st.ids.length + " servers…", "local");
        FloatLog.setStatus("loading storage configs…", false);
        var configs = [];
        for (var i = 0; i < st.ids.length; i++) {
          var c = await fetchConfig(st.ids[i]);
          configs.push({ id: st.ids[i], cfg: c, fp: layoutFingerprint(c) });
        }
        var base = configs[0].fp, mismatch = [];
        for (var j = 1; j < configs.length; j++) {
          if (configs[j].fp !== base) mismatch.push(nameFor(configs[j].id));
        }
        st.cfg = configs[0].cfg;
        if (mismatch.length) {
          st.batchCompatible = false;
          st.batchBlockedReason = "HDD/controller layout differs on: " + mismatch.join(", ") + ". Batch RAID needs identical controller family and drive layout. Open servers one at a time, or select a matching set.";
          FloatLog.setStatus("batch blocked · layouts differ", true);
          FloatLog.append("storage", st.batchBlockedReason, "error");
          throw new Error(st.batchBlockedReason);
        }
        st.batchCompatible = true;
        st.batchBlockedReason = "";
        FloatLog.setStatus("batch ready · " + st.ids.length + " identical layouts", false);
        FloatLog.append("storage", "layouts match — batch mode enabled", "local");
      }

      async function runCmdOnServer(id, args) {
        try {
          var j = await api("POST", "/api/servers/" + id + "/storage/exec", { args: args });
          if (j.job_id) {
            var job = await waitJob(j.job_id);
            var res = Jobs.parseResult(job);
            var out = res.output || "";
            if (res.error) return { ok: false, out: out, error: res.error };
            return { ok: !/^Error/m.test(out), out: out, error: /^Error/m.test(out) ? "tool reported Error" : "" };
          }
          var out2 = j.output || "";
          if (j.error) return { ok: false, out: out2, error: j.error };
          return { ok: !/^Error/m.test(out2), out: out2, error: /^Error/m.test(out2) ? "tool reported Error" : "" };
        } catch (e) {
          return { ok: false, out: "", error: String(e && e.message ? e.message : e) };
        }
      }

      async function runCmd(args) {
        if (batchMode() && !st.batchCompatible) {
          notify(st.batchBlockedReason || "Batch mode blocked — layouts differ", true);
          return { ok: false, out: "" };
        }
        appendCmdLog("raid " + args.join(" "), "cmd");
        if (!batchMode()) {
          var lbl = nameFor(primaryId());
          FloatLog.append("storage", lbl + " — " + args.join(" "), "local");
          FloatLog.setStatus("running on " + lbl, false);
          var one = await runCmdOnServer(primaryId(), args);
          if (!one.ok) {
            appendCmdLog(one.error || "failed", "err");
            if (one.out) appendCmdLog(one.out);
            FloatLog.append("storage", lbl + " — failed: " + (one.error || "error"), "error");
            FloatLog.setStatus("failed", true);
            return { ok: false, out: one.out };
          }
          if (one.out.trim()) appendCmdLog(one.out.trim());
          FloatLog.append("storage", lbl + " — ok", "local");
          FloatLog.setStatus("done", false);
          return { ok: true, out: one.out };
        }
        FloatLog.append("storage", "starting on " + st.ids.length + " server(s): " + args.join(" "), "local");
        FloatLog.setStatus("batch running 0/" + st.ids.length, false);
        var okN = 0, failN = 0;
        for (var i = 0; i < st.ids.length; i++) {
          var id = st.ids[i], nm = nameFor(id);
          FloatLog.append("storage", nm + " — started", "local");
          FloatLog.setStatus("batch running " + (i + 1) + "/" + st.ids.length + " · " + nm, false);
          var res = await runCmdOnServer(id, args);
          if (res.out && res.out.trim()) appendCmdLog(nm + ":\n" + res.out.trim());
          if (res.ok) { okN++; FloatLog.append("storage", nm + " — ok", "local"); }
          else { failN++; appendCmdLog(nm + ": " + (res.error || "failed"), "err"); FloatLog.append("storage", nm + " — failed: " + (res.error || "error"), "error"); }
        }
        FloatLog.append("storage", "finished: " + okN + " ok, " + failN + " failed", failN ? "warn" : "local");
        FloatLog.setStatus("batch done · " + okN + " ok · " + failN + " failed", failN > 0);
        return { ok: failN === 0, out: "" };
      }

      async function confirmLayoutChange(title, body, cmd) {
        var ok = await confirmDialog(title, body, cmd);
        if (!ok) return false;
        return Installed.confirmDestructive(Installed.installedNamesFromMeta(st.meta), title);
      }

      async function withRun(label, fn) {
        if (st.running) return;
        if (batchMode() && !st.batchCompatible) { notify(st.batchBlockedReason || "Batch mode blocked — layouts differ", true); return; }
        st.running = true;
        clearLocalBanner();
        FloatLog.show("Storage batch / activity");
        FloatLog.setStatus(label, false);
        try { await fn(); }
        finally { st.running = false; }
      }

      async function reload(opts) {
        opts = opts || {};
        if (!opts.silent) {
          st.cfg = null; st.sel.clear(); st.blinking.clear(); st.sliceTarget = null; st.vdSizes = [""];
          st.loading = true;
          clearLocalBanner();
          FloatLog.show("Storage batch / activity");
          FloatLog.setStatus(opts.busy || "Loading storage config…", false);
          FloatLog.append("storage", opts.busy || "loading storage config…", "local");
          paintAll();
        }
        try {
          await loadConfig();
          st.loading = false;
          paintAll();
          if (hostPartsAPI && hostPartsAPI.refreshAnnotations) hostPartsAPI.refreshAnnotations();
          if (opts.okMsg) notify(opts.okMsg);
          else if (batchMode() && st.batchCompatible) notify("Batch mode: identical controller + HDD layout on " + st.ids.length + " servers");
          if (!opts.silent) {
            var doneMsg = batchMode() ? (st.batchCompatible ? ("batch ready · " + st.ids.length + " identical layouts") : "batch blocked") : "config loaded";
            FloatLog.setStatus(doneMsg, !!(batchMode() && !st.batchCompatible));
            FloatLog.append("storage", doneMsg, batchMode() && !st.batchCompatible ? "error" : "local");
          }
        } catch (e) {
          st.loading = false;
          appendCmdLog(String(e), "err");
          if (!opts.silent) st.cfg = null;
          paintAll();
          var load = $("chassisLoading");
          if (!opts.silent && load) { load.hidden = false; load.textContent = "Controller config failed — " + String(e.message || e); }
          notify(String(e.message || e), true);
          FloatLog.setStatus("failed", true);
          FloatLog.append("storage", "config failed: " + String(e.message || e), "error");
        }
      }

      function highlightArrays(ldIds) {
        var el = $("arrays");
        if (!el) return;
        el.querySelectorAll(".array.hl").forEach(function (n) { n.classList.remove("hl"); });
        var ids = (ldIds || []).filter(function (x) { return x != null && x !== ""; });
        if (!ids.length) { el.scrollIntoView({ behavior: "smooth", block: "nearest" }); return; }
        var first = null;
        ids.forEach(function (ldId) {
          var card = el.querySelector('.array[data-ld="' + ldId + '"]');
          if (!card) return;
          card.classList.add("hl");
          if (!first) first = card;
        });
        if (first) { first.scrollIntoView({ behavior: "smooth", block: "nearest" }); var btn = first.querySelector("[data-del-ld]"); if (btn) btn.focus(); }
      }

      function paintTargets() {
        var el = $("targetsLine");
        if (!el) return;
        var parts = st.meta.map(function (m) {
          return m.name + (m.family ? " (" + m.family + ")" : "") + (m.data_ip ? " @" + m.data_ip : "");
        });
        var mode = batchMode() ? (st.batchCompatible ? " · <b>batch mode</b> (same controller + HDD layout)" : " · <b>batch blocked</b>") : "";
        el.innerHTML = "<b>" + st.ids.length + "</b> target" + (st.ids.length > 1 ? "s" : "") + ": " + esc(parts.join(" · ")) + mode;
        var inst = $("installedCaution");
        if (inst) {
          var names = Installed.installedNamesFromMeta(st.meta);
          inst.hidden = !names.length;
          inst.textContent = names.length ? ('CAUTION: labeled "installed" — ' + names.join(", ") + ". Changing RAID layout or wiping disks can destroy a provisioned OS.") : "";
        }
      }

      function paintBays() {
        var el = $("bays");
        if (!el) return;
        el.innerHTML = "";
        ports().forEach(function (p) {
          var port = document.createElement("div");
          port.className = "port";
          port.dataset.port = "Port " + p.name;
          (p.bays || []).forEach(function (bay) {
            var d = driveOnPortBay(p.name, bay);
            var b = document.createElement("button");
            b.className = "bay"; b.type = "button";
            if (!d) {
              b.classList.add("empty"); b.disabled = true;
              b.innerHTML = '<span class="num">bay ' + bay + '</span><span class="kind">empty</span>';
              port.appendChild(b); return;
            }
            var role = driveRole(d);
            var ledc = role.cls === "bad" ? "bad" : (role.cls === "busy" || /predictive|Pred/i.test(d.status || "")) ? "warn" : "ok";
            if (st.sel.has(d.addr)) b.classList.add("sel");
            if (role.kind === "ugood") b.classList.add("held");
            if (role.os) b.classList.add("osvis");
            var kindBits = [d.type || ""];
            if (role.sliced) kindBits.push((role.arrays || []).length + " VDs");
            if (d.disk) kindBits.push(d.disk);
            else if (role.kind === "ugood") kindBits.push("not in lsblk");
            if (role.title) b.title = role.title;
            b.innerHTML =
              '<span class="led ' + ledc + (st.blinking.has(d.addr) ? " blink" : "") + '"></span>' +
              '<span class="num">bay ' + bay + ' <span class="mono">' + esc(d.addr) + "</span></span>" +
              '<span class="cap">' + esc(d.size) + "</span>" +
              '<span class="kind">' + esc(kindBits.filter(Boolean).join(" · ")) + "</span>" +
              '<span class="tag ' + role.cls + '">' + esc(role.label) + "</span>";
            b.addEventListener("click", function () {
              if (!role.pickable) {
                if (role.kind === "array" || role.kind === "member") {
                  var arrs = role.arrays && role.arrays.length ? role.arrays : arraysOf(d.addr);
                  if (arrs.length) {
                    highlightArrays(arrs.map(function (a) { return a.ld && a.ld.id; }));
                    if (arrs.length > 1) {
                      var bits = arrs.map(function (a) { return "Array " + a.name + (a.ld ? (" LD " + a.ld.id + (a.ld.disk ? " → " + a.ld.disk : "")) : ""); });
                      notify("Bay " + bay + " is sliced (" + ((d.dg != null && String(d.dg) !== "") ? ("DG " + d.dg) : "same DG") + "): " + bits.join(" · ") + ". Delete each VD below to free the drive, or Slice to add another.", true);
                    } else {
                      notify("Bay " + bay + " is in Array " + arrs[0].name + (arrs[0].ld ? (" (LD " + arrs[0].ld.id + ")") : "") + ". Use Delete to free it, or Slice to carve another LD from free space.", true);
                    }
                  } else {
                    notify("Bay " + bay + " is in a virtual drive (" + role.label + "). Use Delete or Slice on the matching array below.", true);
                  }
                } else if (role.kind === "spare") notify("Bay " + bay + " is a hot spare.", true);
                else notify("Bay " + bay + " is " + role.label + " and cannot be selected.", true);
                return;
              }
              clearLocalBanner();
              if (st.sel.has(d.addr)) st.sel.delete(d.addr); else st.sel.add(d.addr);
              if (st.sel.size) st.sliceTarget = null;
              paintAll();
            });
            port.appendChild(b);
          });
          el.appendChild(port);
        });
        var n = st.sel.size, c = roleSummary(), parts = [];
        if (n) parts.push(n + " selected");
        else {
          if (c.jbod) parts.push(c.jbod + " JBOD/OS");
          if (c.ugood) parts.push(c.ugood + " UGood");
          if (c.free) parts.push(c.free + " free");
          if (c.bad) parts.push(c.bad + " bad");
          if (c.spare) parts.push(c.spare + " spare");
          parts.push(c.array + " in arrays");
        }
        if ($("selCount")) $("selCount").textContent = parts.join(", ");
        var leg = $("bayLegend");
        if (leg) {
          leg.hidden = !(c.ugood || c.jbod || isMegaRAID());
          var sl = leg.querySelector(".l-sliced");
          if (sl) sl.hidden = !anySlicedDG();
        }
      }

      function paintArrays() {
        var el = $("arrays");
        if (!el) return;
        if (!arrays().length) {
          var c = roleSummary(), msg = "No arrays yet.";
          if (c.array) msg = "Controller reports " + c.array + " drive(s) in a virtual drive, but the VD list did not load. Reload config; if this persists, check storcli /cN/vall show on the host.";
          else if (c.ugood && c.jbod) msg += " " + c.jbod + " OS-visible (JBOD), " + c.ugood + " UGood (held by controller — use Expose as JBOD to see them in lsblk, or Create for RAID).";
          else if (c.ugood) msg += " " + c.ugood + " drive(s) are UGood: free to the controller but invisible to Linux until exposed as JBOD or put in a VD.";
          else if (c.jbod) msg += " " + c.jbod + " drive(s) are OS-visible. Select bays to build a RAID volume, or leave them for Ceph/ZFS.";
          else msg += " Select bays above to build one.";
          el.innerHTML = '<div class="empty">' + esc(msg) + "</div>";
          return;
        }
        el.innerHTML = arrays().map(function (a) {
          var chips = (a.drives || []).map(function (x) {
            var d = drive(x);
            return '<span class="chip">' + esc((d && d.bay != null ? ("bay " + d.bay + " · ") : "") + x) + "</span>";
          }).join("") || '<span class="sub">members unknown</span>';
          var sibs = slicedSiblings(a), sliceNote = "";
          if (sibs.length) {
            var dgLabel = (a.dg != null && String(a.dg) !== "") ? ("DG " + a.dg) : "shared drives";
            var also = sibs.map(function (s) { return "Array " + s.name + (s.ld ? (" (LD " + s.ld.id + (s.ld.disk ? " · " + s.ld.disk : "") + ")") : ""); }).join(", ");
            sliceNote = '<div class="slice-note" title="MegaRAID sliced virtual drives on one drive group">Sliced ' + esc(dgLabel) + " · also " + esc(also) + "</div>";
          }
          var sliceHl = st.sliceTarget && String(st.sliceTarget.ldId) === String(a.ld.id) ? " hl" : "";
          var volKind = isMegaRAID() ? "virtual drive" : "logical drive";
          return '<div class="array' + sliceHl + '" data-ld="' + a.ld.id + '"><div class="row"><span class="name">Array ' + esc(a.name) + "</span>" +
            '<span class="meta">' + volKind + " " + a.ld.id + (a.dg != null && String(a.dg) !== "" ? (", DG " + esc(String(a.dg))) : "") +
            ", RAID " + esc(a.ld.raid) + ", " + esc(a.ld.size) + ", " + esc(a.ld.status) +
            (a.ld.disk ? ", <code>" + esc(a.ld.disk) + "</code>" : '<span class="muted"> · no /dev yet</span>') + "</span>" +
            '<span class="acts"><button class="btn sm" type="button" data-slice-ld="' + a.ld.id + '">Slice</button>' +
            '<button class="btn sm" type="button" data-blink-ld="' + a.ld.id + '">Blink</button>' +
            '<button class="btn sm danger" type="button" data-del-ld="' + a.ld.id + '">Delete</button></span></div>' +
            '<div class="drivelist">' + chips + "</div>" + sliceNote + "</div>";
        }).join("");
        el.querySelectorAll("[data-del-ld]").forEach(function (b) { b.addEventListener("click", function () { deleteLd(+b.dataset.delLd); }); });
        el.querySelectorAll("[data-blink-ld]").forEach(function (b) { b.addEventListener("click", function () { blinkLd(+b.dataset.blinkLd); }); });
        el.querySelectorAll("[data-slice-ld]").forEach(function (b) { b.addEventListener("click", function () { beginSlice(+b.dataset.sliceLd); }); });
      }

      function beginSlice(ldId) {
        var a = arrays().find(function (x) { return x.ld.id === ldId; });
        if (!a) { notify("Array not found", true); return; }
        var group = sliceGroupId(a);
        if (!group) { notify("Cannot slice: array has no group id", true); return; }
        st.sel.clear();
        st.sliceTarget = { group: group, name: a.name, raid: String(a.ld.raid || ""), drives: (a.drives || []).slice(), ldId: a.ld.id };
        clearLocalBanner();
        paintAll();
        var form = $("createForm");
        if (form) form.scrollIntoView({ behavior: "smooth", block: "nearest" });
        notify("Slicing Array " + a.name + " — set size (optional) and Create logical drive");
      }

      function renderVdPlan(force) {
        var el = $("vdPlan");
        if (!el) return;
        if (!st.vdSizes.length) st.vdSizes = [""];
        if (!force && el.querySelectorAll(".vd-row").length === st.vdSizes.length && el.dataset.bound === "1") {
          el.querySelectorAll("input[data-vd-i]").forEach(function (inp) {
            var i = +inp.getAttribute("data-vd-i");
            inp.placeholder = i === st.vdSizes.length - 1 ? "all remaining" : "e.g. 100GB";
            if (document.activeElement !== inp && inp.value !== st.vdSizes[i]) inp.value = st.vdSizes[i];
          });
          return;
        }
        el.innerHTML = st.vdSizes.map(function (sz, i) {
          var ph = i === st.vdSizes.length - 1 ? "all remaining" : "e.g. 100GB";
          var rm = st.vdSizes.length > 1 ? '<button type="button" class="btn sm" data-vd-rm="' + i + '">Remove</button>' : "";
          return '<div class="vd-row"><span class="vd-idx">#' + (i + 1) + '</span><input type="text" inputmode="numeric" data-vd-i="' + i + '" value="' + esc(sz) + '" placeholder="' + ph + '" autocomplete="off" spellcheck="false">' + rm + "</div>";
        }).join("");
        el.dataset.bound = "1";
        el.querySelectorAll("input[data-vd-i]").forEach(function (inp) {
          inp.addEventListener("input", function () { st.vdSizes[+inp.getAttribute("data-vd-i")] = inp.value; paintActions(); });
        });
        el.querySelectorAll("[data-vd-rm]").forEach(function (b) {
          b.addEventListener("click", function () {
            st.vdSizes.splice(+b.getAttribute("data-vd-rm"), 1);
            if (!st.vdSizes.length) st.vdSizes = [""];
            el.dataset.bound = "0";
            renderVdPlan(true); paintActions();
          });
        });
      }

      function paintActions() {
        if (!mounted || !st.cfg) return;
        var list = Array.from(st.sel), n = list.length;
        var slicing = !!st.sliceTarget && n === 0;
        var driveCount = slicing ? (st.sliceTarget.drives || []).length : n;
        var raidSel = $("raid");
        var prev = st.raid || (raidSel && raidSel.value) || "";
        raidSel.innerHTML = "";
        var lockRaid = slicing && isMegaRAID() ? String(st.sliceTarget.raid || "") : "";
        Object.keys(RAID_RULES).forEach(function (k) {
          var r = RAID_RULES[k];
          var ok = driveCount >= r.min && (!r.max || driveCount <= r.max) && (!r.even || driveCount % 2 === 0);
          if (lockRaid && k !== lockRaid) ok = false;
          var o = document.createElement("option");
          o.value = k;
          o.textContent = r.label + (ok ? "" : ("  (needs " + r.min + (r.max ? "" : "+") + (r.even ? ", even" : "") + ")"));
          o.disabled = !ok;
          raidSel.appendChild(o);
        });
        var prefer = lockRaid || prev;
        var firstOk = Array.prototype.find.call(raidSel.options, function (o) { return !o.disabled; });
        raidSel.value = Array.prototype.some.call(raidSel.options, function (o) { return o.value === prefer && !o.disabled; }) ? prefer : (firstOk ? firstOk.value : "");
        st.raid = raidSel.value;
        raidSel.disabled = !!(lockRaid && raidSel.value === lockRaid);
        if ($("ss")) $("ss").value = st.ss;

        var hint = $("createHint"); hint.className = "hint";
        var mega = isMegaRAID();
        var multiCtrl = !!(st.cfg && st.cfg.controllers && st.cfg.controllers.length > 1);
        var cSum = roleSummary();
        if ($("megaPrepRow")) $("megaPrepRow").hidden = !mega;
        if ($("setGoodBtn")) $("setGoodBtn").disabled = !n || (batchMode() && !st.batchCompatible);
        if ($("setJbodBtn")) $("setJbodBtn").disabled = !n || (batchMode() && !st.batchCompatible);
        if ($("exposeFreeBtn")) $("exposeFreeBtn").disabled = batchMode() && !st.batchCompatible;
        if ($("revertJbodBtn")) $("revertJbodBtn").disabled = (batchMode() && !st.batchCompatible) || (!cSum.jbod && !multiCtrl);
        if ($("revertAllCtrlJbodBtn")) {
          $("revertAllCtrlJbodBtn").hidden = !multiCtrl;
          $("revertAllCtrlJbodBtn").disabled = batchMode() && !st.batchCompatible;
        }
        if ($("exposeAllCtrlFreeBtn")) {
          $("exposeAllCtrlFreeBtn").hidden = !multiCtrl;
          $("exposeAllCtrlFreeBtn").disabled = batchMode() && !st.batchCompatible;
        }
        if ($("foreignDelBtn")) $("foreignDelBtn").disabled = batchMode() && !st.batchCompatible;
        $("blinkBtn").disabled = !n;

        if (!n && !slicing) {
          $("selbox").innerHTML = '<span class="sub">Nothing selected. Click bays in the chassis, or Slice on an array.</span>';
          $("createBtn").disabled = true; $("cmdprev").textContent = "";
          hint.textContent = mega ? "MegaRAID: select bays, Slice an array for another VD, or clear foreign config without a selection." : "Select bays to create, or Slice an array for another logical drive.";
          return;
        }
        if (slicing) {
          $("selbox").innerHTML = '<span class="n">Slice Array ' + esc(st.sliceTarget.name) + '</span> <span class="mono">group ' + esc(st.sliceTarget.group) + '</span><br><span class="sub">Reuse drives ' + esc((st.sliceTarget.drives || []).join(", ") || "members unknown") + (mega ? " · RAID level locked to group" : " · RAID level may differ per LD") + "</span>";
        } else {
          var sizes = Array.from(new Set(list.map(function (a) { return drive(a).size; })));
          var types = Array.from(new Set(list.map(function (a) { return drive(a).type; })));
          var roles = Array.from(new Set(list.map(function (a) { return driveRole(drive(a)).label; })));
          $("selbox").innerHTML = '<span class="n">' + n + " drive" + (n > 1 ? "s" : "") + '</span> <span class="mono">' + esc(list.join(", ")) + '</span><br><span class="sub">' + esc(roles.join(" · ")) + " · " + esc(types.join(" + ")) + ", " + esc(sizes.join(" + ")) + "</span>";
        }
        renderVdPlan();
        var raid = raidSel.value;
        if (!raid) { $("createBtn").disabled = true; $("cmdprev").textContent = ""; hint.textContent = "No RAID level fits this many drives."; return; }
        var plan = collectVdPlan();
        if (plan.error) { $("createBtn").disabled = true; $("cmdprev").textContent = ""; hint.classList.add("warn"); hint.textContent = plan.error; return; }
        $("createBtn").disabled = false;
        $("cmdprev").textContent = previewCreatePlan(plan.tokens) + (batchMode() && st.batchCompatible ? ("  ×" + st.ids.length) : "");
        var msg = "", nVol = plan.tokens.length;
        if (slicing) {
          msg = "Carves " + nVol + " logical drive" + (nVol > 1 ? "s" : "") + " from Array " + st.sliceTarget.name + " free space." + (mega ? " MegaRAID: same RAID level as the drive group." : " Smart Array: RAID level from the selector applies to each new LD.");
        } else {
          var r = RAID_RULES[raid], minGb = Math.min.apply(null, list.map(function (a) { return drive(a).gb; })), u = r.usable(n, minGb);
          msg = "Usable capacity about " + (u >= 1000 ? ((u / 1000).toFixed(1) + " TB") : (u + " GB")) + ".";
          if (nVol > 1) msg += " Will create " + nVol + " volumes on one group (first from drives, then slice free space).";
          else if (plan.tokens[0]) msg += " First volume " + plan.tokens[0] + " MB; remainder stays free for Slice / Add volume.";
          if (mega) msg += " Create plans via storcli JSON: clears foreign if DG=F, recovers UBad/JBOD to UGood, rejects attribute mismatches. Mode " + (st.cfg.mode || "?") + ".";
          var sizes2 = Array.from(new Set(list.map(function (a) { return drive(a).size; })));
          var types2 = Array.from(new Set(list.map(function (a) { return drive(a).type; })));
          if (sizes2.length > 1 || types2.length > 1) { hint.classList.add("warn"); msg += " Mixed sizes or media types."; }
        }
        if (isHBAOnly()) {
          hint.classList.add("warn");
          msg += " WARNING: this adapter is an HBA (e.g. 9500) — not a RAID controller. Create will still be sent to storcli, but hardware RAID cannot succeed. Prefer Soft RAID on JBOD disks.";
        }
        if (batchMode() && st.batchCompatible) msg += " Batch: same command on " + st.ids.length + " servers.";
        if (batchMode() && !st.batchCompatible) {
          hint.classList.add("warn"); $("createBtn").disabled = true; $("blinkBtn").disabled = true;
          ["setGoodBtn", "setJbodBtn", "exposeFreeBtn", "revertJbodBtn", "revertAllCtrlJbodBtn", "exposeAllCtrlFreeBtn", "foreignDelBtn"].forEach(function (bid) { if ($(bid)) $(bid).disabled = true; });
          msg = st.batchBlockedReason || "Batch blocked.";
        }
        hint.textContent = msg;
      }

      function paintAll() {
        if (!mounted) return;
        paintTargets();
        var ch = $("chassis"), grid = $("storageGrid"), load = $("chassisLoading"), nag = $("hbaOnlyNag");
        if (!st.cfg) {
          if (ch) ch.hidden = true;
          if (grid) grid.hidden = true;
          if (load) { load.hidden = false; load.textContent = st.loading ? "Loading live controller config over SSH…" : "Controller config not loaded."; }
          if (nag) { nag.hidden = true; nag.innerHTML = ""; }
          return;
        }
        if (ch) ch.hidden = false;
        if (grid) grid.hidden = false;
        if (load) load.hidden = true;
        var hba = isHBAOnly();
        $("ctlLine").innerHTML = "<b>" + esc(st.cfg.model || "?") + "</b> · " + esc(st.cfg.family || "?") +
          (hba ? ' · <b style="color:#9a7b12">HBA (no hardware RAID)</b>' : "") +
          " · slot " + st.cfg.slot + ", sn " + esc(st.cfg.serial || "—") + ", " + esc(st.cfg.status || "");
        var tabsEl = $("ctrlTabs");
        if (tabsEl) {
          var ctrls = (st.cfg && st.cfg.controllers) || [];
          if (ctrls.length > 1) {
            tabsEl.hidden = false;
            tabsEl.innerHTML = '<span class="ctrl-tabs-label">Controllers:</span>' + ctrls.map(function (c) {
              var on = Number(c.slot) === Number(st.cfg.slot);
              return '<button type="button" class="ctrl-tab' + (on ? " on" : "") + '" data-ctrl-slot="' + esc(String(c.slot)) + '">Slot ' + esc(String(c.slot)) + (c.model ? (" · " + esc(c.model)) : "") + "</button>";
            }).join("");
            tabsEl.querySelectorAll("[data-ctrl-slot]").forEach(function (btn) {
              btn.addEventListener("click", function () {
                var nextSlot = Number(btn.getAttribute("data-ctrl-slot"));
                if (st.running || nextSlot === Number(st.cfg.slot)) return;
                st.slot = nextSlot;
                reload({ busy: "Loading controller slot " + nextSlot + "…" });
              });
            });
          } else {
            tabsEl.hidden = true;
            tabsEl.innerHTML = "";
          }
        }
        $("modeLine").textContent = "Controller mode: " + (st.cfg.mode || "—") + (hba ? " · HBA-only adapter" : "");
        if (nag) {
          if (hba) {
            nag.hidden = false;
            nag.innerHTML = "<b>" + esc(st.cfg.model || "this adapter") + " is an HBA, not a RAID controller.</b> Hardware RAID Create / Mark UGood / VD ops have <b>no chance of succeeding</b> on this card (JBOD/passthrough only). Copper will still run the storcli commands you ask for so you can see the vendor error. Use Soft RAID (mdadm/ZFS/Ceph) on the OS-visible disks, or install a MegaRAID 9560-class controller for hardware RAID.";
          } else { nag.hidden = true; nag.innerHTML = ""; }
        }
        paintBays();
        paintArrays();
        paintActions();
      }

      async function createLd() {
        var plan = collectVdPlan();
        if (plan.error) { notify(plan.error, true); return; }
        var tokens = plan.tokens, slicing = !!st.sliceTarget && st.sel.size === 0, drs = Array.from(st.sel);
        var body = slicing
          ? ("Carves " + tokens.length + " RAID " + st.raid + " logical drive(s) from Array " + st.sliceTarget.name + " (group " + st.sliceTarget.group + ") on " + st.ids.length + " server(s). Existing volumes on that group are kept.")
          : ("Builds RAID " + st.raid + " from " + drs.length + " drive(s) on " + st.ids.length + " server(s), as " + tokens.length + " volume(s). Data on those disks is lost." +
            (isMegaRAID() ? " MegaRAID planner: clear foreign when needed, bring members to UGood, abort on in-use or mismatched Intf/Med/SeSz." : ""));
        body += " Sizes: " + tokens.map(function (t, i) { return "#" + (i + 1) + "=" + (t ? t + "MB" : "rest"); }).join(", ") + ".";
        if (isHBAOnly()) body += "\n\nHBA NOTICE: " + ((st.cfg && st.cfg.model) || "This adapter") + " is an HBA, not a RAID controller. Hardware RAID Create cannot succeed. Prefer Soft RAID.";
        var ok = await confirmLayoutChange(tokens.length > 1 ? ("Create " + tokens.length + " logical drives?") : "Create logical drive?", body, previewCreatePlan(tokens));
        if (!ok) return;
        await withRun("creating logical drive" + (tokens.length > 1 ? "s" : "") + "…", async function () {
          var group = slicing ? String(st.sliceTarget.group) : "";
          for (var i = 0; i < tokens.length; i++) {
            var args;
            if (i === 0 && !slicing) args = createArgsAt(tokens[i], { drives: drs.join(",") });
            else {
              if (!group) {
                await loadConfig();
                group = findGroupForMembers(drs);
                if (!group) { notify("Created first volume but could not find the drive group to slice — use Slice on the new array", true); await reload({ silent: true }); return; }
              }
              args = createArgsAt(tokens[i], { slice: true, group: group });
            }
            FloatLog.setStatus("creating volume #" + (i + 1) + "/" + tokens.length, false);
            FloatLog.append("storage", "volume #" + (i + 1) + "/" + tokens.length + (tokens[i] ? (" · " + tokens[i] + " MB") : " · all remaining"), "local");
            var r = await runCmd(args);
            if (!r.ok) { notify("Create failed at volume #" + (i + 1) + " — see batch log / command log", true); await reload({ silent: true }); return; }
            if (i === 0 && !slicing && tokens.length > 1) {
              await loadConfig();
              group = findGroupForMembers(drs);
              if (!group) { notify("Created first volume but could not find the drive group for the remaining sizes — use Slice", true); await reload({ silent: true }); return; }
            }
          }
          st.sel.clear(); st.sliceTarget = null; st.vdSizes = [""];
          await reload({ silent: true, okMsg: batchMode() ? (tokens.length + " volume(s) created on " + st.ids.length + " servers") : (tokens.length > 1 ? (tokens.length + " volumes created") : "Logical drive created") });
        });
      }

      async function deleteLd(id) {
        var a = arrays().find(function (x) { return x.ld.id === id; });
        if (!a) { notify("Logical drive not found", true); return; }
        var args = ["ctrl", "slot=" + st.cfg.slot, "ld", String(id), "delete", "forced"];
        if (!(await confirmLayoutChange("Delete logical drive " + id + "?", "Array " + a.name + " (" + (a.drives || []).join(", ") + ") destroyed on " + st.ids.length + " server(s).", previewCmd(args)))) return;
        await withRun("deleting logical drive…", async function () {
          var r = await runCmd(args);
          if (r.ok) await reload({ silent: true, okMsg: batchMode() ? ("Logical drive deleted on " + st.ids.length + " servers") : "Logical drive deleted" });
          else notify("Delete failed — see batch log / command log", true);
        });
      }

      async function blinkSel() {
        await withRun("blinking drive LEDs…", async function () {
          var on = !Array.from(st.sel).every(function (a) { return st.blinking.has(a); });
          for (var a of st.sel) { await runCmd(["ctrl", "slot=" + st.cfg.slot, "pd", a, "modify", "led=" + (on ? "on" : "off")]); if (on) st.blinking.add(a); else st.blinking.delete(a); }
          paintBays();
        });
      }

      async function blinkLd(id) {
        var a = arrays().find(function (x) { return x.ld.id === id; });
        if (!a) return;
        var members = a.drives || [], on = !members.every(function (x) { return st.blinking.has(x); });
        await withRun("blinking array LEDs…", async function () {
          await runCmd(["ctrl", "slot=" + st.cfg.slot, "ld", String(id), "modify", "led=" + (on ? "on" : "off")]);
          members.forEach(function (x) { if (on) st.blinking.add(x); else st.blinking.delete(x); });
          paintBays();
        });
      }

      container.innerHTML =
        '<div class="storage-page" id="storage-page">' +
          '<header><h1>Copper storage</h1><span class="ctl" id="ctlLine">Loading controller…</span><div class="conn"><a class="btn sm" href="/" data-copper-nav>← Servers</a><span class="pill live">live OS via SSH</span></div></header>' +
          '<p class="targets" id="targetsLine"></p>' +
          '<div class="ctrl-tabs" id="ctrlTabs" hidden></div>' +
          '<p class="error storage-banner" id="installedCaution" hidden></p>' +
          '<p class="hba-nag" id="hbaOnlyNag" hidden role="status"></p>' +
          '<p id="copper-page-busy" class="flash storage-banner" hidden></p>' +
          '<p class="flash storage-banner" id="storage-flash"' + (st.flash ? "" : " hidden") + ">" + esc(st.flash) + "</p>" +
          '<p class="error storage-banner" id="storage-error"' + (st.error ? "" : " hidden") + ">" + esc(st.error) + "</p>" +
          '<div class="chassis" id="chassis" aria-label="Drive bays" hidden>' +
            '<div class="caption"><span>Front bays. Click to select, shift-click to add. <b id="modeLine"></b></span><span id="selCount"></span></div>' +
            '<div class="bays" id="bays"></div>' +
            '<div class="bay-legend" id="bayLegend" hidden><span class="l-jbod"><i></i>JBOD / OS-visible</span><span class="l-ugood"><i></i>UGood (controller-held, not in lsblk)</span><span class="l-arr"><i></i>In array</span><span class="l-sliced"><i></i>Sliced DG (multiple VDs on same drives)</span><span class="l-bad"><i></i>Bad / foreign</span></div>' +
          "</div>" +
          '<p class="sub" id="chassisLoading">Loading live controller config over SSH…</p>' +
          '<div class="grid" id="storageGrid" hidden>' +
            '<section class="panel"><h2>Arrays and logical drives</h2><div id="arrays"></div></section>' +
            '<section class="panel actions"><h2>Do something with the selection</h2><div class="selbox" id="selbox"></div>' +
              '<div id="createForm">' +
                '<div class="field"><label for="raid">RAID level</label><select id="raid"></select></div>' +
                '<div class="field"><label for="ss">Strip size</label><select id="ss"><option value="">controller default</option><option>64</option><option>128</option><option selected>256</option><option>512</option><option>1024</option></select></div>' +
                '<div class="field" id="vdPlanField"><div class="vd-plan-label">Virtual drives / logical drives — sizes on this group</div><div id="vdPlan" class="vd-plan"></div><div class="btnrow" style="margin-top:4px"><button type="button" class="btn sm" id="vdAddBtn">Add volume</button></div><p class="hint" style="margin-top:4px">Example on one disk: <span class="mono">100GB</span> then <span class="mono">all remaining</span> → two VDs/LDs. Empty last row = rest of free space.</p></div>' +
                '<div class="cmdprev" id="cmdprev"></div>' +
                '<div class="btnrow"><button class="btn primary" id="createBtn" type="button">Create logical drive</button><button class="btn" id="blinkBtn" type="button">Blink LEDs</button><button class="btn" id="clearBtn" type="button">Clear selection</button></div>' +
                '<div class="btnrow" id="megaPrepRow" hidden style="margin-top:10px">' +
                  '<button class="btn" id="foreignDelBtn" type="button">Clear foreign config</button>' +
                  '<button class="btn" id="setGoodBtn" type="button">Mark selected UGood</button>' +
                  '<button class="btn" id="revertJbodBtn" type="button">Revert all JBOD → UGood</button>' +
                  '<button class="btn" id="setJbodBtn" type="button">Expose selected as JBOD</button>' +
                  '<button class="btn" id="exposeFreeBtn" type="button">Expose all free as JBOD</button>' +
                  '<button class="btn" id="revertAllCtrlJbodBtn" type="button" hidden>Revert JBOD (all controllers)</button>' +
                  '<button class="btn" id="exposeAllCtrlFreeBtn" type="button" hidden>Expose free (all controllers)</button>' +
                "</div>" +
                '<div class="hint" id="createHint"></div>' +
              "</div>" +
              '<div class="btnrow" style="margin-top:16px;padding-top:12px;border-top:1px solid var(--line)"><button class="btn" id="rescanBtn" type="button">Rescan drives</button><button class="btn" id="refreshBtn" type="button">Reload config</button></div>' +
              '<p class="hint">On MegaRAID, UGood drives are held by the controller and invisible to Linux; only JBOD (or a VD) produces /dev/sdX. Use Expose as JBOD for Ceph/ZFS hosts, or Create for a RAID volume. Use <b>Slice</b> later to carve more from free space. Batch runs the same command on each selected server.</p>' +
            "</section>" +
          "</div>" +
          HostPartitions.htmlMarkup() +
          '<section class="console"><div class="head"><h2>Command log</h2><form id="rawForm"><input id="rawCmd" type="text" value="' + esc(st.rawCmd) + '" placeholder="ctrl slot=0 pd all show detail" aria-label="Raw show command"><button class="btn sm" type="submit">Run show</button></form></div><div class="log" id="log" aria-live="polite"></div></section>' +
        "</div>";

      $("createBtn").addEventListener("click", createLd);
      $("blinkBtn").addEventListener("click", blinkSel);
      $("clearBtn").addEventListener("click", function () {
        clearLocalBanner(); st.sel.clear(); st.sliceTarget = null; st.vdSizes = [""];
        if ($("raid")) $("raid").disabled = false;
        if ($("vdPlan")) $("vdPlan").dataset.bound = "0";
        paintAll();
      });
      $("vdAddBtn").addEventListener("click", function () {
        if (st.vdSizes.length && String(st.vdSizes[st.vdSizes.length - 1]).trim() === "") st.vdSizes.splice(st.vdSizes.length - 1, 0, "");
        else st.vdSizes.push("");
        $("vdPlan").dataset.bound = "0";
        renderVdPlan(true); paintActions();
      });
      $("foreignDelBtn").addEventListener("click", async function () {
        var args = ["ctrl", "slot=" + st.cfg.slot, "foreign", "delete", "forced"];
        if (!(await confirmLayoutChange("Clear foreign config?", "Deletes foreign RAID metadata on the controller (storcli /cN/fall del).", previewCmd(args)))) return;
        await withRun("clearing foreign config…", async function () {
          var r = await runCmd(args);
          if (r.ok) await reload({ silent: true, okMsg: "Foreign config cleared (or none present)" });
          else notify("Clear foreign failed — see log", true);
        });
      });
      $("setGoodBtn").addEventListener("click", async function () {
        if (!st.sel.size) { notify("Select drives first", true); return; }
        var args = ["ctrl", "slot=" + st.cfg.slot, "pd", Array.from(st.sel).join(","), "set", "good", "forced"];
        if (!(await confirmLayoutChange("Mark drives UGood?", "Planner brings selected PDs to UGood (JBOD→UGood hides disks from Linux).", previewCmd(args)))) return;
        await withRun("marking drives UGood…", async function () {
          var r = await runCmd(args);
          if (r.ok) await reload({ silent: true, okMsg: "Selected drives marked UGood" });
          else notify("Set good failed — see log", true);
        });
      });
      $("setJbodBtn").addEventListener("click", async function () {
        if (!st.sel.size) { notify("Select drives first", true); return; }
        var args = ["ctrl", "slot=" + st.cfg.slot, "pd", Array.from(st.sel).join(","), "set", "jbod"];
        if (!(await confirmLayoutChange("Expose drives as JBOD?", "Planner enables controller passthrough then set jbod per drive so Linux gets /dev/sdX.", previewCmd(args)))) return;
        await withRun("exposing drives as JBOD…", async function () {
          var r = await runCmd(args);
          if (r.ok) await reload({ silent: true, okMsg: "Selected drives exposed as JBOD" });
          else { await reload({ silent: true }); notify("Set JBOD failed — see log (bay view refreshed)", true); }
        });
      });
      $("exposeFreeBtn").addEventListener("click", async function () {
        var args = ["ctrl", "slot=" + st.cfg.slot, "expose", "free"];
        if (!(await confirmLayoutChange("Expose all free drives as JBOD?", "Every UGood/UBad drive on controller slot " + st.cfg.slot + " becomes JBOD. VD members and hot spares are left alone.", previewCmd(args)))) return;
        await withRun("exposing free drives as JBOD…", async function () {
          var r = await runCmd(args);
          if (r.ok) await reload({ silent: true, okMsg: "Free drives exposed as JBOD" });
          else { await reload({ silent: true }); notify("Expose free reported an error — see log (bay view refreshed)", true); }
        });
      });
      $("revertJbodBtn").addEventListener("click", async function () {
        var args = ["ctrl", "slot=" + st.cfg.slot, "revert", "jbod"];
        if (!(await confirmLayoutChange("Revert all JBOD drives to UGood?", "Disables autoconfig (autoconfig=none) and runs set good force on every JBOD drive on controller slot " + st.cfg.slot + " (VD members and hot spares are untouched). Converted disks will disappear from Linux until placed in a VD.", previewCmd(args)))) return;
        await withRun("reverting JBOD drives to UGood…", async function () {
          var r = await runCmd(args);
          if (r.ok) await reload({ silent: true, okMsg: "All JBOD drives on slot " + st.cfg.slot + " reverted to UGood" });
          else { await reload({ silent: true }); notify("Revert JBOD reported an error — see log (bay view refreshed)", true); }
        });
      });
      $("revertAllCtrlJbodBtn").addEventListener("click", async function () {
        var args = ["ctrl", "all", "revert", "jbod"];
        if (!(await confirmLayoutChange("Revert JBOD → UGood on ALL controllers?", "Iterates every discovered MegaRAID controller on the server, disables autoconfig (autoconfig=none), converts every JBOD drive to UGood with set good force, and verifies each controller (VD members and hot spares stay untouched).", previewCmd(args)))) return;
        await withRun("reverting JBOD drives across all controllers…", async function () {
          var r = await runCmd(args);
          if (r.ok) await reload({ silent: true, okMsg: "All JBOD drives reverted to UGood across all controllers" });
          else { await reload({ silent: true }); notify("Revert JBOD (all controllers) reported an error — see log (bay view refreshed)", true); }
        });
      });
      $("exposeAllCtrlFreeBtn").addEventListener("click", async function () {
        var args = ["ctrl", "all", "expose", "free"];
        if (!(await confirmLayoutChange("Expose free drives as JBOD on ALL controllers?", "Iterates every discovered MegaRAID controller on the server and exposes every UGood/UBad drive as JBOD (VD members and hot spares stay untouched).", previewCmd(args)))) return;
        await withRun("exposing free drives across all controllers…", async function () {
          var r = await runCmd(args);
          if (r.ok) await reload({ silent: true, okMsg: "Free drives exposed as JBOD across all controllers" });
          else { await reload({ silent: true }); notify("Expose free (all controllers) reported an error — see log (bay view refreshed)", true); }
        });
      });
      $("refreshBtn").addEventListener("click", function () { reload({ busy: "Reloading storage config…" }); });
      $("rescanBtn").addEventListener("click", async function () {
        await withRun("rescanning drives…", async function () {
          await runCmd(["rescan"]);
          await reload({ silent: true, okMsg: "Rescan complete" });
        });
      });
      $("raid").addEventListener("change", function (e) { st.raid = e.target.value; paintActions(); });
      $("ss").addEventListener("change", function (e) { st.ss = e.target.value; paintActions(); });
      $("rawCmd").addEventListener("input", function (e) { st.rawCmd = e.target.value; });
      $("rawForm").addEventListener("submit", async function (e) {
        e.preventDefault();
        var v = ($("rawCmd").value || "").trim();
        if (!v) return;
        if (!/\bshow\b/.test(v) || /\b(create|delete|modify|rescan)\b/.test(v)) { notify("Only read-only show commands run from here", true); return; }
        await withRun("running show…", async function () { await runCmd(v.split(/\s+/)); });
      });

      paintCmdLog();
      BusyBar.paint();

      function initHostParts() {
        var root = container.querySelector("[data-copper-host-parts]");
        if (!root) return;
        hostPartsAPI = HostPartitions.mount({
          root: root,
          state: st.hostParts,
          serverIds: st.ids,
          nameById: nameByIdMap(),
          isBusy: function () { return st.running; },
          setBusy: function (v) { st.running = !!v; },
          log: function (msg, level) { FloatLog.append("storage", msg, level); if (level === "error") appendCmdLog(msg, "err"); },
          notify: notify,
          showActivity: function () { FloatLog.show("Storage batch / activity"); },
          setActivityStatus: function (t, e) { FloatLog.setStatus(t, e); },
          clearBanner: clearLocalBanner,
          confirm: confirmLayoutChange,
          diskExtraHTML: function (d) {
            var pd = driveByOSPath(d.path), arr = arrayByOSPath(d.path);
            if (arr) {
              var volLabel = isMegaRAID() ? ("VD " + arr.ld.id) : ("LD " + arr.ld.id);
              var bayBits = (arr.drives || []).map(function (addr) { var dr = drive(addr); return dr && dr.bay != null ? ("bay " + dr.bay) : addr; }).filter(Boolean).join(", ");
              return ' <span class="bay-link">Array ' + esc(arr.name) + " · " + esc(volLabel) + (bayBits ? " · " + esc(bayBits) : "") + "</span>";
            }
            if (pd) return ' <span class="bay-link">bay ' + pd.bay + " · " + esc(pd.addr) + " · " + esc(driveRole(pd).label) + "</span>";
            if (!d.protected && st.cfg && (isMegaRAID() || isSmartArray()) && /sd[a-z]+$/.test(String(d.path || ""))) {
              return ' <span class="unmapped">not matched to a volume (WWN/size bind)</span>';
            }
            return "";
          },
          footerHTML: function () {
            var held = [];
            drives().forEach(function (pd) {
              var role = driveRole(pd);
              if (role.kind === "ugood" || (role.kind === "bad" && !pd.disk)) held.push("bay " + pd.bay + " · " + pd.addr + " · " + role.label);
            });
            return held.length ? ('<p class="hint held">Controller-held (not in lsblk): <span class="bay-link held">' + esc(held.join("; ")) + "</span>. Expose as JBOD to make them OS-visible.</p>") : "";
          },
        });
      }

      // Bootstrap meta + restore existing cfg from Store or load live
      (async function () {
        if (!st.meta.length) {
          try {
            var url = st.ids.length === 1 ? ("/api/servers/" + st.ids[0] + "/storage/meta") : ("/api/storage/meta?ids=" + st.ids.join(","));
            var m = await api("GET", url);
            st.ids = m.ids || st.ids;
            st.meta = m.meta || [];
            document.title = "Storage · " + ((st.meta[0] && st.meta[0].name) || st.ids[0]) + " · copper control plane";
          } catch (err) {
            if (err && err.status !== 401) notify(err.message || String(err), true);
            return;
          }
        } else {
          document.title = "Storage · " + ((st.meta[0] && st.meta[0].name) || st.ids[0]) + " · copper control plane";
        }
        if (!mounted) return;
        initHostParts();
        if (st.cfg) {
          paintAll();
        } else if (!st.loading) {
          reload({ busy: "Loading storage config…" });
        } else {
          paintAll();
        }
      })();

      return function unmount() {
        mounted = false;
        if (hostPartsAPI && hostPartsAPI.unmount) hostPartsAPI.unmount();
        BusyBar.setPageServerIdsProvider(null);
      };
    }

    return { mount: mount };
  })();

  // --- SOFT RAID VIEW ---
  var SoftRAIDView = {
    mount: function (container, params) {
      var st = Store.state.softraid;
      var mounted = true;
      var hostPartsAPI = null;
      var reqIds = parseTargetIDsFromParams(params);
      var reqKey = reqIds.length ? reqIds.join(",") : "__all__";

      function batchMode() { return st.ids.length > 1; }
      function metaFor(id) {
        return st.meta.find(function (m) { return m.id === id; }) || { id: id, name: String(id) };
      }
      function nameByIdMap() {
        var m = {}; st.meta.forEach(function (x) { m[x.id] = x.name || String(x.id); }); return m;
      }

      function addLog(line) {
        var ts = new Date().toISOString().slice(11, 19);
        st.log.push("[" + ts + "] " + line);
        if (st.log.length > 400) st.log = st.log.slice(-400);
        if (!mounted) return;
        var el = $("srLog");
        if (el) { el.textContent = st.log.join("\n"); el.scrollTop = el.scrollHeight; }
      }

      function disksSorted(top) {
        return ((top && top.disks) || []).slice().sort(function (a, b) {
          var cs = String(a.size || "").localeCompare(String(b.size || ""));
          if (cs) return cs;
          var ss = String(a.state || "").localeCompare(String(b.state || ""));
          if (ss) return ss;
          return String(a.path || "").localeCompare(String(b.path || ""));
        });
      }

      function remapDevices(focusDevices, focusTopo, targetTopo) {
        var src = disksSorted(focusTopo), dst = disksSorted(targetTopo);
        if (src.length !== dst.length) return null;
        var out = [];
        for (var i = 0; i < focusDevices.length; i++) {
          var idx = src.findIndex(function (x) { return x.path === focusDevices[i]; });
          if (idx < 0 || !dst[idx]) return null;
          out.push(dst[idx].path);
        }
        return out;
      }

      function actionForHost(action, hostId) {
        var a = JSON.parse(JSON.stringify(action));
        if (!batchMode() || hostId === st.focusId) return a;
        var ft = st.topoById[st.focusId], ht = st.topoById[hostId];
        if (!ft || !ht) return null;
        if (a.devices && a.devices.length) { var m = remapDevices(a.devices, ft, ht); if (!m) return null; a.devices = m; }
        if (a.device) { var one = remapDevices([a.device], ft, ht); if (!one || !one.length) return null; a.device = one[0]; }
        if (a.spare_devices && a.spare_devices.length) { var sp = remapDevices(a.spare_devices, ft, ht); if (!sp) return null; a.spare_devices = sp; }
        return a;
      }

      function recomputeBatch() {
        if (!batchMode()) { st.batchCompatible = true; st.batchBlockedReason = ""; return; }
        var fps = [], missing = [];
        st.ids.forEach(function (id) {
          var t = st.topoById[id];
          if (!t || !t.ok) { missing.push(metaFor(id).name); return; }
          fps.push({ id: id, fp: t.batch_fingerprint || "" });
        });
        if (missing.length) {
          st.batchCompatible = false;
          st.batchBlockedReason = "Scan all servers first (missing/failed: " + missing.join(", ") + ").";
        } else if (!fps.length || !fps[0].fp) {
          st.batchCompatible = false;
          st.batchBlockedReason = "No Soft RAID batch fingerprint yet — Scan again.";
        } else {
          var base = fps[0].fp, mismatch = [];
          for (var i = 1; i < fps.length; i++) if (fps[i].fp !== base) mismatch.push(metaFor(fps[i].id).name);
          if (mismatch.length) {
            st.batchCompatible = false;
            st.batchBlockedReason = "Soft RAID disk/array layout differs on: " + mismatch.join(", ") + ". Batch Soft RAID needs the same disk sizes/states and array shape.";
          } else {
            st.batchCompatible = true; st.batchBlockedReason = "";
          }
        }
      }

      function stateClass(s) {
        s = String(s || "").toLowerCase();
        if (/faulty|failed|broken/.test(s)) return "state-bad";
        if (/degraded|recover|resync|reshape|foreign|spare/.test(s)) return "state-warn";
        if (/clean|active|free|member/.test(s)) return "state-ok";
        return "";
      }

      function confirmInstalledSoft(action) {
        return Installed.confirmDestructive(Installed.installedNamesFromMeta(st.meta), action);
      }

      function paint() {
        if (!mounted) return;
        recomputeBatch();
        var topo = st.topoById[st.focusId] || null;
        var m = metaFor(st.focusId);
        if ($("srMeta")) {
          $("srMeta").innerHTML = esc(m.name) +
            (m.data_ip ? (" · live <code>" + esc(m.data_ip) + "</code>") : ' · <span class="warn">no Data DHCP lease</span>') +
            (topo && topo.tool ? (" · " + esc(topo.tool)) : "") +
            (batchMode() ? (" · <b>" + st.ids.length + " servers</b>") : "");
        }
        if ($("linkDeploy")) $("linkDeploy").setAttribute("href", batchMode() ? ("/deploy?ids=" + st.ids.join(",")) : ("/servers/" + st.focusId + "/deploy"));
        var inst = $("installedCaution");
        if (inst) {
          var names = Installed.installedNamesFromMeta(st.meta);
          inst.hidden = !names.length;
          inst.textContent = names.length ? ('CAUTION: labeled "installed" — ' + names.join(", ") + ". Soft RAID changes can destroy a provisioned OS.") : "";
        }
        var banner = $("batchBanner");
        if (banner) {
          banner.hidden = !batchMode();
          if (batchMode()) {
            banner.className = "batch-banner " + (st.batchCompatible ? "ok" : "bad");
            banner.textContent = st.batchCompatible
              ? ("Batch ready · " + st.ids.length + " servers have identical Soft RAID layouts. Create/Assemble/Zero run on all.")
              : ("Batch blocked · " + st.batchBlockedReason);
          }
        }
        var tabs = $("srvTabs");
        if (tabs) {
          tabs.hidden = st.ids.length < 2;
          if (st.ids.length >= 2) {
            tabs.innerHTML = st.ids.map(function (id) {
              return '<button type="button" data-id="' + id + '" class="' + (id === st.focusId ? "on" : "") + '">' + esc(metaFor(id).name) + "</button>";
            }).join("");
            tabs.querySelectorAll("button").forEach(function (b) {
              b.addEventListener("click", function () {
                st.focusId = Number(b.getAttribute("data-id"));
                st.selected = {};
                paint();
              });
            });
          }
        }
        // Disks
        var diskBody = $("diskBody");
        if (diskBody) {
          if (!topo || !topo.disks || !topo.disks.length) {
            diskBody.innerHTML = '<tr><td colspan="5" class="hint">' + (topo && topo.error ? esc(topo.error) : "No disks.") + "</td></tr>";
          } else {
            diskBody.innerHTML = topo.disks.map(function (d) {
              var free = d.state === "free" || d.state === "foreign";
              return '<tr><td><input type="checkbox" data-path="' + esc(d.path) + '"' + (st.selected[d.path] ? " checked" : "") + (free ? "" : " disabled") + "></td>" +
                "<td><code>" + esc(d.path) + "</code></td><td>" + esc(d.size) + '</td><td class="' + stateClass(d.state) + '">' + esc(d.state) + (d.array ? (" → " + esc(d.array)) : "") + "</td><td>" + esc(d.model || d.tran || "") + "</td></tr>";
            }).join("");
            diskBody.querySelectorAll('input[type="checkbox"]').forEach(function (cb) {
              cb.addEventListener("change", function () {
                if (cb.checked) st.selected[cb.getAttribute("data-path")] = true;
                else delete st.selected[cb.getAttribute("data-path")];
                paintCreate();
              });
            });
          }
        }
        // Arrays
        var arrEl = $("arrayBody");
        if (arrEl) {
          if (!topo || !topo.arrays || !topo.arrays.length) {
            arrEl.innerHTML = '<p class="hint">No md arrays on this host.</p>';
          } else {
            arrEl.innerHTML = topo.arrays.map(function (a) {
              var mem = (a.members || []).map(function (mm) { return '<span class="chip">' + esc(mm.device) + " · " + esc(mm.role) + "</span>"; }).join("");
              return '<div class="array" data-name="' + esc(a.name) + '"><div class="row"><strong>' + esc(a.path) + "</strong> <span>" + esc(a.level) + '</span> <span class="' + stateClass(a.state) + '">' + esc(a.state) + "</span> <span>" + esc(a.size || "") + '</span><span class="acts"><button type="button" class="btn sm" data-op="stop">Stop</button><button type="button" class="btn sm danger" data-op="remove">Remove</button></span></div>' +
                '<div class="hint">UUID ' + esc(a.uuid || "—") + " · metadata " + esc(a.metadata || "—") + " · raid_devices " + esc(a.raid_devices || "—") + "</div><div>" + mem + "</div>" +
                '<div class="btnrow"><button type="button" class="btn sm" data-op="fail">Fail selected disk</button><button type="button" class="btn sm" data-op="remove-device">Remove selected disk</button><button type="button" class="btn sm" data-op="add">Add selected as member</button><button type="button" class="btn sm" data-op="add-spare">Add selected as spare</button></div></div>';
            }).join("");
            arrEl.querySelectorAll("button[data-op]").forEach(function (b) {
              b.addEventListener("click", function () {
                var name = b.closest(".array").getAttribute("data-name"), op = b.getAttribute("data-op"), paths = Object.keys(st.selected);
                if (op === "stop" || op === "remove") { runExec({ op: op, name: name }); return; }
                if (paths.length !== 1) { window.alert("Select exactly one disk for " + op); return; }
                runExec({ op: op, name: name, device: paths[0] });
              });
            });
          }
        }
        paintCreate();
        if ($("srLog")) { $("srLog").textContent = st.log.join("\n"); $("srLog").scrollTop = $("srLog").scrollHeight; }
      }

      function paintCreate() {
        if (!mounted) return;
        var paths = Object.keys(st.selected);
        var bn = batchMode() ? (st.batchCompatible ? (" · batch ×" + st.ids.length) : " · batch blocked") : "";
        if ($("selbox")) $("selbox").textContent = paths.length ? (paths.length + " selected: " + paths.join(", ") + bn) : ("No disks selected" + bn);
        var lv = st.form.level || "1", rule = st.rules[lv] || { min: 2, even: false };
        var ok = !st.busy && paths.length >= rule.min && (!rule.even || paths.length % 2 === 0) && (!batchMode() || st.batchCompatible);
        if ($("btnCreate")) $("btnCreate").disabled = !ok;
        if ($("btnZero")) $("btnZero").disabled = st.busy || !paths.length || (batchMode() && !st.batchCompatible);
        if ($("btnScan")) $("btnScan").disabled = st.busy;
        if ($("btnAssembleScan")) $("btnAssembleScan").disabled = st.busy || (batchMode() && !st.batchCompatible);
        var hint = "RAID " + lv + " needs ≥" + rule.min + (rule.even ? " even" : "") + " disks.";
        if (paths.length && paths.length < rule.min) hint += " Select more disks.";
        if (rule.even && paths.length % 2 === 1) hint += " Count must be even.";
        if (batchMode() && st.batchCompatible) hint += " Will create on all " + st.ids.length + " matching servers.";
        if (batchMode() && !st.batchCompatible) hint = st.batchBlockedReason || "Batch blocked.";
        if ($("createHint")) { $("createHint").textContent = hint; $("createHint").classList.toggle("warn", batchMode() && !st.batchCompatible); }
      }

      async function loadCachedOne(id) {
        var data = await api("GET", "/api/servers/" + id + "/softraid");
        if (data.rules) st.rules = data.rules;
        if (data.topology) st.topoById[id] = data.topology;
      }

      async function loadCachedAll() {
        for (var i = 0; i < st.ids.length; i++) {
          try { await loadCachedOne(st.ids[i]); } catch (e) { addLog("load " + metaFor(st.ids[i]).name + ": " + e.message); }
        }
        paint();
      }

      async function runScan() {
        st.busy = true; paintCreate();
        try {
          if (!batchMode()) {
            addLog("scan " + metaFor(st.focusId).name);
            var data = await api("POST", "/api/servers/" + st.focusId + "/softraid/scan");
            await Jobs.pollUntilDone(data.job_id, 600000, function (j) { if (j && j.progress) addLog(j.phase + ": " + j.progress); });
          } else {
            addLog("batch scan " + st.ids.length + " servers");
            var batch = await api("POST", "/api/softraid/scan", { server_ids: st.ids });
            var jobs = batch.jobs || [];
            for (var i = 0; i < jobs.length; i++) {
              var jb = jobs[i];
              if (jb.error) { addLog(metaFor(jb.server_id).name + " scan enqueue failed: " + jb.error); continue; }
              addLog("scan " + (jb.name || jb.server_id));
              try { await Jobs.pollUntilDone(jb.job_id, 600000, function (j) { if (j && j.progress) addLog(j.phase + ": " + j.progress); }); }
              catch (e) { addLog("scan FAILED " + (jb.name || jb.server_id) + ": " + e.message); }
            }
          }
          await loadCachedAll();
          var t = st.topoById[st.focusId];
          addLog("scan done (focus): " + ((t && t.arrays) ? t.arrays.length : 0) + " array(s), " + ((t && t.disks) ? t.disks.length : 0) + " disk(s)");
        } catch (e) {
          addLog("scan FAILED: " + e.message);
          await loadCachedAll();
        } finally {
          st.busy = false; paintCreate();
        }
      }

      async function runExec(action) {
        if (batchMode() && !st.batchCompatible) { window.alert(st.batchBlockedReason || "Batch Soft RAID blocked — layouts differ"); return; }
        st.busy = true; paintCreate();
        try {
          var targets = batchMode() ? st.ids.slice() : [st.focusId];
          addLog("exec " + JSON.stringify(action) + (batchMode() ? (" ×" + targets.length) : ""));
          for (var i = 0; i < targets.length; i++) {
            var id = targets[i], a = actionForHost(action, id);
            if (!a) { addLog(metaFor(id).name + " FAILED: could not remap devices for this host"); continue; }
            try {
              var data = await api("POST", "/api/servers/" + id + "/softraid/exec", { action: a });
              var job = await Jobs.pollUntilDone(data.job_id, 600000, function (j) { if (j && j.progress) addLog(j.phase + ": " + j.progress); });
              var r = Jobs.parseResult(job);
              if (r && r.output) addLog(metaFor(id).name + ": " + String(r.output).trim());
              if (r && r.topology) st.topoById[id] = r.topology;
              addLog("exec done " + metaFor(id).name + " (" + action.op + ")");
            } catch (e) { addLog("exec FAILED " + metaFor(id).name + " (" + action.op + "): " + e.message); }
          }
          st.selected = {};
          await loadCachedAll();
        } finally {
          st.busy = false; paintCreate();
        }
      }

      container.innerHTML =
        '<section class="sr-page" id="softraid-page">' +
          '<header><h1>Soft RAID</h1><p class="meta" id="srMeta">Loading…</p>' +
            '<div class="actions"><a class="btn ghost" href="/" data-copper-nav>Servers</a><a class="btn ghost" id="linkDeploy" href="#" data-copper-nav>Deploy</a><button type="button" class="btn" id="btnScan">Scan</button><button type="button" class="btn ghost" id="btnAssembleScan">Assemble --scan</button></div></header>' +
          '<p id="copper-page-busy" class="flash" hidden></p>' +
          '<p class="error" id="installedCaution" hidden></p>' +
          '<p class="batch-banner" id="batchBanner" hidden></p>' +
          '<div class="srv-tabs" id="srvTabs" hidden></div>' +
          '<div class="grid">' +
            '<div class="stack">' +
              '<section class="panel"><h2>Disks</h2><p class="hint">Select free disks to create an array. Foreign = leftover md superblock (zero before reuse). Batch mode remaps the same size/order slots on every matching host.</p><div class="table-wrap"><table><thead><tr><th></th><th>Device</th><th>Size</th><th>State</th><th>Model</th></tr></thead><tbody id="diskBody"><tr><td colspan="5" class="hint">Scan to load disks.</td></tr></tbody></table></div></section>' +
              '<section class="panel" style="margin-top:16px"><h2>Arrays</h2><div id="arrayBody"><p class="hint">No arrays yet.</p></div></section>' +
            "</div>" +
            '<section class="panel"><h2>Create array</h2><div class="selbox" id="selbox">No disks selected</div>' +
              '<div class="field"><label for="mdName">Name</label><input id="mdName" type="text" value="' + esc(st.form.name) + '" spellcheck="false"></div>' +
              '<div class="field"><label for="mdLevel">RAID level</label><select id="mdLevel"></select></div>' +
              '<div class="field"><label for="mdMeta">Metadata</label><select id="mdMeta"><option value="1.0">1.0 (boot-friendly)</option><option value="1.2">1.2</option><option value="1.1">1.1</option><option value="0.90">0.90</option></select></div>' +
              '<div class="field"><label for="mdLayout">RAID10 layout (optional)</label><input id="mdLayout" type="text" value="' + esc(st.form.layout) + '" placeholder="n2" spellcheck="false"></div>' +
              '<label class="check"><input type="checkbox" id="mdForce"' + (st.form.force ? " checked" : "") + "> Force</label>" +
              '<p class="hint" id="createHint"></p>' +
              '<div class="btnrow"><button type="button" class="btn primary" id="btnCreate" disabled>Create</button><button type="button" class="btn ghost" id="btnZero" disabled>Zero superblock on selection</button></div>' +
              '<p class="hint">After create, Soft RAID layout is saved for Deploy (mode <code>soft_raid</code>).</p>' +
            "</section>" +
          "</div>" +
          HostPartitions.htmlMarkup() +
          '<div class="log" id="srLog" aria-live="polite"></div>' +
        "</section>";

      function populateLevels() {
        var sel = $("mdLevel");
        if (!sel) return;
        sel.innerHTML = (st.levels || ["0", "1", "5", "6", "10"]).map(function (lv) {
          return '<option value="' + esc(lv) + '"' + (lv === st.form.level ? " selected" : "") + ">RAID " + esc(lv) + "</option>";
        }).join("");
        if ($("mdMeta")) $("mdMeta").value = st.form.meta || "1.0";
      }

      $("mdName").addEventListener("input", function (e) { st.form.name = e.target.value; });
      $("mdLevel").addEventListener("change", function (e) { st.form.level = e.target.value; paintCreate(); });
      $("mdMeta").addEventListener("change", function (e) { st.form.meta = e.target.value; });
      $("mdLayout").addEventListener("input", function (e) { st.form.layout = e.target.value; });
      $("mdForce").addEventListener("change", function (e) { st.form.force = e.target.checked; });
      $("btnScan").addEventListener("click", runScan);
      $("btnAssembleScan").addEventListener("click", function () { runExec({ op: "assemble-scan", force: true }); });
      $("btnCreate").addEventListener("click", function () {
        var paths = Object.keys(st.selected);
        if (batchMode() && !st.batchCompatible) { window.alert(st.batchBlockedReason || "Batch blocked"); return; }
        var msg = "Create RAID " + st.form.level + " on " + paths.join(", ") + (batchMode() ? ("\n\nThis will run on all " + st.ids.length + " matching servers (devices remapped by size/order).") : "");
        if (!window.confirm(msg + "?")) return;
        if (!confirmInstalledSoft("Create Soft RAID array")) return;
        runExec({ op: "create", name: (st.form.name || "").trim() || "md0", level: st.form.level, devices: paths, metadata: st.form.meta, layout: (st.form.layout || "").trim(), force: !!st.form.force });
      });
      $("btnZero").addEventListener("click", function () {
        var paths = Object.keys(st.selected);
        if (!paths.length) return;
        if (batchMode() && !st.batchCompatible) { window.alert(st.batchBlockedReason || "Batch blocked"); return; }
        if (!window.confirm("Zero md superblock on:\n" + paths.join("\n") + (batchMode() ? ("\n\nOn all " + st.ids.length + " matching servers (remapped).") : "") + "?")) return;
        if (!confirmInstalledSoft("Zero Soft RAID superblock")) return;
        (async function () { for (var i = 0; i < paths.length; i++) await runExec({ op: "zero-superblock", device: paths[i] }); })();
      });

      (async function () {
        var needFetchMeta = st.key !== reqKey || !st.ids.length;
        if (needFetchMeta) {
          try {
            var url = reqIds.length === 1 ? ("/api/servers/" + reqIds[0] + "/softraid/meta") : (reqIds.length ? ("/api/softraid/meta?ids=" + reqIds.join(",")) : "/api/softraid/meta");
            var m = await api("GET", url);
            st.key = reqKey;
            st.ids = m.ids || [];
            st.meta = m.meta || [];
            st.levels = m.levels || ["0", "1", "5", "6", "10"];
            st.topoById = Object.create(null);
            st.focusId = st.ids[0] || null;
            st.selected = {};
            st.log = [];
            st.hostParts = defaultHostPartsState();
          } catch (err) {
            if (err && err.status !== 401) Store.setBanner("", err.message || String(err));
            return;
          }
        }
        if (!mounted) return;
        document.title = "Soft RAID · " + ((st.meta[0] && st.meta[0].name) || "") + " · copper control plane";
        BusyBar.setPageServerIdsProvider(function () { return st.ids; });
        BusyBar.paint();
        populateLevels();
        var root = container.querySelector("[data-copper-host-parts]");
        if (root) {
          hostPartsAPI = HostPartitions.mount({
            root: root,
            state: st.hostParts,
            serverIds: st.ids,
            nameById: nameByIdMap(),
            isBusy: function () { return st.busy; },
            setBusy: function (v) { st.busy = !!v; paintCreate(); },
            log: function (msg) { addLog(msg); },
            notify: function (msg, isErr) { addLog((isErr ? "ERROR: " : "") + msg); },
            confirm: function (title, body) {
              if (!window.confirm(title + "\n\n" + body)) return false;
              return confirmInstalledSoft(title);
            },
          });
        }
        if (needFetchMeta || !Object.keys(st.topoById).length) await loadCachedAll();
        else paint();
      })();

      return function unmount() {
        mounted = false;
        if (hostPartsAPI && hostPartsAPI.unmount) hostPartsAPI.unmount();
        BusyBar.setPageServerIdsProvider(null);
      };
    },
  };

  // --- DEPLOY OS VIEW ---
  var DeployView = (function () {
    function expandPattern(pat, name, index) {
      pat = String(pat == null ? "" : pat).trim();
      if (!pat) return name || "";
      return pat.replace(/\{(name|n{1,3}(?:\+\d+)?)\}/g, function (_, token) {
        if (token === "name") return name || "";
        var base = token, offset = 0, plus = token.indexOf("+");
        if (plus >= 0) { base = token.slice(0, plus); offset = parseInt(token.slice(plus + 1), 10) || 0; }
        var s = String(index + offset);
        while (s.length < base.length) s = "0" + s;
        return s;
      });
    }

    function fmtDur(ms) {
      if (!ms || ms < 0) return "—";
      var s = Math.floor(ms / 1000);
      return s < 60 ? (s + "s") : (Math.floor(s / 60) + "m " + (s % 60) + "s");
    }

    function formatJobLast(line) {
      line = String(line || "");
      var m = line.match(/DOWNLOAD_PROGRESS\s+pct=(\d+)/);
      if (m) return "download " + m[1] + "%";
      if (/DOWNLOAD_PROGRESS\s+bytes=(\d+)/.test(line)) return "download…";
      return line.replace(/^\[[^\]]+\]\s*/, "").slice(0, 80);
    }

    function roleLabelFromTarget(t) {
      if (!t) return "";
      var lab = String(t.label || "");
      return lab.replace(/\s·\s\/dev\/\S+\s*$/, "").replace(/\s·\s\(no \/dev yet[^)]*\)\s*$/, "") || lab;
    }

    function matchHostTarget(lay, key, fallbackDevice, primaryIndex) {
      var targets = (lay && lay.targets) || [];
      var i;
      if (key) { for (i = 0; i < targets.length; i++) if ((targets[i].key || "") === key) return targets[i]; }
      if (primaryIndex != null && primaryIndex >= 0 && primaryIndex < targets.length) return targets[primaryIndex];
      if (fallbackDevice) { for (i = 0; i < targets.length; i++) if ((targets[i].device || "") === fallbackDevice) return targets[i]; }
      return null;
    }

    function mount(container, params) {
      var st = Store.state.deploy;
      var mounted = true;
      var reqIds = parseTargetIDsFromParams(params);
      var reqKey = reqIds.join(",");

      if (!reqIds.length) {
        document.title = "Deploy OS · copper control plane";
        container.innerHTML = '<section><h1>Deploy OS</h1><p class="error">No server selected.</p><p><a href="/" data-copper-nav>Back to servers</a></p></section>';
        return function () {};
      }

      var isFreshTargetSet = st.key !== reqKey;
      if (isFreshTargetSet) {
        st.key = reqKey;
        st.ids = reqIds.slice();
        st.meta = [];
        st.mediaFiles = [];
        st.mediaBaseURL = "";
        st.mediaNote = "";
        st.mediaError = "";
        st.layoutsById = Object.create(null);
        st.nicsByServer = Object.create(null);
        st.targetMapExpanded = false;
        st.busy = false;
        st.layoutBusy = false;
        st.layoutBusyText = "";
        st.layoutInfoHTML = "Loading layout…";
        st.form = {
          imagePath: "", imageURL: "", targetDisk: "",
          optBootHDD: true, optReboot: false,
          ciUser: "ubuntu", ciPass: "", ciHost: "",
          netMode: "dhcp", nicSelect: "by_name", netIface: "",
          netCIDR: "", netGW: "", netDNS: "", ntpServers: "", grubExtra: "",
        };
        st.rowState = Object.create(null);
        st.provLog = [];
        st.nicsLoaded = false;
      }

      function batchMode() { return st.ids.length > 1; }
      function nameFor(id) {
        var hit = st.meta.find(function (m) { return String(m.id) === String(id); });
        return (hit && hit.name) || String(id);
      }

      function addLog(line, cls) {
        st.provLog.push({ text: line, cls: cls || "" });
        if (st.provLog.length > 600) st.provLog = st.provLog.slice(-600);
        if (!mounted) return;
        var el = $("provLog");
        if (!el) return;
        var div = document.createElement("div");
        if (cls) div.className = cls;
        div.textContent = line;
        el.appendChild(div);
        el.scrollTop = el.scrollHeight;
      }

      function paintProvLog() {
        var el = $("provLog");
        if (!el) return;
        el.innerHTML = st.provLog.map(function (l) {
          return "<div" + (l.cls ? ' class="' + esc(l.cls) + '"' : "") + ">" + esc(l.text) + "</div>";
        }).join("");
        el.scrollTop = el.scrollHeight;
      }

      function metaForIndex(idx) { return st.meta[idx - 1] || null; }
      function previewHostname(idx, name) {
        var m = metaForIndex(idx);
        if (m && (m.provisioned_hostname || "").trim()) return m.provisioned_hostname.trim();
        var pat = (st.form.ciHost || "").trim() || (batchMode() ? "{name}" : name);
        return expandPattern(pat, name, idx);
      }
      function previewAddress(idx) {
        var m = metaForIndex(idx);
        if (m && (m.provisioned_ip_cidr || "").trim()) return m.provisioned_ip_cidr.trim();
        if (st.form.netMode !== "static") return "";
        var pat = (st.form.netCIDR || "").trim();
        return pat ? expandPattern(pat, "", idx) : "";
      }
      function pinnedGW(idx) { var m = metaForIndex(idx); return m && (m.provisioned_gw || "").trim() ? m.provisioned_gw.trim() : ""; }
      function pinnedDNS(idx) {
        var m = metaForIndex(idx);
        return (m && (m.provisioned_dns || "").trim()) ? m.provisioned_dns.split(",").map(function (s) { return s.trim(); }).filter(Boolean) : [];
      }
      function parseNTPText(raw) {
        var out = [], seen = {};
        String(raw || "").replace(/\r\n?/g, "\n").split("\n").forEach(function (line) {
          var t = line.trim();
          if (!t || t.charAt(0) === "#") return;
          var hash = t.indexOf("#");
          if (hash >= 0) t = t.slice(0, hash).trim();
          t.split(/[,;\s]+/).forEach(function (tok) {
            tok = tok.trim();
            if (!tok) return;
            var k = tok.toLowerCase();
            if (seen[k]) return;
            seen[k] = true;
            out.push(tok);
          });
        });
        return out;
      }
      function pinnedNTP(idx) {
        var m = metaForIndex(idx);
        return (m && (m.provisioned_ntp || "").trim()) ? parseNTPText(m.provisioned_ntp) : [];
      }
      function effectiveNTP(idx) {
        var p = pinnedNTP(idx);
        return p.length ? p : parseNTPText(st.form.ntpServers);
      }
      function macForHost(id, ifaceName) {
        var list = st.nicsByServer[id] || [];
        for (var i = 0; i < list.length; i++) if (list[i].name === ifaceName) return list[i].mac || "";
        return "";
      }
      function grubExtraValue() { return (st.form.grubExtra || "").trim().replace(/\s+/g, " "); }

      function selectedTargetOpt() {
        var sel = $("targetDisk");
        return sel ? (sel.options[sel.selectedIndex] || null) : null;
      }

      function paintTargetMap() {
        if (!mounted) return;
        var panel = $("targetMapPanel"), summary = $("targetMapSummary"), body = $("targetMapBody");
        if (!panel || !summary || !body) return;
        var opt = selectedTargetOpt(), disk = st.form.targetDisk;
        var key = opt ? (opt.getAttribute("data-key") || "").trim() : "";
        if (!batchMode() || (!disk && !key)) { panel.hidden = true; return; }
        panel.hidden = false;
        var role = (opt && (opt.getAttribute("data-role") || opt.textContent || "").trim()) || disk;
        var primaryTargets = (st.layoutsById[st.ids[0]] && st.layoutsById[st.ids[0]].targets) || [];
        var primaryIndex = -1;
        if (key) primaryIndex = primaryTargets.findIndex(function (t) { return (t.key || "") === key; });
        if (primaryIndex < 0 && disk) primaryIndex = primaryTargets.findIndex(function (t) { return (t.device || "") === disk; });
        var rows = [], pathCount = {}, missing = 0;
        st.ids.forEach(function (id, idx) {
          var t = matchHostTarget(st.layoutsById[id], key, disk, primaryIndex);
          var path = (t && t.device) || "";
          if (!path) missing++; else pathCount[path] = (pathCount[path] || 0) + 1;
          rows.push({ idx: idx + 1, name: nameFor(id), path: path, ok: !!path });
        });
        var pathParts = Object.keys(pathCount).sort().map(function (p) { return "<code>" + esc(p) + "</code>×" + pathCount[p]; });
        var distinct = Object.keys(pathCount).length;
        var head = "<b>" + st.ids.length + "</b> hosts · role <b>" + esc(role) + "</b>";
        if (distinct === 0) head += ' · <span class="error">no host has a resolved /dev yet — Reload layout</span>';
        else if (distinct === 1) head += " · same letter on all resolved hosts: " + pathParts.join("");
        else head += " · <b>" + distinct + "</b> different /dev letters: " + pathParts.join(" · ");
        if (missing) head += ' · <span class="error">' + missing + " missing</span>";
        var showAll = st.targetMapExpanded || st.ids.length <= 12;
        var toggle = st.ids.length > 12 ? (' <button type="button" class="btn ghost btn-tiny" id="btnToggleTargetMap">' + (showAll ? "Hide host list" : ("Show all " + st.ids.length + " hosts")) + "</button>") : "";
        summary.innerHTML = head + toggle;
        var btn = $("btnToggleTargetMap");
        if (btn) btn.onclick = function () { st.targetMapExpanded = !st.targetMapExpanded; paintTargetMap(); };
        var wrap = panel.querySelector(".target-map-wrap");
        if (wrap) wrap.hidden = !showAll;
        body.innerHTML = showAll ? rows.map(function (r) {
          return "<tr><td>" + r.idx + "</td><td>" + esc(r.name) + "</td><td>" + (r.path ? ("<code>" + esc(r.path) + "</code>") : '<span class="error">— unresolved</span>') + "</td><td>" + (r.ok ? '<span class="pill st-ok">ready</span>' : '<span class="pill st-error">missing</span>') + "</td></tr>";
        }).join("") : "";
      }

      function paintBootHint() {
        if (!mounted) return;
        var el = $("bootOrderHint"), opt = selectedTargetOpt(), disk = st.form.targetDisk;
        if (!el) return;
        if (!disk) el.innerHTML = "Select a target to see BMC boot order plan.";
        else if (batchMode()) {
          var role = (opt && (opt.getAttribute("data-role") || opt.textContent || "").trim()) || disk;
          el.innerHTML = "Batch writes the <b>same role</b> (<code>" + esc(role) + "</code>) on every host — see the per-host <code>/dev</code> map above. On each host, <b>efibootmgr</b> pins that disk’s ESP as BootOrder #1; BMC override is cleared so firmware follows that order.";
        } else {
          el.innerHTML = "Written disk <code>" + esc(disk) + "</code>: <b>efibootmgr</b> will register its ESP as BootOrder #1 (beats old OS on other drives). BMC override is cleared so firmware follows that order.";
        }
        paintTargetMap();
      }

      function paintPreviews() {
        if (!mounted) return;
        var mode = st.form.nicSelect || "by_name", iface = st.form.netIface || "";
        var selEl = $("netIface"), selOpt = selEl && selEl.options[selEl.selectedIndex];
        var selMac = selOpt ? (selOpt.getAttribute("data-mac") || "").trim() : "";
        var firstName = nameFor(st.ids[0]) || "host";
        var lines = ["# preview for " + firstName + " (index 1)" + (batchMode() ? " · patterns expand per host" : ""), "version: 2", "ethernets:"];
        lines.push("  " + (mode === "data_nic" ? "data-nic" : (iface || "id0")) + ":");
        lines.push("    match:");
        lines.push('      macaddress: "' + (mode === "data_nic" ? "per-host" : (macForHost(st.ids[0], iface) || selMac || "…")) + '"');
        if (mode !== "data_nic" && iface) lines.push("    set-name: " + iface);
        var addr = previewAddress(1);
        if (st.form.netMode === "static" || !!addr) {
          lines.push("    dhcp4: false");
          lines.push("    addresses:");
          lines.push("      - " + (addr || (st.form.netCIDR || "").trim() || "…/24"));
          var gw = pinnedGW(1) || (st.form.netGW || "").trim();
          if (gw) { lines.push("    routes:"); lines.push("      - to: default"); lines.push("        via: " + gw); }
          var dns = pinnedDNS(1);
          if (!dns.length) dns = (st.form.netDNS || "").split(",").map(function (s) { return s.trim(); }).filter(Boolean);
          if (dns.length) { lines.push("    nameservers:"); lines.push("      addresses:"); dns.forEach(function (x) { lines.push("        - " + x); }); }
        } else {
          lines.push("    dhcp4: true");
        }
        if ($("netPreview")) $("netPreview").textContent = lines.join("\n");

        var cb = $("cidataPreviewBody");
        if (cb) {
          cb.innerHTML = st.ids.map(function (id, i) {
            var nm = nameFor(id), idx = i + 1;
            var host = previewHostname(idx, nm), ad = previewAddress(idx);
            var ifn = mode === "data_nic" ? "(data NIC)" : (iface || "—");
            var mac = mode === "data_nic" ? "(per host)" : (macForHost(id, iface) || (batchMode() ? "(lookup)" : selMac) || "—");
            var ntp = effectiveNTP(idx);
            var ntpCell = ntp.length ? ("<code>" + esc(ntp.join(", ")) + "</code>") : '<span class="muted">default</span>';
            return "<tr><td>" + idx + "</td><td>" + esc(nm) + "</td><td><code>" + esc(host) + "</code></td><td><code>" + esc(ifn) + "</code></td><td><code>" + esc(mac) + "</code></td><td>" + (ad ? ("<code>" + esc(ad) + "</code>") : "DHCP") + "</td><td>" + ntpCell + "</td></tr>";
          }).join("");
        }

        var ntp1 = effectiveNTP(1);
        var nlines;
        if (ntp1.length) {
          nlines = [
            "# cloud-init user-data (ntp section) for " + firstName,
            "ntp:",
            "  enabled: true",
            "  ntp_client: auto  # resolved to chrony or systemd-timesyncd on target rootfs",
            "  pools: []",
            "  servers:",
          ];
          ntp1.forEach(function (srv) {
            nlines.push("    - " + (srv.indexOf(":") >= 0 ? ('"' + srv + '"') : srv));
          });
          if (batchMode()) {
            var anyPinnedNTP = st.meta.some(function (m) { return !!(m && (m.provisioned_ntp || "").trim()); });
            nlines.push(anyPinnedNTP ? "# Batch: per-server provisioned_ntp overrides shown in table above" : "# Batch: same NTP servers on every host");
          }
        } else {
          var anyBatchNTP = batchMode() && st.meta.some(function (m) { return !!(m && (m.provisioned_ntp || "").trim()); });
          nlines = anyBatchNTP
            ? ["# No form NTP servers — hosts with provisioned_ntp still receive their own ntp: block (see table above)"]
            : ["# (empty — NTP left unchanged; cloud-init ntp: block omitted)"];
        }
        if ($("ntpPreview")) $("ntpPreview").textContent = nlines.join("\n");

        var extra = grubExtraValue();
        var glines = [
          "Existing (from image):  <resolved on target during provision>",
          "Appended (admin):       " + (extra || "(none)"),
          "Final:                  <image GRUB_CMDLINE_LINUX_DEFAULT>" + (extra ? (" " + extra) : ""),
        ];
        if (batchMode()) glines.push("Batch: same append on every host");
        if (!extra) glines.push("(empty — GRUB cmdline left unchanged)");
        if ($("grubPreview")) $("grubPreview").textContent = glines.join("\n");
      }

      function paintProvisionEnabled() {
        if (!mounted) return;
        var batchOk = true;
        if (batchMode()) {
          var ok = st.meta.length > 0 && st.meta.every(function (m) { return m.ok && (m.batch_fingerprint || m.fingerprint); });
          var fp = st.meta[0] && (st.meta[0].batch_fingerprint || st.meta[0].fingerprint);
          var same = st.meta.every(function (m) { return (m.batch_fingerprint || m.fingerprint) === fp; });
          batchOk = ok && same;
        }
        var img = (st.form.imageURL || "").trim() || st.form.imagePath;
        var disk = st.form.targetDisk;
        var user = (st.form.ciUser || "").trim();
        var pass = st.form.ciPass || "";
        var netOk = st.form.nicSelect === "data_nic" ? true : !!st.form.netIface;
        if (st.form.netMode === "static") {
          var allPinned = st.meta.length > 0 && st.meta.every(function (m) { return !!(m.provisioned_ip_cidr || "").trim(); });
          if (!allPinned) {
            var cidr = (st.form.netCIDR || "").trim();
            netOk = netOk && !!cidr && (!batchMode() || cidr.indexOf("{n") >= 0);
          }
        }
        var ready = batchOk && !!(img && disk && user && pass && netOk);
        if ($("btnProvision")) $("btnProvision").disabled = st.busy || !ready;
        if ($("btnPreflight")) $("btnPreflight").disabled = st.busy || !ready;
        paintBootHint();
        paintPreviews();
      }

      function paintTargetsLine() {
        if (!mounted) return;
        var parts = st.meta.map(function (m) { return m.name + (m.mode ? " (" + m.mode + ")" : "") + (m.data_ip ? " @" + m.data_ip : ""); });
        var ok = st.meta.every(function (m) { return m.ok && (m.batch_fingerprint || m.fingerprint); });
        var fp = st.meta[0] && (st.meta[0].batch_fingerprint || st.meta[0].fingerprint);
        var same = !batchMode() || st.meta.every(function (m) { return (m.batch_fingerprint || m.fingerprint) === fp; });
        var mode = batchMode() ? ((ok && same) ? " · <b>batch ready</b> (identical HDD layouts)" : " · <b>batch blocked</b>") : "";
        if ($("targetsLine")) $("targetsLine").innerHTML = "<b>" + st.ids.length + "</b> target" + (st.ids.length > 1 ? "s" : "") + ": " + esc(parts.join(" · ")) + mode;
        var inst = $("installedCaution");
        if (inst) {
          var names = Installed.installedNamesFromMeta(st.meta);
          inst.hidden = !names.length;
          inst.textContent = names.length ? ('CAUTION: labeled "installed" — ' + names.join(", ") + ". Deploying again will overwrite disks on a provisioned OS.") : "";
        }
        if ($("linkStorage")) $("linkStorage").setAttribute("href", batchMode() ? ("/storage?ids=" + st.ids.join(",")) : ("/servers/" + st.ids[0] + "/storage"));
        if ($("linkSoftRaid")) $("linkSoftRaid").setAttribute("href", batchMode() ? ("/softraid?ids=" + st.ids.join(",")) : ("/servers/" + st.ids[0] + "/softraid"));
      }

      function fillTargets(targets, liveDisks) {
        if (!mounted) return;
        var sel = $("targetDisk");
        if (!sel) return;
        var prevDev = st.form.targetDisk || sel.value;
        sel.innerHTML = "";
        var seen = {};
        function add(dev, label, meta) {
          meta = meta || {};
          var dedupe = (meta.key ? "k:" + meta.key : "") || dev || ("?" + label);
          if (seen[dedupe]) return;
          seen[dedupe] = true;
          if (dev) seen[dev] = true;
          var o = document.createElement("option");
          o.value = dev || "";
          var role = roleLabelFromTarget({ label: label }) || label || dev || "(unknown)";
          o.setAttribute("data-role", role);
          if (meta.key) o.setAttribute("data-key", meta.key);
          if (meta.source) o.setAttribute("data-source", meta.source);
          o.textContent = (batchMode() && meta.key) ? (role + (dev ? (" · (e.g. " + dev + " on first host)") : " · (no /dev yet)")) : (label || dev || "(unknown)");
          if (!dev) o.disabled = true;
          sel.appendChild(o);
        }
        (targets || []).forEach(function (t) { add(t.device, t.label || t.device, { key: t.key || "", source: t.source || "" }); });
        (liveDisks || []).forEach(function (d) { var p = d.path || ("/dev/" + d.name); if (!seen[p]) add(p, p + " · " + (d.size || "") + " · live lsblk", { source: "disk" }); });
        if (!sel.options.length) { var o = document.createElement("option"); o.value = ""; o.textContent = "— no disks —"; sel.appendChild(o); }
        var pref = (prevDev && seen[prevDev]) ? prevDev : "";
        if (!pref) (targets || []).some(function (t) { if ((t.source === "array" || t.source === "md") && t.device) { pref = t.device; return true; } return false; });
        var hint = pref || (st.meta[0] && st.meta[0].target_hint) || "";
        if (hint && seen[hint]) sel.value = hint;
        st.form.targetDisk = sel.value;
        if ($("targetDiskLabelText")) $("targetDiskLabelText").textContent = batchMode() ? "Install target (same role on every host)" : "Install target";
        paintProvisionEnabled();
      }

      function fillNICsSelect() {
        if (!mounted) return;
        var sel = $("netIface");
        if (!sel) return;
        var sampleByName = {}, nameSets = [];
        st.ids.forEach(function (id) {
          var nics = st.nicsByServer[id];
          if (!nics) return;
          var set = {};
          nics.forEach(function (n) { if (!n.name) return; set[n.name] = true; if (!sampleByName[n.name]) sampleByName[n.name] = n; });
          nameSets.push(set);
        });
        var names = [];
        if (!batchMode()) {
          names = (st.nicsByServer[st.ids[0]] || []).map(function (n) { return n.name; }).filter(Boolean);
        } else if (nameSets.length) {
          var inter = Object.keys(nameSets[0]);
          for (var i = 1; i < nameSets.length; i++) inter = inter.filter(function (nm) { return nameSets[i][nm]; });
          names = inter.length ? inter : Object.keys(nameSets[0]);
        }
        sel.innerHTML = "";
        names.forEach(function (name) {
          var sample = sampleByName[name] || {};
          var o = document.createElement("option");
          o.value = name;
          if (sample.mac) o.setAttribute("data-mac", sample.mac);
          o.textContent = name + (batchMode() ? " · (MAC per host)" : (sample.mac ? (" · " + sample.mac) : ""));
          sel.appendChild(o);
        });
        if (!sel.options.length) {
          var o = document.createElement("option"); o.value = ""; o.textContent = "— refresh NICs —"; sel.appendChild(o);
        } else if (st.form.netIface && names.indexOf(st.form.netIface) >= 0) {
          sel.value = st.form.netIface;
        } else {
          sel.selectedIndex = 0;
          st.form.netIface = sel.value;
        }
        paintProvisionEnabled();
      }

      function setLayoutBusy(on, msg) {
        st.layoutBusy = !!on;
        st.layoutBusyText = msg || "Working…";
        if (on) st.layoutInfoHTML = esc(st.layoutBusyText);
        if (!mounted) return;
        if ($("layoutBusy")) $("layoutBusy").hidden = !on;
        if ($("layoutBusyText")) $("layoutBusyText").textContent = st.layoutBusyText;
        ["btnReloadLayout", "btnPinDirect", "btnRefreshDisks", "targetDisk"].forEach(function (bid) { if ($(bid)) $(bid).disabled = !!on; });
        if (on && $("layoutInfo")) $("layoutInfo").innerHTML = st.layoutInfoHTML;
      }

      function formatLayoutInfo(lay) {
        var nArr = (lay.targets || []).filter(function (t) { return t.source === "array" || t.source === "md"; }).length;
        var missingDev = (lay.targets || []).filter(function (t) { return (t.source === "array" || t.source === "md") && !t.device; }).length;
        return "mode=<b>" + esc(lay.mode || "?") + "</b> family=<b>" + esc(lay.family || "—") + "</b>" +
          (nArr ? (" · <b>" + nArr + " array(s)</b>") : "") +
          (missingDev ? (' · <span class="error">' + missingDev + " array(s) missing /dev — click Reload layout</span>") : "") +
          " · fingerprint=<code>" + esc((lay.fingerprint || "").slice(0, 72)) + "</code>" +
          (lay.targets && lay.targets.length ? (" · " + lay.targets.length + " target(s)") : "") +
          (batchMode() ? " · batch resolves <code>/dev</code> per host" : "");
      }

      async function loadLayoutsAll() {
        if (!batchMode()) return;
        await Promise.all(st.ids.map(async function (id) {
          try {
            var j = await api("GET", "/api/servers/" + id + "/layout");
            if (j.layout) st.layoutsById[id] = j.layout;
          } catch (_e) {}
        }));
        paintTargetMap();
      }

      async function loadLayoutPrimary() {
        var id = st.ids[0];
        try {
          var j = await api("GET", "/api/servers/" + id + "/layout");
          var lay = j.layout || {};
          st.layoutsById[id] = lay;
          st.layoutInfoHTML = formatLayoutInfo(lay);
          if ($("layoutInfo")) $("layoutInfo").innerHTML = st.layoutInfoHTML;
          fillTargets(lay.targets || [], []);
          if (batchMode()) await loadLayoutsAll();
        } catch (err) {
          st.layoutInfoHTML = esc(err.message || "no layout");
          if ($("layoutInfo")) $("layoutInfo").innerHTML = st.layoutInfoHTML;
          fillTargets([], []);
          paintTargetMap();
        }
      }

      async function refreshNICs() {
        addLog("refreshing NICs on " + st.ids.length + " host(s)…");
        st.nicsByServer = Object.create(null);
        for (var i = 0; i < st.ids.length; i++) {
          var id = st.ids[i];
          try {
            var j = await api("GET", "/api/servers/" + id + "/host/nics");
            st.nicsByServer[id] = j.nics || [];
            addLog(nameFor(id) + ": " + ((j.nics || []).map(function (n) { return n.name; }).join(", ") || "(none)"));
          } catch (e) { addLog(nameFor(id) + ": " + (e.message || "nics failed"), "error"); }
        }
        st.nicsLoaded = true;
        fillNICsSelect();
      }

      async function reloadLayout() {
        if (st.layoutBusy) return;
        setLayoutBusy(true, "Reloading layout…");
        addLog("reloading storage config (rescan + persist layout)…");
        try {
          for (var i = 0; i < st.ids.length; i++) {
            var id = st.ids[i], lbl = nameFor(id);
            setLayoutBusy(true, "Reloading " + lbl + "…");
            addLog(lbl + ": starting storage config job…");
            var j = await api("GET", "/api/servers/" + id + "/storage/config");
            var cfg = j;
            if (j.job_id) {
              var job = await Jobs.pollUntilDone(j.job_id, 300000, function (jb) {
                setLayoutBusy(true, (jb.server_name || lbl) + ": " + (jb.phase || jb.status || "running") + "…");
              });
              cfg = Jobs.parseResult(job);
            }
            var arrays = cfg.arrays || [], withDev = arrays.filter(function (a) { return a.ld && a.ld.disk; }).length;
            addLog(lbl + ": " + arrays.length + " array(s), " + withDev + " with /dev", "ok");
            if (st.meta[i]) { st.meta[i].ok = true; st.meta[i].mode = "raid"; st.meta[i].family = cfg.family || st.meta[i].family; }
            var lj = await api("GET", "/api/servers/" + id + "/layout");
            if (lj.layout) {
              st.layoutsById[id] = lj.layout;
              if (st.meta[i]) {
                st.meta[i].fingerprint = lj.layout.fingerprint;
                st.meta[i].batch_fingerprint = lj.layout.batch_fingerprint || lj.layout.fingerprint || "";
                st.meta[i].mode = lj.layout.mode;
                st.meta[i].ok = !!(lj.layout.ok || lj.layout.fingerprint);
              }
              if (i === 0) {
                st.layoutInfoHTML = formatLayoutInfo(lj.layout);
                if ($("layoutInfo")) $("layoutInfo").innerHTML = st.layoutInfoHTML;
                fillTargets(lj.layout.targets || [], []);
              }
            }
          }
          paintTargetsLine();
          if (batchMode()) await loadLayoutsAll();
          paintProvisionEnabled();
          addLog("layout reload complete", "ok");
        } catch (e) {
          addLog(String(e.message || e), "error");
          st.layoutInfoHTML = '<span class="error">' + esc(String(e.message || e)) + "</span>";
          if ($("layoutInfo")) $("layoutInfo").innerHTML = st.layoutInfoHTML;
        } finally {
          setLayoutBusy(false);
        }
      }

      async function pinDirect() {
        if (st.layoutBusy) return;
        setLayoutBusy(true, "Pinning direct disks…");
        addLog("pinning direct (non-RAID) disk layout on all targets…");
        try {
          for (var i = 0; i < st.ids.length; i++) {
            var id = st.ids[i], lbl = nameFor(id);
            setLayoutBusy(true, "Pinning " + lbl + "…");
            var j = await api("POST", "/api/servers/" + id + "/layout/pin-direct");
            var lay = j.layout;
            st.layoutsById[id] = lay;
            if (st.meta[i]) {
              st.meta[i].fingerprint = lay.fingerprint;
              st.meta[i].batch_fingerprint = lay.batch_fingerprint || lay.fingerprint || "";
              st.meta[i].mode = lay.mode; st.meta[i].ok = true;
              st.meta[i].target_hint = (lay.targets && lay.targets[0] && lay.targets[0].device) || "";
            }
            addLog(lbl + ": pinned " + (lay.targets || []).length + " disk(s)", "ok");
            if (i === 0) {
              st.layoutInfoHTML = "mode=<b>direct</b> · " + (lay.targets || []).length + " disk(s) pinned";
              if ($("layoutInfo")) $("layoutInfo").innerHTML = st.layoutInfoHTML;
              fillTargets(lay.targets || [], []);
            }
          }
          paintTargetsLine();
          if (batchMode()) await loadLayoutsAll();
          paintProvisionEnabled();
          addLog("pin-direct complete", "ok");
        } catch (e) {
          addLog(String(e.message || e), "error");
        } finally { setLayoutBusy(false); }
      }

      async function refreshDisks() {
        if (st.layoutBusy) return;
        var id = st.ids[0];
        setLayoutBusy(true, "Refreshing live disks…");
        addLog("refreshing live disks on " + nameFor(id) + "…");
        try {
          var j = await api("GET", "/api/servers/" + id + "/host/disks");
          var lay = st.layoutsById[id] || {};
          try { var lj = await api("GET", "/api/servers/" + id + "/layout"); if (lj.layout) { lay = lj.layout; st.layoutsById[id] = lay; } } catch (_e) {}
          fillTargets(lay.targets || [], j.disks || []);
          addLog("disks: " + (j.disks || []).map(function (d) { return d.path || d.name; }).join(", "), "ok");
          if (batchMode()) await loadLayoutsAll();
        } catch (e) { addLog(String(e.message || e), "error"); }
        finally { setLayoutBusy(false); }
      }

      function ensureRows(ids) {
        (ids || st.ids).forEach(function (id) {
          if (!st.rowState[id]) st.rowState[id] = { name: nameFor(id), status: "idle", phase: "—", last: "", started: 0, finished: 0, jobId: "", error: "" };
        });
        paintTable();
      }

      function paintTable() {
        if (!mounted) return;
        var body = $("provBody");
        if (!body) return;
        var ids = Object.keys(st.rowState).map(Number).sort(function (a, b) { return a - b; });
        var ok = 0, fail = 0, run = 0, queued = 0, idle = 0;
        body.innerHTML = ids.map(function (id) {
          var r = st.rowState[id], s = r.status || "idle";
          if (s === "ok") ok++; else if (s === "ready") idle++; else if (s === "error") fail++; else if (s === "running") run++; else if (s === "queued") queued++; else idle++;
          var dur = r.started ? fmtDur((r.finished || Date.now()) - r.started) : "—";
          return '<tr class="st-' + esc(s) + '"><td>' + esc(r.name) + "</td><td>" + esc(r.phase || "—") + '</td><td><span class="pill st-' + esc(s) + '">' + esc(s) + "</span></td><td>" + esc(dur) + '</td><td class="last-line">' + esc(r.last || r.error || "—") + "</td></tr>";
        }).join("");
        var parts = ["<b>" + ids.length + "</b> host(s)"];
        if (run) parts.push(run + " running");
        if (queued) parts.push(queued + " queued");
        if (ok) parts.push(ok + " ok");
        if (fail) parts.push(fail + " failed");
        if (idle && !run && !queued) parts.push("idle");
        if ($("batchSummary")) $("batchSummary").innerHTML = parts.join(" · ");
        if ($("btnRetryFailed")) $("btnRetryFailed").disabled = st.busy || fail === 0;
      }

      function buildBody(ids, opts) {
        opts = opts || {};
        var selEl = $("netIface"), selOpt = selEl && selEl.options[selEl.selectedIndex];
        var selMac = selOpt ? (selOpt.getAttribute("data-mac") || "").trim() : "";
        var ns = st.form.nicSelect || "by_name";
        var hostPat = (st.form.ciHost || "").trim() || (batchMode() ? "{name}" : "");
        return {
          ids: ids,
          image_path: (st.form.imageURL || "").trim() ? "" : st.form.imagePath,
          image_url: (st.form.imageURL || "").trim(),
          target_disk: st.form.targetDisk,
          set_boot_hdd: !!st.form.optBootHDD,
          reboot: !!st.form.optReboot,
          nic_select: ns,
          reuse_image: !!opts.reuse_image,
          cidata: {
            username: (st.form.ciUser || "").trim(),
            password: st.form.ciPass || "",
            hostname: hostPat,
            network_mode: st.form.netMode || "dhcp",
            interface: ns === "data_nic" ? "" : (st.form.netIface || ""),
            mac: (ns === "data_nic" || batchMode()) ? "" : selMac,
            address_cidr: (st.form.netCIDR || "").trim(),
            gateway: (st.form.netGW || "").trim(),
            dns: (st.form.netDNS || "").split(",").map(function (s) { return s.trim(); }).filter(Boolean),
            ntp_servers: parseNTPText(st.form.ntpServers),
            grub_cmdline_extra: grubExtraValue(),
          },
        };
      }

      async function pollProvJob(jobId, serverId, name, okLabel) {
        okLabel = okLabel || "provision OK";
        var seen = 0;
        ensureRows([serverId]);
        st.rowState[serverId].jobId = jobId;
        st.rowState[serverId].name = name || st.rowState[serverId].name;
        st.rowState[serverId].started = Date.now();
        st.rowState[serverId].finished = 0;
        for (;;) {
          var j;
          try { j = await api("GET", "/api/jobs/" + encodeURIComponent(jobId)); }
          catch (_e) {
            st.rowState[serverId].status = "error"; st.rowState[serverId].phase = "error";
            st.rowState[serverId].last = "poll failed"; st.rowState[serverId].finished = Date.now();
            paintTable(); addLog(name + ": poll failed", "error"); return false;
          }
          var job = j.job || {}, lines = job.log || [];
          Jobs.remember(job);
          st.rowState[serverId].status = job.status || st.rowState[serverId].status;
          st.rowState[serverId].phase = job.phase || st.rowState[serverId].phase;
          if (job.progress) st.rowState[serverId].last = formatJobLast(job.progress);
          else if (lines.length) st.rowState[serverId].last = formatJobLast(lines[lines.length - 1]);
          for (; seen < lines.length; seen++) {
            var raw = lines[seen], cls = "";
            if (/\[error\]|ERROR:|WARN:|EFIBOOT_SKIP/i.test(raw)) cls = "error";
            else if (/WRITE_OK|CIDATA_OK|NTP_OK|NTP_CLIENT_DETECTED=|NTP_CLIENT_APPLIED=|GPT_OK|REIDENTIFY_OK|EFIBOOT_OK|GRUB_CMDLINE_OK|GRUB_UPDATE_OK|GRUB_CMDLINE_FINAL=|finished OK|preflight OK/i.test(raw)) cls = "ok";
            var dm = raw.match(/DOWNLOAD_PROGRESS\s+pct=(\d+)/);
            if (dm) {
              var pct = parseInt(dm[1], 10);
              if (pct === 0 || pct === 100 || pct % 25 === 0) addLog(name + " download " + pct + "%", cls);
              continue;
            }
            addLog(name + " " + raw, cls);
          }
          paintTable();
          if (job.status === "ok") {
            st.rowState[serverId].status = "ok"; st.rowState[serverId].phase = "done";
            st.rowState[serverId].finished = Date.now(); st.rowState[serverId].last = okLabel;
            paintTable(); addLog(name + ": " + okLabel, "ok"); return true;
          }
          if (job.status === "error" || job.status === "cancelled") {
            st.rowState[serverId].status = "error"; st.rowState[serverId].phase = "error";
            st.rowState[serverId].finished = Date.now(); st.rowState[serverId].error = job.error || "";
            st.rowState[serverId].last = (job.error || "error").split("\n")[0];
            paintTable();
            if (job.error) String(job.error).split("\n").forEach(function (l) { if (l.trim()) addLog(name + ": " + l, "error"); });
            return false;
          }
          await sleep(1200);
        }
      }

      async function pollAll(jobs, okLabel) {
        Jobs.trackMany(jobs || []);
        var results = await Promise.all((jobs || []).map(function (jb) {
          var id = jb.server_id, nm = jb.server_name || nameFor(id);
          if (st.rowState[id]) { st.rowState[id].status = "queued"; st.rowState[id].phase = "queued"; st.rowState[id].last = "queued"; }
          return pollProvJob(jb.job_id, id, nm, okLabel);
        }));
        paintTable();
        return results.every(Boolean);
      }

      async function runPreflight() {
        var body = buildBody(st.ids); body.preflight_only = true;
        ensureRows(st.ids);
        st.ids.forEach(function (id) {
          st.rowState[id].status = "queued"; st.rowState[id].phase = "preflight"; st.rowState[id].last = "queued…";
          st.rowState[id].started = Date.now(); st.rowState[id].finished = 0; st.rowState[id].error = "";
        });
        st.busy = true; paintTable(); paintProvisionEnabled();
        addLog("preflight on " + st.ids.length + " host(s)…");
        try {
          var j = await api("POST", "/api/provision", body);
          if (j.executors) addLog("executors=" + j.executors);
          var allOk = await pollAll(j.jobs || [], "preflight OK");
          addLog(allOk ? "preflight passed on all hosts" : "preflight failed on some host(s)", allOk ? "ok" : "error");
        } catch (err) {
          addLog(err.message || "preflight failed", "error");
          st.ids.forEach(function (id) {
            if (st.rowState[id]) { st.rowState[id].status = "error"; st.rowState[id].phase = "error"; st.rowState[id].last = err.message || "failed"; st.rowState[id].finished = Date.now(); }
          });
        } finally { st.busy = false; paintTable(); paintProvisionEnabled(); }
      }

      async function startProvision(ids, opts) {
        opts = opts || {}; ids = (ids && ids.length) ? ids : st.ids;
        var body = buildBody(ids, opts);
        var bootNote = body.set_boot_hdd ? ("\nBMC boot override → Disabled (efibootmgr BootOrder for " + body.target_disk + ")") : "";
        var reuseNote = body.reuse_image ? "\nRetry mode: if the image checksum already matches on disk, skip rewrite and re-do GPT/cidata/boot only." : "\nThis destroys existing data on that disk.";
        if (!window.confirm((body.reuse_image ? "Retry provision" : "Raw-write cloud image") + " to " + body.target_disk + " on " + ids.length + " server(s)?" + bootNote + "\nPreflight runs first; no write starts if any host fails." + reuseNote)) return;
        var targetMeta = st.meta.filter(function (m) { return ids.some(function (id) { return String(id) === String(m.id); }); });
        if (!Installed.confirmDestructive(Installed.installedNamesFromMeta(targetMeta), "Deploy OS / overwrite disk")) return;
        ensureRows(ids);
        ids.forEach(function (id) {
          st.rowState[id].status = "queued"; st.rowState[id].phase = "preflight"; st.rowState[id].last = "preflight gate…";
          st.rowState[id].started = Date.now(); st.rowState[id].finished = 0; st.rowState[id].error = ""; st.rowState[id].jobId = "";
        });
        st.busy = true; paintTable(); paintProvisionEnabled();
        addLog("starting provision on " + ids.length + " host(s)…");
        try {
          var j = await api("POST", "/api/provision", body, { returnBodyOnError: true });
          if (j.preflight) {
            j.preflight.forEach(function (p) {
              ensureRows([p.server_id]);
              var r = st.rowState[p.server_id];
              r.status = p.ok ? "ready" : "error"; r.phase = "preflight";
              r.last = p.ok ? "preflight OK" : (p.error || "preflight failed");
              r.error = p.ok ? "" : (p.error || ""); r.finished = Date.now();
              if (!p.ok) addLog((p.server_name || p.server_id) + ": " + (p.error || "preflight failed"), "error");
              else addLog((p.server_name || p.server_id) + ": preflight OK", "ok");
            });
            paintTable();
          }
          if (j.ok === false || !j.jobs) {
            addLog(j.error || "provision blocked", "error");
            ids.forEach(function (id) {
              if (st.rowState[id] && st.rowState[id].status !== "error") {
                st.rowState[id].status = "error"; st.rowState[id].phase = "blocked";
                st.rowState[id].last = j.error || "blocked"; st.rowState[id].finished = Date.now();
              }
            });
            return;
          }
          if (j.image_url) addLog("image_url=" + j.image_url);
          if (j.executors) addLog("executors=" + j.executors + " (write concurrency)");
          var allOk = await pollAll(j.jobs || []);
          addLog(allOk ? "all jobs finished OK" : "finished with errors", allOk ? "ok" : "error");
        } catch (err) {
          addLog(err.message || "provision failed", "error");
        } finally { st.busy = false; paintTable(); paintProvisionEnabled(); }
      }

      function renderShell() {
        var f = st.form;
        var mediaOpts = '<option value="">— select —</option>' + (st.mediaFiles || []).map(function (mf) {
          return '<option value="' + esc(mf.path) + '" data-url="' + esc(mf.url || "") + '"' + (f.imagePath === mf.path ? " selected" : "") + ">" + esc(mf.path + " (" + mf.size_human + ")") + "</option>";
        }).join("");
        container.innerHTML =
          '<section id="deploy-page" class="wide">' +
            '<p id="copper-page-busy" class="flash" hidden></p>' +
            '<div class="row"><div><h1>Deploy OS</h1><p class="muted" id="targetsLine">Loading…</p></div>' +
              '<div class="actions"><a class="btn ghost" href="/" data-copper-nav>Servers</a><a class="btn ghost" id="linkStorage" href="#" data-copper-nav>Storage</a><a class="btn ghost" id="linkSoftRaid" href="#" data-copper-nav>Soft RAID</a></div></div>' +
            (st.mediaError ? '<p class="error">Data media: ' + esc(st.mediaError) + "</p>" : "") +
            (st.mediaNote ? '<p class="flash">' + esc(st.mediaNote) + "</p>" : "") +
            '<p class="error" id="installedCaution" hidden></p>' +
            '<div class="panel stack"><h2>1. Cloud image</h2>' +
              '<p class="muted">Files from the control-plane data media folder' + (st.mediaBaseURL ? (" (<code>" + esc(st.mediaBaseURL) + "</code>)") : "") + ". Ubuntu cloud images only for now.</p>" +
              '<label>Image file<select id="imagePath">' + mediaOpts + "</select></label>" +
              '<label>Or image URL (override)<input id="imageURL" type="url" value="' + esc(f.imageURL) + '" placeholder="http://…/ubuntu-xx.xx-server-cloudimg-amd64.img" spellcheck="false"></label>' +
            "</div>" +
            '<div class="panel stack"><h2>2. Target disk + BMC boot</h2>' +
              '<p class="muted">Pick a <strong>layout role</strong> (e.g. Array A · LD 1), not a shared letter. Each host’s live <code>/dev/sdX</code> for that role is resolved by WWN / Unique ID and shown below.</p>' +
              '<div id="layoutInfo" class="muted">' + st.layoutInfoHTML + "</div>" +
              '<label id="targetDiskLabel"><span id="targetDiskLabelText">Install target</span><select id="targetDisk"></select></label>' +
              '<div id="targetMapPanel" class="target-map" hidden><div id="targetMapSummary" class="target-map-summary muted"></div><div class="table-wrap target-map-wrap"><table class="prov-status"><thead><tr><th>#</th><th>Server</th><th>This host’s device</th><th></th></tr></thead><tbody id="targetMapBody"></tbody></table></div></div>' +
              '<p class="muted" id="bootOrderHint">Select a target to see boot plan.</p>' +
              '<label class="check"><input type="checkbox" id="optBootHDD"' + (f.optBootHDD ? " checked" : "") + "> After write: clear BMC boot override (<b>Disabled</b>) so <code>efibootmgr</code> BootOrder wins</label>" +
              '<div class="actions layout-actions"><button type="button" class="btn ghost" id="btnReloadLayout">Reload layout from Storage</button><button type="button" class="btn ghost" id="btnPinDirect">Pin direct disks (no RAID)</button><button type="button" class="btn ghost" id="btnRefreshDisks">Refresh live disks</button>' +
                '<span id="layoutBusy" class="layout-busy"' + (st.layoutBusy ? "" : " hidden") + ' aria-live="polite"><svg class="layout-spinner" viewBox="0 0 24 24" width="16" height="16"><circle cx="12" cy="12" r="9" fill="none" stroke="currentColor" stroke-width="2" opacity="0.25"/><circle class="layout-arc" cx="12" cy="12" r="9" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-dasharray="40 60"/></svg><span id="layoutBusyText">' + esc(st.layoutBusyText || "Working…") + "</span></span></div>" +
            "</div>" +
            '<div class="panel stack"><h2>3. cloud-init (cidata)</h2>' +
              '<p class="muted">Written into the installed root filesystem as NoCloud seed plus a netplan drop-in. Per-server <code>provisioned_*</code> inventory fields win over these form values when set.</p>' +
              '<ul class="muted cidata-paths"><li><code>/var/lib/cloud/seed/nocloud/user-data</code> — users / hostname / optional NTP (auto-detects <code>chrony</code> or <code>systemd-timesyncd</code>)</li><li><code>/var/lib/cloud/seed/nocloud/meta-data</code> — instance-id</li><li><code>/var/lib/cloud/seed/nocloud/network-config</code> — netplan v2 (cloud-init NoCloud)</li><li><code>/etc/netplan/99-copper.yaml</code> — same network config (hard fallback)</li></ul>' +
              '<pre id="netPreview" class="console net-preview" aria-live="polite"></pre>' +
              '<label>Username<input id="ciUser" type="text" autocomplete="username" placeholder="ubuntu" value="' + esc(f.ciUser) + '"></label>' +
              '<label>Password<input id="ciPass" type="password" autocomplete="new-password" value="' + esc(f.ciPass) + '"></label>' +
              '<label id="ciHostLabel">' + (batchMode() ? "Hostname pattern " : "Hostname ") + '<input id="ciHost" type="text" value="' + esc(f.ciHost) + '" placeholder="' + (batchMode() ? "{name}" : "optional") + '" spellcheck="false"></label>' +
              '<p class="muted" id="ciHostHint"' + (batchMode() ? "" : " hidden") + ">Patterns: <code>{name}</code> inventory name · <code>{n}</code> / <code>{nn}</code> index · <code>{n+10}</code> offset. Example: <code>node-{nn}</code></p>" +
              '<label>Network mode<select id="netMode"><option value="dhcp"' + (f.netMode !== "static" ? " selected" : "") + '>DHCP</option><option value="static"' + (f.netMode === "static" ? " selected" : "") + ">Static IP</option></select></label>" +
              '<fieldset class="nic-select"><legend>NIC selection</legend>' +
                '<label class="check"><input type="radio" name="nicSelect" value="by_name"' + (f.nicSelect !== "data_nic" ? " checked" : "") + "> Same interface name on every host (MAC looked up per host)</label>" +
                '<label class="check"><input type="radio" name="nicSelect" value="data_nic"' + (f.nicSelect === "data_nic" ? " checked" : "") + "> Each host’s Data DHCP NIC (MAC from lease / inventory)</label>" +
              "</fieldset>" +
              '<label id="netIfaceLabel"' + (f.nicSelect === "data_nic" ? " hidden" : "") + '>Interface<select id="netIface"></select></label>' +
              '<p class="muted" id="netIfaceHint"' + (f.nicSelect !== "data_nic" ? " hidden" : "") + ">Each host uses the NIC tied to its Data DHCP lease; MAC is resolved server-side.</p>" +
              '<div id="staticFields" class="stack"' + (f.netMode !== "static" ? " hidden" : "") + ">" +
                '<label id="netCIDRLabel">' + (batchMode() ? "Address pattern (CIDR) " : "Address (CIDR) ") + '<input id="netCIDR" type="text" value="' + esc(f.netCIDR) + '" placeholder="' + (batchMode() ? "10.0.0.{n+10}/24" : "10.0.0.20/24") + '" spellcheck="false"></label>' +
                '<p class="muted" id="netCIDRHint"' + (batchMode() ? "" : " hidden") + ">Batch needs an index pattern, e.g. <code>10.0.0.{n+10}/24</code> → first host <code>10.0.0.11/24</code>.</p>" +
                '<label>Gateway<input id="netGW" type="text" value="' + esc(f.netGW) + '" placeholder="10.0.0.1" spellcheck="false"></label>' +
                '<label>DNS (comma-separated)<input id="netDNS" type="text" value="' + esc(f.netDNS) + '" placeholder="1.1.1.1,8.8.8.8" spellcheck="false"></label>' +
              "</div>" +
              '<div class="actions"><button type="button" class="btn ghost" id="btnRefreshNICs">Refresh NICs</button></div>' +
              '<div class="table-wrap" id="cidataPreviewWrap"><table class="prov-status"><thead><tr><th>#</th><th>Server</th><th>Hostname</th><th>Interface</th><th>MAC</th><th>Address</th><th>NTP</th></tr></thead><tbody id="cidataPreviewBody"></tbody></table></div>' +
              '<label>NTP servers (optional, one per line)<textarea id="ciNTP" rows="3" spellcheck="false" placeholder="10.0.0.10&#10;10.0.0.11&#10;ntp.corp.local">' + esc(f.ntpServers) + "</textarea></label>" +
              '<p class="muted">Optional. Accepts multiple lines (or comma-separated IPs/hostnames); blank lines and <code>#</code> comments are ignored. Works for both DHCP and Static IP. During inject, Copper detects whether the image uses <code>chrony</code> or <code>systemd-timesyncd</code> and logs the final cloud-init NTP config. Leave empty to keep image defaults.</p>' +
              '<pre id="ntpPreview" class="console net-preview" aria-live="polite"></pre>' +
              '<label>Extra GRUB kernel parameters (optional)<textarea id="grubExtra" rows="2" spellcheck="false" placeholder="console=ttyS0,115200n8 intel_iommu=on">' + esc(f.grubExtra) + "</textarea></label>" +
              '<p class="muted">Appended to the cloud image’s existing <code>GRUB_CMDLINE_LINUX_DEFAULT</code> (never replaces). Same value for every host in a batch.</p>' +
              '<pre id="grubPreview" class="console net-preview" aria-live="polite"></pre>' +
            "</div>" +
            '<div class="panel stack"><h2>4. Provision</h2>' +
              '<label class="check"><input type="checkbox" id="optReboot"' + (f.optReboot ? " checked" : "") + "> After write: reboot (ForceRestart)</label>" +
              '<p class="muted" id="batchSummary">Ready.</p>' +
              '<div class="actions"><button type="button" class="btn ghost" id="btnPreflight" disabled>Preflight all</button><button type="button" class="btn" id="btnProvision" disabled>Start provision</button><button type="button" class="btn ghost" id="btnRetryFailed" disabled>Retry failed</button></div>' +
              '<div class="table-wrap"><table class="prov-status"><thead><tr><th>Server</th><th>Phase</th><th>Status</th><th>Duration</th><th>Last line</th></tr></thead><tbody id="provBody"></tbody></table></div>' +
              '<pre id="provLog" class="console" aria-live="polite"></pre>' +
            "</div>" +
          "</section>";

        function bindField(id, prop, isCheck) {
          var el = $(id);
          if (!el) return;
          var handler = function () {
            st.form[prop] = isCheck ? el.checked : el.value;
            if (prop === "netMode") $("staticFields").hidden = st.form.netMode !== "static";
            paintProvisionEnabled();
          };
          el.addEventListener("input", handler);
          el.addEventListener("change", handler);
        }
        bindField("imagePath", "imagePath"); bindField("imageURL", "imageURL");
        bindField("targetDisk", "targetDisk"); bindField("optBootHDD", "optBootHDD", true); bindField("optReboot", "optReboot", true);
        bindField("ciUser", "ciUser"); bindField("ciPass", "ciPass"); bindField("ciHost", "ciHost");
        bindField("netMode", "netMode"); bindField("netIface", "netIface");
        bindField("netCIDR", "netCIDR"); bindField("netGW", "netGW"); bindField("netDNS", "netDNS");
        bindField("ciNTP", "ntpServers");
        bindField("grubExtra", "grubExtra");
        container.querySelectorAll('input[name="nicSelect"]').forEach(function (r) {
          r.addEventListener("change", function () {
            if (!r.checked) return;
            st.form.nicSelect = r.value;
            var dm = r.value === "data_nic";
            $("netIfaceLabel").hidden = dm; $("netIfaceHint").hidden = !dm;
            paintProvisionEnabled();
          });
        });
        $("btnRefreshDisks").addEventListener("click", refreshDisks);
        $("btnRefreshNICs").addEventListener("click", refreshNICs);
        $("btnPinDirect").addEventListener("click", pinDirect);
        $("btnReloadLayout").addEventListener("click", reloadLayout);
        $("btnProvision").addEventListener("click", function () { startProvision(st.ids); });
        $("btnPreflight").addEventListener("click", runPreflight);
        $("btnRetryFailed").addEventListener("click", function () {
          var failed = Object.keys(st.rowState).map(Number).filter(function (id) { return st.rowState[id] && st.rowState[id].status === "error"; });
          if (failed.length) startProvision(failed, { reuse_image: true });
        });
      }

      BusyBar.setPageServerIdsProvider(function () { return st.ids; });

      (async function () {
        if (isFreshTargetSet || !st.meta.length) {
          try {
            var url = st.ids.length === 1 ? ("/api/servers/" + st.ids[0] + "/deploy/meta") : ("/api/deploy/meta?ids=" + st.ids.join(","));
            var m = await api("GET", url);
            st.ids = m.ids || st.ids;
            st.meta = m.meta || [];
            st.mediaFiles = m.media_files || [];
            st.mediaBaseURL = m.media_base_url || "";
            st.mediaNote = m.media_note || "";
            st.mediaError = m.media_error || "";
            if (batchMode() && !st.form.ciHost) st.form.ciHost = "{name}";
            if (!batchMode() && st.meta[0]) {
              var m0 = st.meta[0];
              if (m0.provisioned_hostname && !st.form.ciHost) st.form.ciHost = m0.provisioned_hostname;
              if (m0.provisioned_ip_cidr) { st.form.netMode = "static"; if (!st.form.netCIDR) st.form.netCIDR = m0.provisioned_ip_cidr; }
              if (m0.provisioned_gw && !st.form.netGW) st.form.netGW = m0.provisioned_gw;
              if (m0.provisioned_dns && !st.form.netDNS) st.form.netDNS = m0.provisioned_dns;
              if (m0.provisioned_ntp && !st.form.ntpServers) st.form.ntpServers = parseNTPText(m0.provisioned_ntp).join("\n");
            }
          } catch (err) {
            if (err && err.status !== 401) Store.setBanner("", err.message || String(err));
            return;
          }
        }
        if (!mounted) return;
        document.title = "Deploy OS · " + ((st.meta[0] && st.meta[0].name) || st.ids[0]) + " · copper control plane";
        renderShell();
        BusyBar.paint();
        paintTargetsLine();
        ensureRows(st.ids);
        paintProvLog();
        if (st.layoutsById[st.ids[0]]) {
          fillTargets(st.layoutsById[st.ids[0]].targets || [], []);
          fillNICsSelect();
        } else {
          await loadLayoutPrimary();
          if (!st.nicsLoaded) await refreshNICs();
          else fillNICsSelect();
        }
      })();

      return function unmount() {
        mounted = false;
        BusyBar.setPageServerIdsProvider(null);
      };
    }

    return { mount: mount };
  })();


  // =========================================================================
  // 10. VIEWS — PART C: OOB DHCP, Data DHCP, Jobs, Activity, Settings
  // =========================================================================

  // Reusable live activity console backed by a Store slice (preserves lines + cursor across views)
  function startActivityPoller(opts) {
    var st = opts.state;
    var baseURL = opts.baseURL;
    var getComponent = opts.getComponent || function () { return ""; };
    var getConsoleEl = opts.getConsoleEl;
    var getStatusEl = opts.getStatusEl;
    var pollMs = opts.pollMs || 2000;
    var dead = false;
    var timer = null;

    function paint() {
      var el = getConsoleEl();
      if (el) {
        el.innerHTML = (st.activityLines || st.lines || []).map(function (ev) {
          return '<div class="activity-line level-' + esc(ev.level || "info") + '">' + esc(ev.text) + "</div>";
        }).join("");
        el.scrollTop = el.scrollHeight;
      }
      var sEl = getStatusEl();
      if (sEl) {
        sEl.textContent = st.activityStatus != null ? st.activityStatus : st.status;
        sEl.classList.toggle("is-error", !!(st.activityErr != null ? st.activityErr : st.statusErr));
      }
    }

    function setStat(text, isErr) {
      if ("activityStatus" in st) { st.activityStatus = text; st.activityErr = !!isErr; }
      else { st.status = text; st.statusErr = !!isErr; }
      var sEl = getStatusEl();
      if (sEl) { sEl.textContent = text; sEl.classList.toggle("is-error", !!isErr); }
    }

    function poll() {
      if (dead || !Store.state.session.authed) return;
      var since = ("activitySince" in st) ? st.activitySince : st.since;
      var c = getComponent();
      var q = (since === 0 ? "since=0&limit=100" : ("since=" + encodeURIComponent(String(since)) + "&limit=200")) +
        (c ? ("&component=" + encodeURIComponent(c)) : "");
      api("GET", baseURL + "?" + q)
        .then(function (body) {
          if (dead) return;
          var events = body.events || [];
          var arr = ("activityLines" in st) ? st.activityLines : st.lines;
          if (since === 0 && events.length) arr.length = 0;
          events.forEach(function (ev) {
            var t = ev.time ? String(ev.time).replace("T", " ").replace("Z", "Z") : "";
            arr.push({ text: t + "  [" + (ev.component || "?") + "]  " + (ev.message || ""), level: ev.level || "info" });
          });
          if (arr.length > 500) arr.splice(0, arr.length - 500);
          var next = since;
          if (typeof body.next_since === "number" && body.next_since > next) next = body.next_since;
          else if (events.length) next = events[events.length - 1].id;
          if ("activitySince" in st) st.activitySince = next; else st.since = next;
          setStat("live · last id " + next, false);
          paint();
        })
        .catch(function (err) {
          if (dead) return;
          setStat(err && err.message ? err.message : String(err), true);
        });
    }

    paint();
    poll();
    timer = setInterval(poll, pollMs);
    return {
      reload: function () {
        if ("activitySince" in st) { st.activitySince = 0; st.activityLines.length = 0; }
        else { st.since = 0; st.lines.length = 0; }
        setStat("reloading…", false);
        paint();
        poll();
      },
      clear: function () {
        if ("activityLines" in st) st.activityLines.length = 0; else st.lines.length = 0;
        paint();
      },
      stop: function () { dead = true; if (timer) { clearInterval(timer); timer = null; } },
    };
  }

  // --- OOB DHCP VIEW ---
  var OOBDHCPView = {
    mount: function (container) {
      document.title = "OOB DHCP · copper control plane";
      var st = Store.state.dhcpOOB;
      var mounted = true;
      var poller = null;

      function draftFromData(d) {
        var cfg = d.dhcp || {};
        var selected = {};
        (d.known_macs || []).forEach(function (k) { if (k.selected) selected[k.mac] = true; });
        return {
          enabled: !!cfg.enabled,
          interface: cfg.interface || "",
          listen: cfg.listen || "0.0.0.0:67",
          server_ip: cfg.server_ip || "",
          subnet: cfg.subnet || "",
          range_start: cfg.range_start || "",
          range_end: cfg.range_end || "",
          gateway: cfg.gateway || "",
          dns: d.dns_joined || "",
          lease_time: cfg.lease_time || "1h",
          allow_all: !!cfg.allow_all,
          selectedKnown: selected,
          allow_macs_extra: d.allow_macs_text || "",
          deny_macs: d.deny_macs_text || "",
          reservations: d.reservations_text || "",
        };
      }

      function applyResponse(data) {
        st.loaded = true;
        st.data = data;
        st.draft = draftFromData(data);
        st.dirty = false;
        if (mounted) render();
      }

      function buildBody() {
        var dr = st.draft;
        return {
          enabled: !!dr.enabled,
          interface: dr.interface,
          listen: dr.listen,
          server_ip: dr.server_ip,
          subnet: dr.subnet,
          range_start: dr.range_start,
          range_end: dr.range_end,
          gateway: dr.gateway,
          dns: dr.dns,
          lease_time: dr.lease_time,
          allow_all: !!dr.allow_all,
          allow_mac_known: Object.keys(dr.selectedKnown).filter(function (m) { return dr.selectedKnown[m]; }),
          allow_macs_extra: dr.allow_macs_extra,
          deny_macs: dr.deny_macs,
          reservations: dr.reservations,
        };
      }

      function syncSelectAll() {
        var master = $("oob-mac-select-all");
        var list = (st.data && st.data.known_macs) || [];
        if (!master) return;
        var checked = list.filter(function (k) { return st.draft.selectedKnown[k.mac]; }).length;
        master.checked = list.length > 0 && checked === list.length;
        master.indeterminate = checked > 0 && checked < list.length;
      }

      function render() {
        if (!mounted) return;
        if (!st.loaded || !st.data || !st.draft) {
          container.innerHTML = "<section><h1>OOB DHCP</h1><p class=\"muted\">Loading…</p></section>";
          return;
        }
        var d = st.data, dr = st.draft;
        var roleBanner = !d.dhcp_role
          ? '<p class="error">Agent DHCP role is <strong>not</strong> enabled' + (d.agent_error ? (" (" + esc(d.agent_error) + ")") : " — restart <code>copper_bmc</code> and answer yes to the DHCP role prompt") + ".</p>"
          : '<p class="flash">Agent DHCP role is enabled. Running: <strong>' + (d.dhcp_running ? "yes" : "no") + "</strong>. After a BMC restart the agent restores its last config automatically; if DHCP is still down, this control plane re-pushes the saved policy on its own.</p>";
        var knownHTML = (d.known_macs && d.known_macs.length)
          ? '<label class="check mac-select-all"><input type="checkbox" id="oob-mac-select-all"><span>Select all</span></label><div class="mac-list">' +
              d.known_macs.map(function (k) {
                return '<label class="check"><input type="checkbox" class="oob-known-cb" value="' + esc(k.mac) + '"' + (dr.selectedKnown[k.mac] ? " checked" : "") + "><span>" + esc(k.name) + " — <code>" + esc(k.mac) + "</code></span></label>";
              }).join("") + "</div>"
          : '<p class="muted">No inventory servers have a MAC yet. Add MACs on the Servers pages.</p>';
        var leasesHTML = (d.leases && d.leases.length)
          ? "<table><thead><tr><th>MAC</th><th>IP</th><th>Expires</th><th></th></tr></thead><tbody>" +
              d.leases.map(function (l) {
                return "<tr><td><code>" + esc(l.mac) + "</code></td><td><code>" + esc(l.ip) + "</code></td><td>" + (l.expires_at ? esc(l.expires_at) : "—") + "</td><td>" + (l.reserved ? '<span class="badge badge-bound">reserved</span>' : "") + "</td></tr>";
              }).join("") + "</tbody></table>"
          : '<p class="muted">No active leases reported by the agent yet.</p>';

        container.innerHTML =
          '<section class="row"><div><h1>OOB DHCP</h1><p class="muted">OOB/BMC-plane addressing only — policy is pushed to <code>copper_bmc</code>, which hands BMCs an IP on the management network. PXE next-server / boot-file live on <a href="/dhcp/data" data-copper-nav>Data DHCP</a>.</p></div>' +
            '<div class="actions"><button type="button" class="btn" id="btn-oob-sync">Sync from agent</button></div></section>' +
          roleBanner +
          (d.agent_watch_note ? '<p class="flash">' + esc(d.agent_watch_note) + "</p>" : "") +
          '<form id="oob-dhcp-form" class="stack narrow">' +
            '<label class="check"><input type="checkbox" data-oob="enabled"' + (dr.enabled ? " checked" : "") + "> Serve DHCP with this config</label>" +
            '<label>Interface (NIC name, optional)<input data-oob="interface" value="' + esc(dr.interface) + '" placeholder="eth0"></label>' +
            '<label>Listen<input data-oob="listen" value="' + esc(dr.listen) + '" placeholder="0.0.0.0:67"></label>' +
            '<label>Server IP (DHCP identifier)<input data-oob="server_ip" value="' + esc(dr.server_ip) + '" required placeholder="192.168.10.2"></label>' +
            '<label>Subnet (CIDR)<input data-oob="subnet" value="' + esc(dr.subnet) + '" required placeholder="192.168.10.0/24"></label>' +
            '<label>Pool start<input data-oob="range_start" value="' + esc(dr.range_start) + '" required placeholder="192.168.10.100"></label>' +
            '<label>Pool end<input data-oob="range_end" value="' + esc(dr.range_end) + '" required placeholder="192.168.10.120"></label>' +
            '<label>Gateway<input data-oob="gateway" value="' + esc(dr.gateway) + '" placeholder="192.168.10.1"></label>' +
            '<label>DNS (comma-separated)<input data-oob="dns" value="' + esc(dr.dns) + '" placeholder="1.1.1.1, 8.8.8.8"></label>' +
            '<label>Lease time<input data-oob="lease_time" value="' + esc(dr.lease_time) + '" placeholder="1h"></label>' +
            '<label class="check"><input type="checkbox" data-oob="allow_all"' + (dr.allow_all ? " checked" : "") + "> Allow all MACs (ignore allow list)</label>" +
            '<fieldset class="mac-pick"><legend>Allow MACs from inventory</legend><p class="muted">Servers that have a MAC set. Check to allow them on DHCP.</p>' + knownHTML + "</fieldset>" +
            '<label>Additional allow MACs (not in inventory, one per line; wildcards e.g. fa:fb:fc:*)<textarea data-oob="allow_macs_extra" rows="3" placeholder="aa:bb:cc:dd:ee:01&#10;fa:fb:fc:*">' + esc(dr.allow_macs_extra) + "</textarea></label>" +
            '<label>Deny MACs (one per line; wildcards e.g. fa:fb:fc:*)<textarea data-oob="deny_macs" rows="3" placeholder="aa:bb:cc:dd:ee:02&#10;fa:fb:fc:*">' + esc(dr.deny_macs) + "</textarea></label>" +
            '<label>Reservations (mac,ip per line)<textarea data-oob="reservations" rows="4" placeholder="aa:bb:cc:dd:ee:99,192.168.10.50">' + esc(dr.reservations) + "</textarea></label>" +
            '<div class="actions"><button type="submit">Save &amp; push to agent</button><button type="button" class="btn ghost" id="btn-oob-push">Push saved config only</button></div>' +
          "</form>" +
          '<section style="margin-top:2rem"><div class="row result-head"><div><h2>Leases on agent</h2><p class="muted">' +
            (d.agent_mode === "poll" ? ("Last-known MAC→IP bindings from agent heartbeat" + (d.agent_last_seen ? (" (as of <code>" + esc(d.agent_last_seen) + "</code>)") : "") + ".") : "Live MAC→IP bindings from <code>copper_bmc</code> (persisted on the agent across restarts).") +
          "</p></div></div>" + leasesHTML + "</section>" +
          '<section class="activity-panel" style="margin-top:2rem"><div class="row result-head"><div><h2>DHCP activity on agent</h2><p class="muted cache-meta">Live from copper_bmc — offers, ACKs, filters, config apply.</p></div><span class="muted activity-status" id="oob-activity-status">' + esc(st.activityStatus) + '</span></div><pre class="activity-console" id="oob-activity-console" aria-live="polite"></pre></section>';

        syncSelectAll();

        var form = $("oob-dhcp-form");
        if (form) {
          var sync = function (ev) {
            var t = ev.target;
            if (!t) return;
            var k = t.getAttribute("data-oob");
            if (k) { dr[k] = t.type === "checkbox" ? t.checked : t.value; st.dirty = true; return; }
            if (t.classList && t.classList.contains("oob-known-cb")) { dr.selectedKnown[t.value] = t.checked; st.dirty = true; syncSelectAll(); }
          };
          form.addEventListener("input", sync);
          form.addEventListener("change", sync);
          form.addEventListener("submit", async function (ev) {
            ev.preventDefault();
            Store.clearBanner();
            showBusy("Saving & pushing OOB DHCP…");
            try {
              var res = await api("PUT", "/api/dhcp/oob", buildBody(), { returnBodyOnError: true });
              if (res.dhcp && (res.ok || res.saved)) applyResponse(res);
              if (res.ok) Store.setBanner(res.flash || "Saved and pushed to agent", "");
              else Store.setBanner("", res.error || "Push failed");
            } catch (err) { Store.setBanner("", err.message || String(err)); }
            finally { hideBusy(); }
          });
        }
        var master = $("oob-mac-select-all");
        if (master) master.addEventListener("change", function () {
          var on = master.checked;
          (d.known_macs || []).forEach(function (k) { dr.selectedKnown[k.mac] = on; });
          container.querySelectorAll(".oob-known-cb").forEach(function (cb) { cb.checked = on; });
          master.indeterminate = false;
          st.dirty = true;
        });
        if ($("btn-oob-push")) $("btn-oob-push").addEventListener("click", async function () {
          Store.clearBanner(); showBusy("Pushing OOB DHCP…");
          try {
            var res = await api("POST", "/api/dhcp/oob/push", null, { returnBodyOnError: true });
            if (res.dhcp) applyResponse(res);
            if (res.ok) Store.setBanner(res.flash || "Pushed to agent", "");
            else Store.setBanner("", res.error || "Push failed");
          } catch (err) { Store.setBanner("", err.message || String(err)); }
          finally { hideBusy(); }
        });
        if ($("btn-oob-sync")) $("btn-oob-sync").addEventListener("click", async function () {
          Store.clearBanner(); showBusy("Syncing leases + LLDP from agent…");
          try {
            var res = await api("POST", "/api/dhcp/oob/sync", null, { returnBodyOnError: true });
            if (res.dhcp) applyResponse(res);
            if (res.ok) Store.setBanner(res.flash || "Synced from agent", "");
            else Store.setBanner("", res.error || "Sync failed");
          } catch (err) { Store.setBanner("", err.message || String(err)); }
          finally { hideBusy(); }
        });

        if (poller) poller.stop();
        poller = startActivityPoller({
          state: st,
          baseURL: "/api/agent/activity",
          getComponent: function () { return "dhcp"; },
          getConsoleEl: function () { return $("oob-activity-console"); },
          getStatusEl: function () { return $("oob-activity-status"); },
          pollMs: 2000,
        });
      }

      render();
      api("GET", "/api/dhcp/oob")
        .then(function (data) {
          if (!mounted) return;
          if (!st.loaded || !st.draft || !st.dirty) applyResponse(data);
          else {
            // Preserve unsaved form edits while refreshing live agent status & leases!
            st.data = data;
            render();
          }
        })
        .catch(function (err) { if (err && err.status !== 401) Store.setBanner("", err.message || String(err)); });

      return function unmount() {
        mounted = false;
        if (poller) { poller.stop(); poller = null; }
      };
    },
  };

  // --- DATA DHCP VIEW ---
  var DataDHCPView = {
    mount: function (container) {
      document.title = "Data DHCP · copper control plane";
      var st = Store.state.dhcpData;
      var mounted = true;
      var leaseTimer = null;
      var actPoller = null;

      function draftFromData(d) {
        var cfg = d.dhcp || {};
        var sel = {}, res = {};
        (d.host_servers || []).forEach(function (g) {
          (g.nics || []).forEach(function (n) {
            if (n.selected) sel[n.mac] = true;
            if (n.reserve_ip) res[n.mac] = n.reserve_ip;
          });
        });
        return {
          enabled: !!cfg.enabled,
          interface: cfg.interface || "",
          listen: cfg.listen || "0.0.0.0:67",
          server_ip: cfg.server_ip || "",
          subnet: cfg.subnet || "",
          range_start: cfg.range_start || "",
          range_end: cfg.range_end || "",
          gateway: cfg.gateway || "",
          dns: d.dns_joined || "",
          lease_time: cfg.lease_time || "1h",
          next_server: cfg.next_server || "",
          boot_file: cfg.boot_file || "",
          allow_all: !!cfg.allow_all,
          selectedKnown: sel,
          reserveByMAC: res,
          allow_macs_extra: d.allow_macs_text || "",
          deny_macs: d.deny_macs_text || "",
          reservations: d.reservations_text || "",
        };
      }

      function buildBody() {
        var dr = st.draft;
        var pairs = [];
        Object.keys(dr.reserveByMAC).forEach(function (mac) {
          var ip = String(dr.reserveByMAC[mac] || "").trim();
          if (ip) pairs.push({ mac: mac, ip: ip });
        });
        return {
          enabled: !!dr.enabled,
          interface: dr.interface,
          listen: dr.listen,
          server_ip: dr.server_ip,
          subnet: dr.subnet,
          range_start: dr.range_start,
          range_end: dr.range_end,
          gateway: dr.gateway,
          dns: dr.dns,
          lease_time: dr.lease_time,
          next_server: dr.next_server,
          boot_file: dr.boot_file,
          allow_all: !!dr.allow_all,
          allow_mac_known: Object.keys(dr.selectedKnown).filter(function (m) { return dr.selectedKnown[m]; }),
          allow_macs_extra: dr.allow_macs_extra,
          deny_macs: dr.deny_macs,
          reservations: dr.reservations,
          reserve_pairs: pairs,
        };
      }

      function sortLeases(leases) {
        return (leases || []).slice().sort(function (a, b) {
          var ma = String(a.mac || "").toLowerCase(), mb = String(b.mac || "").toLowerCase();
          if (ma !== mb) return ma < mb ? -1 : 1;
          return String(a.ip || "").localeCompare(String(b.ip || ""));
        });
      }

      function paintLeases() {
        if (!mounted) return;
        var tbody = $("leases-tbody"), table = $("leases-table"), emptyEl = $("leases-empty"), meta = $("leases-filter-meta"), statusEl = $("leases-status");
        if (statusEl) { statusEl.textContent = st.leasesStatus; statusEl.classList.toggle("is-error", !!st.leasesErr); }
        if (!tbody || !table) return;
        var sorted = sortLeases(st.leases);
        var q = (st.leasesFilter || "").trim().toLowerCase();
        var filtered = !q ? sorted : sorted.filter(function (l) {
          return [l.server_name, l.hardware, l.nic, l.mac, l.ip, l.expires_at, l.reserved ? "reserved" : ""].join(" ").toLowerCase().indexOf(q) >= 0;
        });
        if (meta) {
          meta.textContent = !sorted.length ? "" : (q ? ("showing " + filtered.length + " of " + sorted.length) : (sorted.length + " lease" + (sorted.length === 1 ? "" : "s")));
        }
        if (!sorted.length) {
          tbody.innerHTML = ""; table.hidden = true;
          if (emptyEl) emptyEl.hidden = false;
          return;
        }
        if (emptyEl) emptyEl.hidden = true;
        table.hidden = false;
        if (!filtered.length) {
          tbody.innerHTML = '<tr><td colspan="7" class="muted">No leases match this filter.</td></tr>';
          return;
        }
        tbody.innerHTML = filtered.map(function (l) {
          var server = (l.server_name && l.server_id)
            ? '<button type="button" class="server-jump-btn" data-server-id="' + esc(String(l.server_id)) + '" data-server-name="' + esc(l.server_name) + '" aria-haspopup="menu" aria-expanded="false">' + esc(l.server_name) + "</button>"
            : (l.server_name ? esc(l.server_name) : '<span class="muted">unknown</span>');
          var actions = l.reserved ? '<span class="badge badge-bound">reserved</span> ' : "";
          if (!l.server_name) {
            var opts = '<option value="">Assign to…</option>' + (st.servers || []).map(function (sv) {
              return '<option value="' + esc(String(sv.id)) + '">' + esc(sv.name || ("#" + sv.id)) + "</option>";
            }).join("");
            actions +=
              '<span class="row-status lease-claim-spin" hidden aria-hidden="true"><svg class="row-spinner" viewBox="0 0 24 24" width="16" height="16"><circle class="busy-track" cx="12" cy="12" r="9" fill="none" stroke-width="2.5"/><circle class="busy-arc row-arc" cx="12" cy="12" r="9" fill="none" stroke-width="2.5" stroke-linecap="round" stroke-dasharray="40 56"/></svg></span> ' +
              '<button type="button" class="btn ghost btn-sm btn-claim-nics" data-ip="' + esc(l.ip) + '" data-mac="' + esc(l.mac) + '">Resolve</button> ' +
              '<span class="lease-assign-wrap"><select class="lease-assign-select" aria-label="Assign lease to server">' + opts + '</select> <button type="button" class="btn ghost btn-sm btn-assign-lease" data-ip="' + esc(l.ip) + '" data-mac="' + esc(l.mac) + '">Assign</button></span> ' +
              '<span class="row-msg muted lease-claim-msg" hidden></span>';
          } else if (l.server_id) {
            actions += '<button type="button" class="btn ghost btn-sm btn-unassign-lease" data-ip="' + esc(l.ip) + '" data-mac="' + esc(l.mac) + '" data-server-id="' + esc(String(l.server_id)) + '">Unassign</button> <span class="row-msg muted lease-claim-msg" hidden></span>';
          }
          return '<tr data-mac="' + esc(l.mac) + '" data-ip="' + esc(l.ip) + '">' +
            "<td>" + server + "</td><td>" + (l.hardware ? esc(l.hardware) : "—") + "</td><td>" + (l.nic ? esc(l.nic) : "—") + "</td>" +
            "<td><code>" + esc(l.mac) + "</code></td><td><code>" + esc(l.ip) + "</code></td><td>" + (l.expires_at ? esc(l.expires_at) : "—") + '</td><td class="lease-actions">' + actions + "</td></tr>";
        }).join("");
      }

      function pollLeases() {
        if (!mounted || !Store.state.session.authed) return;
        api("GET", "/api/local/dhcp/leases")
          .then(function (body) {
            if (!mounted) return;
            st.leases = body.leases || [];
            st.servers = body.servers || [];
            st.leasesRunning = !!body.running;
            var watchSec = parseInt(body.agent_watch_seconds, 10);
            var nextMs = (watchSec && watchSec >= 5) ? (watchSec * 1000) : st.leasesPollMs;
            st.leasesStatus = "live · " + st.leases.length + " lease" + (st.leases.length === 1 ? "" : "s") +
              " · dhcp " + (body.running ? "running" : "stopped") + " · refresh " + Math.round(nextMs / 1000) + "s";
            st.leasesErr = false;
            paintLeases();
            if (nextMs !== st.leasesPollMs) {
              st.leasesPollMs = nextMs;
              if (leaseTimer) clearInterval(leaseTimer);
              leaseTimer = setInterval(pollLeases, st.leasesPollMs);
            }
          })
          .catch(function (err) {
            if (!mounted) return;
            st.leasesStatus = err && err.message ? err.message : String(err);
            st.leasesErr = true;
            paintLeases();
          });
      }

      function setClaimUI(tr, state, msg) {
        if (!tr) return;
        var busy = state === "running";
        var spin = tr.querySelector(".lease-claim-spin");
        if (spin) spin.hidden = !busy;
        tr.querySelectorAll("button, select").forEach(function (el) { el.disabled = busy; });
        var msgEl = tr.querySelector(".lease-claim-msg");
        if (msgEl) {
          msgEl.hidden = !msg;
          msgEl.textContent = msg || "";
          msgEl.classList.toggle("is-error", state === "error");
          msgEl.classList.toggle("is-ok", state === "ok");
        }
      }

      function applyHostFilter() {
        var list = $("host-server-list"), empty = $("host-nic-empty");
        if (!list) return;
        var q = (st.hostFilter || "").trim().toLowerCase(), vis = 0;
        list.querySelectorAll("details.host-server").forEach(function (el) {
          var hay = (el.getAttribute("data-search") || "").toLowerCase();
          var hasL = el.getAttribute("data-has-lease") === "1";
          var ok = (!q || hay.indexOf(q) >= 0) && (st.hostMode !== "bound" || hasL);
          el.hidden = !ok;
          if (ok) vis++;
        });
        if (empty) empty.hidden = vis > 0;
      }

      function syncDataSelectAlls() {
        var global = $("data-mac-select-all");
        var allCbs = Array.prototype.slice.call(container.querySelectorAll(".data-known-cb"));
        function syncOne(master, boxes) {
          if (!master) return;
          var n = boxes.filter(function (b) { return b.checked; }).length;
          master.checked = boxes.length > 0 && n === boxes.length;
          master.indeterminate = n > 0 && n < boxes.length;
        }
        syncOne(global, allCbs);
        container.querySelectorAll("details.host-server").forEach(function (det) {
          syncOne(det.querySelector(".mac-select-server-toggle"), Array.prototype.slice.call(det.querySelectorAll(".data-known-cb")));
        });
      }

      function render() {
        if (!mounted) return;
        if (!st.loaded || !st.data || !st.draft) {
          container.innerHTML = "<section><h1>Data DHCP</h1><p class=\"muted\">Loading…</p></section>";
          return;
        }
        var d = st.data, dr = st.draft;
        var groupsHTML = (d.host_servers && d.host_servers.length)
          ? '<div class="host-nic-toolbar">' +
              '<label class="host-nic-filter"><span class="muted">Filter</span><input type="search" id="host-nic-filter" value="' + esc(st.hostFilter) + '" placeholder="server, MAC, or IP…" autocomplete="off"></label>' +
              '<div class="host-nic-filter-modes" role="group"><button type="button" class="host-filter-mode' + (st.hostMode !== "bound" ? " is-active" : "") + '" data-mode="all">All</button><button type="button" class="host-filter-mode' + (st.hostMode === "bound" ? " is-active" : "") + '" data-mode="bound">Bound (' + d.host_bound_count + ")</button></div>" +
              '<label class="check mac-select-all"><input type="checkbox" id="data-mac-select-all"><span>Select all</span></label>' +
              '<p class="muted cache-meta host-nic-meta">' + d.host_servers.length + " groups · " + d.host_nic_count + " NICs" + (d.host_bound_count ? (" · " + d.host_bound_count + " with lease") : "") + "</p>" +
            '</div><div class="host-server-list" id="host-server-list">' +
            d.host_servers.map(function (g) {
              var gkey = g.id ? String(g.id) : g.name;
              var isOpen = (gkey in st.hostOpenMap) ? !!st.hostOpenMap[gkey] : !!g.open;
              var search = [g.name, g.hardware, g.lease_summary].concat((g.nics || []).map(function (n) { return [n.mac, n.nic, n.lease_ip, dr.reserveByMAC[n.mac] || ""].join(" "); })).join(" ");
              var titleHTML = g.id
                ? '<button type="button" class="server-jump-btn" data-server-id="' + g.id + '" data-server-name="' + esc(g.name) + '" aria-haspopup="menu" aria-expanded="false">' + esc(g.name) + "</button>"
                : "<strong>" + esc(g.name) + "</strong>";
              return '<details class="host-server' + (g.has_lease ? " has-lease" : "") + '"' + (isOpen ? " open" : "") + ' data-gkey="' + esc(gkey) + '" data-search="' + esc(search) + '" data-has-lease="' + (g.has_lease ? "1" : "0") + '">' +
                '<summary class="host-server-summary"><span class="host-server-title">' + titleHTML + (g.hardware ? '<span class="muted cache-meta">' + esc(g.hardware) + "</span>" : "") + "</span>" +
                '<span class="host-server-meta">' + (g.has_lease ? '<span class="badge badge-bound">leased ' + esc(g.lease_summary) + "</span>" : "") +
                '<span class="muted">' + g.nic_count + " NIC" + (g.nic_count === 1 ? "" : "s") + (g.allowed_count ? (" · " + g.allowed_count + " allowed") : "") + "</span></span></summary>" +
                '<div class="host-server-body"><label class="check mac-select-server"><input type="checkbox" class="mac-select-server-toggle"><span>Select all NICs on this server</span></label><div class="mac-list mac-list-data">' +
                (g.nics || []).map(function (n) {
                  return '<div class="mac-row' + (n.has_lease ? " is-leased" : "") + '"><label class="check"><input type="checkbox" class="data-known-cb" value="' + esc(n.mac) + '"' + (dr.selectedKnown[n.mac] ? " checked" : "") + "><span>" +
                    (n.nic ? '<span class="nic-name">' + esc(n.nic) + "</span> · " : "") + "<code>" + esc(n.mac) + "</code>" +
                    (n.has_lease ? ' <span class="badge badge-bound">leased ' + esc(n.lease_ip) + "</span>" : "") + "</span></label>" +
                    '<label class="reserve-ip"><span class="muted">Reserve IP</span><input class="data-reserve-ip" data-mac="' + esc(n.mac) + '" value="' + esc(dr.reserveByMAC[n.mac] || "") + '" placeholder="' + esc(n.lease_ip || "optional") + '" autocomplete="off"></label></div>';
                }).join("") + "</div></div></details>";
            }).join("") +
            '<p class="muted host-nic-empty" id="host-nic-empty" hidden>No servers match this filter.</p></div>'
          : '<p class="muted">No inventory NICs and no live leases yet. Probe + Inventory fills named servers; leases still show in the table above as soon as DHCP ACKs.</p>';

        container.innerHTML =
          '<section class="row"><div><h1>Data DHCP</h1><p class="muted">DHCPv4 for the <strong>data NIC</strong> runs in <code>copper_control_plane</code> (shared <code>copper_dhcp</code> library). This is where PXE clients learn <em>where</em> to boot from and <em>what</em> file to load. Needs root or <code>CAP_NET_BIND_SERVICE</code> for port 67.</p></div></section>' +
          (d.dhcp_running ? '<p class="flash">Data DHCP is <strong>running</strong> on this host.</p>' : '<p class="muted">Data DHCP is not running. Enable below and save to start the listener.</p>') +
          '<section class="leases-panel"><div class="row result-head"><div><h2>Leases on this host</h2><p class="muted">Every active MAC→IP binding from Data DHCP — <strong>no Probe/Inventory required</strong>. For <span class="muted">unknown</span> rows: <strong>Resolve</strong> auto-matches via SSH, or <strong>Assign</strong> picks a baremetal manually. For a wrong match, use <strong>Unassign</strong>.</p></div><span class="muted activity-status" id="leases-status">' + esc(st.leasesStatus) + "</span></div>" +
            '<div class="leases-toolbar"><label class="leases-filter"><span class="muted">Filter</span><input type="search" id="leases-filter" value="' + esc(st.leasesFilter) + '" placeholder="server, MAC, IP, NIC…" autocomplete="off"></label><span class="muted cache-meta" id="leases-filter-meta"></span></div>' +
            '<div id="leases-table-wrap"><p class="muted" id="leases-empty" hidden>No active leases yet.</p><table id="leases-table" hidden><thead><tr><th>Server</th><th>Hardware</th><th>NIC</th><th>MAC</th><th>IP</th><th>Expires</th><th>Actions</th></tr></thead><tbody id="leases-tbody"></tbody></table></div></section>' +
          '<form id="data-dhcp-form" class="stack dhcp-data-form"><div class="stack narrow">' +
            '<label class="check"><input type="checkbox" data-dd="enabled"' + (dr.enabled ? " checked" : "") + "> Serve DHCP with this config</label>" +
            '<label>Interface (NIC name, optional)<input data-dd="interface" value="' + esc(dr.interface) + '" placeholder="eth0"></label>' +
            '<label>Listen<input data-dd="listen" value="' + esc(dr.listen) + '" placeholder="0.0.0.0:67"></label>' +
            '<label>Server IP (DHCP identifier, option 54)<input data-dd="server_ip" value="' + esc(dr.server_ip) + '" required placeholder="10.0.0.2"></label>' +
            '<label>Subnet (CIDR)<input data-dd="subnet" value="' + esc(dr.subnet) + '" required placeholder="10.0.0.0/24"></label>' +
            '<label>Pool start<input data-dd="range_start" value="' + esc(dr.range_start) + '" required placeholder="10.0.0.100"></label>' +
            '<label>Pool end<input data-dd="range_end" value="' + esc(dr.range_end) + '" required placeholder="10.0.0.200"></label>' +
            '<label>Gateway<input data-dd="gateway" value="' + esc(dr.gateway) + '" placeholder="10.0.0.1"></label>' +
            '<label>DNS (comma-separated)<input data-dd="dns" value="' + esc(dr.dns) + '" placeholder="1.1.1.1, 8.8.8.8"></label>' +
            '<label>Lease time<input data-dd="lease_time" value="' + esc(dr.lease_time) + '" placeholder="1h"></label>' +
            '<fieldset class="mac-pick"><legend>PXE boot (next-server + boot file)</legend>' +
              '<label>Next-server (siaddr / option 66)<input data-dd="next_server" value="' + esc(dr.next_server) + '" placeholder="10.0.0.5 — TFTP/HTTP host; empty → server IP"></label>' +
              '<label>Boot file (option 67 / filename)<input data-dd="boot_file" value="' + esc(dr.boot_file) + '" placeholder="ipxe.efi or http://10.0.0.5/boot.ipxe"></label>' +
            "</fieldset>" +
            '<label class="check"><input type="checkbox" data-dd="allow_all"' + (dr.allow_all ? " checked" : "") + "> Allow all MACs (ignore allow list)</label>" +
          "</div>" +
          '<fieldset class="mac-pick host-nic-pick"><legend>Host NICs from inventory → allow + reserved IP</legend><p class="muted">Inventory NICs for allow/reserve. Live leases without inventory appear under <strong>Leases without inventory</strong>.</p>' + groupsHTML + "</fieldset>" +
          '<div class="stack narrow">' +
            '<label>Additional allow MACs (not in inventory, one per line; wildcards e.g. fa:fb:fc:*)<textarea data-dd="allow_macs_extra" rows="3" placeholder="aa:bb:cc:dd:ee:01&#10;fa:fb:fc:*">' + esc(dr.allow_macs_extra) + "</textarea></label>" +
            '<label>Deny MACs (one per line; wildcards e.g. fa:fb:fc:*)<textarea data-dd="deny_macs" rows="3" placeholder="aa:bb:cc:dd:ee:02&#10;fa:fb:fc:*">' + esc(dr.deny_macs) + "</textarea></label>" +
            '<label>Additional reservations (mac,ip per line — not in inventory list)<textarea data-dd="reservations" rows="3" placeholder="aa:bb:cc:dd:ee:99,10.0.0.50">' + esc(dr.reservations) + "</textarea></label>" +
            '<div class="actions"><button type="submit">Save &amp; apply</button><button type="button" class="btn ghost" id="btn-data-apply">Apply saved config only</button></div>' +
          "</div></form>" +
          '<section class="activity-panel" style="margin-top:2rem"><div class="row result-head"><div><h2>DHCP activity on this host</h2><p class="muted cache-meta">Live from copper_control_plane — offers, ACKs, filters, config apply.</p></div><span class="muted activity-status" id="data-activity-status">' + esc(st.activityStatus) + '</span></div><pre class="activity-console" id="data-activity-console" aria-live="polite"></pre></section>';

        paintLeases();
        applyHostFilter();
        syncDataSelectAlls();

        // Bind lease table actions
        var lf = $("leases-filter");
        if (lf) {
          var lft = null;
          lf.addEventListener("input", function () { st.leasesFilter = lf.value; if (lft) clearTimeout(lft); lft = setTimeout(paintLeases, 80); });
        }
        var tbody = $("leases-tbody");
        if (tbody) {
          tbody.addEventListener("click", async function (ev) {
            var assignBtn = ev.target && ev.target.closest && ev.target.closest(".btn-assign-lease");
            if (assignBtn && !assignBtn.disabled) {
              var trA = assignBtn.closest("tr"), sel = trA && trA.querySelector(".lease-assign-select");
              var sid = sel && sel.value ? parseInt(sel.value, 10) : 0;
              if (!sid) { setClaimUI(trA, "error", "pick a server"); return; }
              setClaimUI(trA, "running", "assigning…");
              try {
                var body = await api("POST", "/api/dhcp/data/assign-lease", { ip: assignBtn.getAttribute("data-ip"), mac: assignBtn.getAttribute("data-mac"), server_id: sid });
                setClaimUI(trA, "ok", "→ " + ((body && body.server_name) || "server"));
                pollLeases();
              } catch (err) { setClaimUI(trA, "error", err.message || String(err)); }
              return;
            }
            var unBtn = ev.target && ev.target.closest && ev.target.closest(".btn-unassign-lease");
            if (unBtn && !unBtn.disabled) {
              if (!window.confirm("Unassign this lease MAC from the baremetal? It will show as unknown until Resolve/Assign again.")) return;
              var trU = unBtn.closest("tr");
              setClaimUI(trU, "running", "unassigning…");
              try {
                await api("POST", "/api/dhcp/data/unassign-lease", { ip: unBtn.getAttribute("data-ip"), mac: unBtn.getAttribute("data-mac"), server_id: parseInt(unBtn.getAttribute("data-server-id") || "0", 10) || 0 });
                setClaimUI(trU, "ok", "unassigned");
                pollLeases();
              } catch (err) { setClaimUI(trU, "error", err.message || String(err)); }
              return;
            }
            var claimBtn = ev.target && ev.target.closest && ev.target.closest(".btn-claim-nics");
            if (claimBtn && !claimBtn.disabled) {
              var trC = claimBtn.closest("tr");
              setClaimUI(trC, "running", "resolving…");
              try {
                var res = await api("POST", "/api/dhcp/data/claim-nics", { ip: claimBtn.getAttribute("data-ip"), mac: claimBtn.getAttribute("data-mac") });
                if (!res.job_id) { setClaimUI(trC, "ok", "queued"); return; }
                Jobs.track(res.job_id);
                var job = await Jobs.pollUntilDone(res.job_id, 120000, function (j) { setClaimUI(trC, "running", (j && (j.progress || j.phase)) || "running"); });
                var r = Jobs.parseResult(job);
                setClaimUI(trC, "ok", "→ " + ((r && r.server_name) || "server") + " (+" + (r && typeof r.added === "number" ? r.added : "?") + ")");
                pollLeases();
              } catch (err) { setClaimUI(trC, "error", err.message || String(err)); }
            }
          });
        }

        // Bind host NIC filter & accordions
        if ($("host-nic-filter")) $("host-nic-filter").addEventListener("input", function (e) { st.hostFilter = e.target.value; applyHostFilter(); });
        container.querySelectorAll(".host-filter-mode").forEach(function (btn) {
          btn.addEventListener("click", function () {
            st.hostMode = btn.getAttribute("data-mode") || "all";
            container.querySelectorAll(".host-filter-mode").forEach(function (b) { b.classList.toggle("is-active", b === btn); });
            applyHostFilter();
          });
        });
        container.querySelectorAll("details.host-server").forEach(function (det) {
          det.addEventListener("toggle", function () { st.hostOpenMap[det.getAttribute("data-gkey")] = det.open; });
        });

        // Bind form inputs & checkboxes
        var form = $("data-dhcp-form");
        if (form) {
          var sync = function (ev) {
            var t = ev.target;
            if (!t) return;
            var k = t.getAttribute("data-dd");
            if (k) { dr[k] = t.type === "checkbox" ? t.checked : t.value; st.dirty = true; return; }
            if (t.classList && t.classList.contains("data-known-cb")) { dr.selectedKnown[t.value] = t.checked; st.dirty = true; syncDataSelectAlls(); return; }
            if (t.classList && t.classList.contains("data-reserve-ip")) { dr.reserveByMAC[t.getAttribute("data-mac")] = t.value; st.dirty = true; return; }
            if (t.id === "data-mac-select-all") {
              var on = t.checked;
              container.querySelectorAll(".data-known-cb").forEach(function (cb) { cb.checked = on; dr.selectedKnown[cb.value] = on; });
              st.dirty = true;
              syncDataSelectAlls();
              return;
            }
            if (t.classList && t.classList.contains("mac-select-server-toggle")) {
              var det = t.closest("details.host-server"), on2 = t.checked;
              if (det) det.querySelectorAll(".data-known-cb").forEach(function (cb) { cb.checked = on2; dr.selectedKnown[cb.value] = on2; });
              st.dirty = true;
              syncDataSelectAlls();
            }
          };
          form.addEventListener("input", sync);
          form.addEventListener("change", sync);
          form.addEventListener("submit", async function (ev) {
            ev.preventDefault();
            Store.clearBanner(); showBusy("Saving & applying Data DHCP…");
            try {
              var res = await api("PUT", "/api/dhcp/data", buildBody(), { returnBodyOnError: true });
              if (res.dhcp && (res.ok || res.saved)) { st.data = res; st.draft = draftFromData(res); st.dirty = false; st.leases = res.leases || st.leases; st.servers = res.servers || st.servers; }
              if (res.ok) Store.setBanner(res.flash || "Saved and applied on this host", "");
              else Store.setBanner("", res.error || "Apply failed");
              render();
            } catch (err) { Store.setBanner("", err.message || String(err)); }
            finally { hideBusy(); }
          });
        }
        if ($("btn-data-apply")) $("btn-data-apply").addEventListener("click", async function () {
          Store.clearBanner(); showBusy("Applying Data DHCP…");
          try {
            var res = await api("POST", "/api/dhcp/data/apply", null, { returnBodyOnError: true });
            if (res.dhcp) { st.data = res; st.draft = draftFromData(res); st.dirty = false; }
            if (res.ok) Store.setBanner(res.flash || "Applied on this host", "");
            else Store.setBanner("", res.error || "Apply failed");
            render();
          } catch (err) { Store.setBanner("", err.message || String(err)); }
          finally { hideBusy(); }
        });

        if (actPoller) actPoller.stop();
        actPoller = startActivityPoller({
          state: st,
          baseURL: "/api/local/activity",
          getComponent: function () { return "dhcp"; },
          getConsoleEl: function () { return $("data-activity-console"); },
          getStatusEl: function () { return $("data-activity-status"); },
          pollMs: 2000,
        });
      }

      render();
      api("GET", "/api/dhcp/data")
        .then(function (data) {
          if (!mounted) return;
          st.loaded = true;
          st.data = data;
          if (!st.draft || !st.dirty) { st.draft = draftFromData(data); st.dirty = false; }
          st.leases = data.leases || [];
          st.servers = data.servers || [];
          var ws = parseInt(data.agent_watch_seconds, 10);
          if (ws >= 5) st.leasesPollMs = ws * 1000;
          render();
          pollLeases();
          leaseTimer = setInterval(pollLeases, st.leasesPollMs);
        })
        .catch(function (err) { if (err && err.status !== 401) Store.setBanner("", err.message || String(err)); });

      return function unmount() {
        mounted = false;
        if (leaseTimer) { clearInterval(leaseTimer); leaseTimer = null; }
        if (actPoller) { actPoller.stop(); actPoller = null; }
      };
    },
  };

  // --- JOBS VIEW ---
  var JobsView = {
    mount: function (container, params) {
      document.title = "Jobs · copper control plane";
      var st = Store.state.jobs;
      var mounted = true;
      var qId = params.query && params.query.get("id");
      if (qId) st.selectedId = qId;
      var rowEls = Object.create(null);

      container.innerHTML =
        '<section class="row"><div><h1>Jobs</h1><p class="muted">Background I/O work (provision, storage, Redfish). Queued jobs keep running if you leave this page — open a job for live log.</p></div>' +
          '<div class="actions"><button type="button" class="btn ghost" id="jobs-refresh">Refresh</button></div></section>' +
        '<div class="activity-toolbar jobs-toolbar">' +
          '<label class="activity-filter">Status<select id="jobs-status"><option value="">all (newest first)</option><option value="queued">queued</option><option value="running">running</option><option value="ok">ok</option><option value="error">error</option><option value="cancelled">cancelled</option></select></label>' +
          '<label class="activity-filter">Type<select id="jobs-type"><option value="">all types</option>' +
            ["provision.write", "provision.preflight", "storage.detect", "storage.config", "storage.exec", "storage.wipe-partitions", "softraid.scan", "softraid.exec", "redfish.probe", "redfish.inventory", "redfish.reset", "redfish.mount", "redfish.convert-uefi", "inventory.claim-nics"].map(function (t) {
              return '<option value="' + t + '">' + t + "</option>";
            }).join("") +
          "</select></label>" +
          '<span class="muted activity-status" id="jobs-status-line">loading…</span>' +
        "</div>" +
        '<div class="jobs-layout"><div class="table-wrap"><table class="prov-status" id="jobs-table"><thead><tr><th>Job</th><th>Type</th><th>Server</th><th>Status</th><th>Phase</th><th>Started</th><th></th></tr></thead><tbody id="jobs-body"></tbody></table></div>' +
          '<aside class="jobs-detail panel stack" id="jobs-detail" hidden><h2 id="jobs-detail-title">Job</h2><p class="muted" id="jobs-detail-meta"></p><p class="error" id="jobs-detail-error" hidden></p><pre class="console" id="jobs-detail-log" aria-live="polite"></pre></aside></div>';

      var statusSel = $("jobs-status"), typeSel = $("jobs-type"), body = $("jobs-body");
      statusSel.value = st.filterStatus || "";
      typeSel.value = st.filterType || "";

      function paintDetail(job) {
        if (!mounted || !job) return;
        $("jobs-detail").hidden = false;
        $("jobs-detail-title").textContent = shortType(job.type) + " · " + (job.server_name || job.id);
        $("jobs-detail-meta").textContent = job.id + " · " + job.status + (job.phase ? (" · " + job.phase) : "") + (job.progress ? (" · " + job.progress) : "");
        var errEl = $("jobs-detail-error");
        errEl.hidden = !job.error; errEl.textContent = job.error || "";
        var logEl = $("jobs-detail-log");
        logEl.textContent = (job.log || []).join("\n") || "(no log yet)";
        logEl.scrollTop = logEl.scrollHeight;
      }

      function selectJob(id) {
        st.selectedId = id || "";
        Object.keys(rowEls).forEach(function (jid) { rowEls[jid].classList.toggle("is-selected", jid === st.selectedId); });
        if (!st.selectedId) { $("jobs-detail").hidden = true; return; }
        var cached = Jobs.get(st.selectedId);
        if (cached) paintDetail(cached);
        api("GET", "/api/jobs/" + encodeURIComponent(st.selectedId))
          .then(function (j) { Jobs.remember(j.job); paintDetail(j.job); })
          .catch(function (err) {
            if (!mounted) return;
            $("jobs-detail").hidden = false;
            $("jobs-detail-error").hidden = false;
            $("jobs-detail-error").textContent = err.message || String(err);
          });
      }

      function paint() {
        if (!mounted || !body) return;
        var filter = { limit: 100 };
        if (st.filterStatus) filter.status = st.filterStatus;
        if (st.filterType) filter.type = st.filterType;
        var jobs = Jobs.listSorted(filter);
        var nActive = jobs.filter(Jobs.isActive).length;
        $("jobs-status-line").textContent = jobs.length + " shown · " + nActive + " active · newest first";
        var keep = Object.create(null);
        jobs.forEach(function (j, idx) {
          keep[j.id] = true;
          var tr = rowEls[j.id];
          if (!tr) {
            tr = document.createElement("tr");
            tr.innerHTML = '<td><code></code></td><td></td><td></td><td><span class="pill"></span></td><td></td><td></td><td><button type="button" class="linkish jobs-open">Log</button></td>';
            rowEls[j.id] = tr;
          }
          tr.className = "st-" + (j.status || "") + (j.id === st.selectedId ? " is-selected" : "");
          tr.setAttribute("data-id", j.id);
          var cells = tr.children;
          cells[0].querySelector("code").textContent = String(j.id).slice(0, 8);
          cells[1].textContent = j.type || "";
          cells[2].textContent = j.server_name || "—";
          var pill = cells[3].querySelector(".pill");
          pill.className = "pill st-" + (j.status || ""); pill.textContent = j.status || "";
          cells[4].textContent = j.phase || "—";
          cells[5].textContent = fmtJobTime(j.started_at || j.created_at);
          cells[6].querySelector("button").setAttribute("data-id", j.id);
          var cur = body.children[idx];
          if (cur !== tr) body.insertBefore(tr, cur || null);
        });
        Object.keys(rowEls).forEach(function (id) { if (!keep[id]) { rowEls[id].remove(); delete rowEls[id]; } });
        if (st.selectedId) { var j = Jobs.get(st.selectedId); if (j) paintDetail(j); }
      }

      body.addEventListener("click", function (ev) {
        var el = ev.target && ev.target.closest && ev.target.closest(".jobs-open, tr[data-id]");
        if (el && el.getAttribute("data-id")) selectJob(el.getAttribute("data-id"));
      });
      statusSel.addEventListener("change", function () { st.filterStatus = statusSel.value; paint(); });
      typeSel.addEventListener("change", function () { st.filterType = typeSel.value; paint(); });
      $("jobs-refresh").addEventListener("click", function () { Jobs.list({ limit: 100 }).then(paint).catch(function () {}); });

      var unsub = Jobs.subscribe(paint);
      Jobs.list({ limit: 100 }).catch(function () {});
      if (st.selectedId) selectJob(st.selectedId);

      return function unmount() { mounted = false; unsub(); };
    },
  };

  // --- ACTIVITY VIEW ---
  var ActivityView = {
    mount: function (container) {
      document.title = "Agent activity · copper control plane";
      var st = Store.state.activity;
      var sess = Store.state.session;
      var sub = sess.agent_mode === "poll"
        ? ("Cached console from poll heartbeats (<code>" + esc(sess.agent_url) + "</code>" + (sess.agent_last_seen ? (", as of <code>" + esc(sess.agent_last_seen) + "</code>") : "") + ").")
        : ("Live console from <code>" + esc(sess.agent_url) + "</code> — same lines copper_bmc prints locally (DHCP, media, Redfish, command).");

      container.innerHTML =
        '<section class="row"><div><h1>Agent activity</h1><p class="muted">' + sub + "</p></div></section>" +
        '<div class="activity-toolbar"><label class="activity-filter">Component<select id="activity-component">' +
          ["", "dhcp", "media", "command", "redfish", "net", "app"].map(function (c) {
            return '<option value="' + c + '"' + (st.component === c ? " selected" : "") + ">" + (c || "all") + "</option>";
          }).join("") +
        '</select></label><button type="button" id="activity-clear" class="linkish">Clear view</button><span class="muted activity-status" id="activity-status">' + esc(st.status) + "</span></div>" +
        '<pre class="activity-console" id="activity-console" aria-live="polite"></pre>';

      var poller = startActivityPoller({
        state: st,
        baseURL: "/api/agent/activity",
        getComponent: function () { return st.component || ""; },
        getConsoleEl: function () { return $("activity-console"); },
        getStatusEl: function () { return $("activity-status"); },
        pollMs: 2000,
      });

      $("activity-component").addEventListener("change", function (e) {
        st.component = e.target.value;
        poller.reload();
      });
      $("activity-clear").addEventListener("click", function () { poller.clear(); });

      return function unmount() { poller.stop(); };
    },
  };

  // --- SETTINGS VIEW ---
  var SettingsView = {
    mount: function (container) {
      document.title = "Settings · copper control plane";
      var st = Store.state.settings;
      var mounted = true;

      function draftFromData(d) {
        var rt = d.batch_runtime || {}, to = rt.timeouts || {}, live = d.live_os_ssh || {}, dm = d.data_media || {}, sess = d.session || {};
        return {
          session_timeout_hours: sess.timeout_hours || 12,
          live_os_username: live.username || "",
          live_os_password: "",
          live_os_has_password: !!live.has_password,
          live_os_port: live.port || 22,
          data_media_enabled: !!dm.enabled,
          data_media_port: dm.port || 8081,
          data_media_folder: dm.folder || "",
          data_media_bind: dm.bind || "0.0.0.0",
          executors: rt.executors || 3,
          agent_watch_seconds: rt.agent_watch_seconds || 60,
          timeout_inventory: to.inventory || 180,
          timeout_reboot: to.reboot || 60,
          timeout_mount: to.mount || 600,
          timeout_probe: to.probe || 60,
          timeout_delete: to.delete || 30,
          timeout_detect: to.detect || 90,
          timeout_provision: to.provision || 7200,
        };
      }

      function render() {
        if (!mounted) return;
        if (!st.loaded || !st.draft) {
          container.innerHTML = '<section class="narrow"><h1>Settings</h1><p class="muted">Loading…</p></section>';
          return;
        }
        var d = st.draft;
        container.innerHTML =
          '<section class="narrow"><div class="row"><div><h1>Settings</h1><p class="muted">Session, batch runtime, live-OS SSH, and data-plane media. Stored in the control-plane database.</p></div><div class="actions"><a href="/" data-copper-nav>Back to servers</a></div></div>' +
          '<form id="settings-form" class="stack panel">' +
            '<h2>Web session</h2><p class="muted">How long you stay signed in. The cookie is renewed on every request while you use the UI. Default 12 hours; max 720 (30 days).</p>' +
            '<label>Sign-out timeout (hours)<input data-set="session_timeout_hours" type="number" min="1" max="720" required value="' + esc(d.session_timeout_hours) + '"></label>' +
            '<h2>Live OS SSH</h2><p class="muted">Shared credentials for the data-plane live image. User must be a sudoer. Leave password blank to keep the stored value.</p>' +
            '<label>Username<input data-set="live_os_username" type="text" autocomplete="username" value="' + esc(d.live_os_username) + '" placeholder="e.g. ubuntu"></label>' +
            '<label>Password<input data-set="live_os_password" type="password" autocomplete="new-password" value="' + esc(d.live_os_password) + '" placeholder="' + (d.live_os_has_password ? "•••••••• (unchanged if blank)" : "required for Detect RAID / Deploy") + '"></label>' +
            '<label>SSH port<input data-set="live_os_port" type="number" min="1" max="65535" value="' + esc(d.live_os_port) + '"></label>' +
            '<h2>Data media (cloud images)</h2><p class="muted">HTTP file server on the <strong>data plane</strong>. Drop Ubuntu cloud images into the folder; live hosts pull them when provisioning.</p>' +
            '<label class="check"><input type="checkbox" data-set="data_media_enabled"' + (d.data_media_enabled ? " checked" : "") + "> Enable data media server</label>" +
            '<label>Listen port<input data-set="data_media_port" type="number" min="1" max="65535" value="' + esc(d.data_media_port) + '"></label>' +
            '<label>Folder on disk<input data-set="data_media_folder" type="text" value="' + esc(d.data_media_folder) + '" placeholder="/var/lib/copper/data-media" spellcheck="false"></label>' +
            '<label>Bind address<input data-set="data_media_bind" type="text" value="' + esc(d.data_media_bind) + '" placeholder="0.0.0.0 or a data-plane IPv4" spellcheck="false"></label>' +
            '<h2>Batch executors</h2><p class="muted">How many servers to process at once. Default 3; hard max 1000. <strong>Power on / off, Reboot, and Convert to UEFI</strong> are always capped at 16 in parallel.</p>' +
            '<label>Parallel executors<input data-set="executors" type="number" min="1" max="1000" required value="' + esc(d.executors) + '"></label>' +
            '<h2>Agent watch</h2><p class="muted">How often the control plane checks <code>copper_bmc</code> health and auto-repushes OOB DHCP. Default 60s; range 5–3600.</p>' +
            '<label>copper_bmc check interval (seconds)<input data-set="agent_watch_seconds" type="number" min="5" max="3600" required value="' + esc(d.agent_watch_seconds) + '"></label>' +
            '<h2>Per-action timeouts</h2>' +
            '<label>Inventory timeout (seconds)<input data-set="timeout_inventory" type="number" min="10" max="900" required value="' + esc(d.timeout_inventory) + '"></label>' +
            '<label>Reboot timeout (seconds)<input data-set="timeout_reboot" type="number" min="5" max="300" required value="' + esc(d.timeout_reboot) + '"></label>' +
            '<label>Mount &amp; boot timeout (seconds)<input data-set="timeout_mount" type="number" min="10" max="1800" required value="' + esc(d.timeout_mount) + '"></label>' +
            '<label>Probe timeout (seconds)<input data-set="timeout_probe" type="number" min="5" max="300" required value="' + esc(d.timeout_probe) + '"></label>' +
            '<label>Delete timeout (seconds)<input data-set="timeout_delete" type="number" min="5" max="120" required value="' + esc(d.timeout_delete) + '"></label>' +
            '<label>Detect RAID timeout (seconds)<input data-set="timeout_detect" type="number" min="15" max="300" required value="' + esc(d.timeout_detect) + '"></label>' +
            '<label>Provision OS timeout (seconds)<input data-set="timeout_provision" type="number" min="120" max="14400" required value="' + esc(d.timeout_provision) + '"></label>' +
            '<div class="actions"><button type="submit">Save settings</button><button type="button" class="btn ghost" id="btn-settings-reset">Reset form</button></div>' +
          "</form>" +
          '<form id="purge-form" class="stack panel" style="margin-top:1.5rem;border-color:rgba(200,60,40,0.35)">' +
            '<h2>Danger zone — purge all</h2><p class="muted">Wipe inventory and DHCP state: every server, label, job, snapshot, Data DHCP leases/bindings, saved OOB + Data DHCP policies, and poll-mode agent command queue / heartbeat cache. Session / SSH / media / batch executor settings are kept.</p>' +
            '<label>Type <code>PURGE</code> to confirm<input id="purge-confirm" type="text" value="' + esc(st.purgeConfirm) + '" autocomplete="off" spellcheck="false" placeholder="PURGE" required></label>' +
            '<div><button type="submit" class="btn danger">Purge all inventory &amp; DHCP</button></div>' +
          "</form></section>";

        var form = $("settings-form");
        if (form) {
          var sync = function (ev) {
            var t = ev.target, k = t && t.getAttribute("data-set");
            if (!k) return;
            if (t.type === "checkbox") d[k] = t.checked;
            else if (t.type === "number") d[k] = parseInt(t.value, 10) || 0;
            else d[k] = t.value;
          };
          form.addEventListener("input", sync);
          form.addEventListener("change", sync);
          form.addEventListener("submit", async function (ev) {
            ev.preventDefault();
            Store.clearBanner(); showBusy("Saving settings…");
            try {
              var res = await api("PUT", "/api/settings", {
                session_timeout_hours: Number(d.session_timeout_hours),
                live_os_username: d.live_os_username,
                live_os_password: d.live_os_password,
                live_os_port: Number(d.live_os_port),
                data_media_enabled: !!d.data_media_enabled,
                data_media_port: Number(d.data_media_port),
                data_media_folder: d.data_media_folder,
                data_media_bind: d.data_media_bind,
                executors: Number(d.executors),
                agent_watch_seconds: Number(d.agent_watch_seconds),
                timeout_inventory: Number(d.timeout_inventory),
                timeout_reboot: Number(d.timeout_reboot),
                timeout_mount: Number(d.timeout_mount),
                timeout_probe: Number(d.timeout_probe),
                timeout_delete: Number(d.timeout_delete),
                timeout_detect: Number(d.timeout_detect),
                timeout_provision: Number(d.timeout_provision),
              }, { returnBodyOnError: true });
              if (res.batch_runtime) { st.data = res; st.draft = draftFromData(res); }
              if (res.ok) Store.setBanner(res.flash || "Settings saved", "");
              else Store.setBanner("", res.error || "Failed to save settings");
              render();
            } catch (err) { Store.setBanner("", err.message || String(err)); }
            finally { hideBusy(); }
          });
        }
        if ($("btn-settings-reset")) $("btn-settings-reset").addEventListener("click", function () {
          if (st.data) { st.draft = draftFromData(st.data); render(); }
        });
        if ($("purge-confirm")) $("purge-confirm").addEventListener("input", function (e) { st.purgeConfirm = e.target.value; });
        if ($("purge-form")) $("purge-form").addEventListener("submit", async function (ev) {
          ev.preventDefault();
          if (!window.confirm("This permanently deletes all servers, labels, jobs, snapshots, and DHCP policies/leases on the control plane, and disables/clears OOB DHCP on copper_bmc (listen or poll). Session / SSH / media settings are kept. Continue?")) return;
          Store.clearBanner(); showBusy("Purging inventory & DHCP…");
          try {
            var res = await api("POST", "/api/settings/purge", { confirm: st.purgeConfirm });
            st.purgeConfirm = "";
            // Reset cached inventory/DHCP/jobs slices in Store while preserving session + settings
            var keepSess = Store.state.session, keepSettings = Store.state.settings;
            Store.reset();
            Store.state.session = keepSess;
            Store.state.settings = keepSettings;
            Store.setBanner(res.flash || "Purge complete.", "");
            Store.emit("session"); Store.emit("jobs");
            render();
          } catch (err) { Store.setBanner("", err.message || String(err)); }
          finally { hideBusy(); }
        });
      }

      render();
      if (!st.loaded) {
        api("GET", "/api/settings")
          .then(function (data) { st.loaded = true; st.data = data; st.draft = draftFromData(data); if (mounted) render(); })
          .catch(function (err) { if (err && err.status !== 401) Store.setBanner("", err.message || String(err)); });
      }
      return function unmount() { mounted = false; };
    },
  };

  // =========================================================================
  // 11. CLIENT-SIDE ROUTER & BOOTSTRAP
  // =========================================================================

  var Router = (function () {
    var currentUnmount = null;

    function matchRoute(pathname, search) {
      var query = new URLSearchParams(search || "");
      var m;
      if (pathname === "/login") return { name: "login", view: LoginView, params: { query: query }, public: true };
      if (pathname === "/" || pathname === "/servers") return { name: "servers", view: ServersView, params: { query: query } };
      if (pathname === "/servers/new") return { name: "server-new", view: ServerFormView, params: { editing: false, query: query } };
      if (pathname === "/servers/import") return { name: "import", view: ImportView, params: { query: query } };
      if ((m = pathname.match(/^\/servers\/(\d+)\/edit\/?$/))) return { name: "servers", view: ServerFormView, params: { editing: true, id: m[1], query: query } };
      if ((m = pathname.match(/^\/servers\/(\d+)\/storage\/?$/))) return { name: "storage", view: StorageView, params: { id: m[1], query: query } };
      if (pathname === "/storage") return { name: "storage", view: StorageView, params: { query: query } };
      if ((m = pathname.match(/^\/servers\/(\d+)\/softraid\/?$/))) return { name: "softraid", view: SoftRAIDView, params: { id: m[1], query: query } };
      if (pathname === "/softraid") return { name: "softraid", view: SoftRAIDView, params: { query: query } };
      if ((m = pathname.match(/^\/servers\/(\d+)\/deploy\/?$/))) return { name: "deploy", view: DeployView, params: { id: m[1], query: query } };
      if (pathname === "/deploy") return { name: "deploy", view: DeployView, params: { query: query } };
      if ((m = pathname.match(/^\/servers\/(\d+)\/?$/))) return { name: "servers", view: ServerDetailView, params: { id: m[1], query: query } };
      if (pathname === "/dhcp" || pathname === "/dhcp/oob") return { name: "dhcp-oob", view: OOBDHCPView, params: { query: query } };
      if (pathname === "/dhcp/data") return { name: "dhcp-data", view: DataDHCPView, params: { query: query } };
      if (pathname === "/jobs") return { name: "jobs", view: JobsView, params: { query: query } };
      if (pathname === "/activity") return { name: "activity", view: ActivityView, params: { query: query } };
      if (pathname === "/settings") return { name: "settings", view: SettingsView, params: { query: query } };
      return { name: "servers", view: ServersView, params: { query: query } };
    }

    function renderCurrent(keepBanner) {
      var path = window.location.pathname || "/";
      var search = window.location.search || "";
      var matched = matchRoute(path, search);

      if (!matched.public && !Store.state.session.authed) {
        var ret = path + search;
        try { if (ret.indexOf("/login") !== 0) localStorage.setItem("copper_last_path", ret); } catch (_e) {}
        var loginURL = (ret && ret !== "/" && ret.indexOf("/login") !== 0) ? ("/login?next=" + encodeURIComponent(ret)) : "/login";
        history.replaceState({ copperSPA: true }, "", loginURL);
        matched = matchRoute("/login", window.location.search);
      } else if (matched.public && Store.state.session.authed) {
        var next = (matched.params.query && matched.params.query.get("next")) || "/";
        if (next.charAt(0) !== "/" || next.indexOf("//") === 0 || next.indexOf("/login") === 0) next = "/";
        history.replaceState({ copperSPA: true }, "", next);
        matched = matchRoute(window.location.pathname, window.location.search);
      }

      if (currentUnmount) {
        try { currentUnmount(); } catch (_e) {}
        currentUnmount = null;
      }
      if (!keepBanner) Store.clearBanner();
      Store.state.ui.routeName = matched.name;
      var mainEl = $("app-main");
      if (mainEl) {
        mainEl.classList.toggle("is-wide-servers", matched.view === ServersView);
        mainEl.classList.toggle(
          "is-wide",
          matched.view === StorageView || matched.view === SoftRAIDView || matched.view === DeployView ||
          matched.view === JobsView || matched.view === DataDHCPView || matched.view === ImportView
        );
      }
      Store.emit("ui");

      var viewRoot = $("app-view");
      if (!viewRoot) return;
      viewRoot.innerHTML = "";
      currentUnmount = matched.view.mount(viewRoot, matched.params) || null;
      window.scrollTo(0, 0);

      if (Store.state.session.authed && path.indexOf("/login") !== 0) {
        try { localStorage.setItem("copper_last_path", path + search); } catch (_e) {}
        Jobs.hydrate("navigate");
      }
    }

    function go(url, opts) {
      opts = opts || {};
      var u = new URL(url, window.location.origin);
      var target = u.pathname + u.search + u.hash;
      var same = target === (window.location.pathname + window.location.search + window.location.hash);
      if (!same) {
        if (opts.replace) history.replaceState({ copperSPA: true }, "", target);
        else history.pushState({ copperSPA: true }, "", target);
      }
      renderCurrent(!!opts.keepBanner);
    }

    function shouldIntercept(a) {
      if (!a || a.target === "_blank" || a.hasAttribute("download") || a.getAttribute("rel") === "external") return false;
      var href = a.getAttribute("href");
      if (!href || href.charAt(0) === "#" || href.indexOf("mailto:") === 0) return false;
      if (href.indexOf("/api/") === 0 || href.indexOf("/static/") === 0) return false;
      var u;
      try { u = new URL(href, window.location.href); } catch (_e) { return false; }
      if (u.origin !== window.location.origin) return false;
      if (u.pathname.indexOf("/export/") >= 0 || /\.(json|zip|iso|img)$/i.test(u.pathname)) return false;
      return true;
    }

    document.addEventListener("click", function (ev) {
      if (ev.defaultPrevented || ev.button !== 0 || ev.metaKey || ev.ctrlKey || ev.shiftKey || ev.altKey) return;
      var a = ev.target && ev.target.closest && ev.target.closest("a[href]");
      if (!a) return;
      if (a.id === "nav-logout" || a.getAttribute("href") === "/logout") {
        ev.preventDefault();
        api("POST", "/api/logout", null, { allowUnauth: true }).catch(function () {}).finally(function () {
          Jobs.stop();
          FloatLog.stopAgentFeed();
          Store.reset();
          Store.state.session.checked = true;
          Store.state.session.authed = false;
          Store.emit("session");
          go("/login", { replace: true });
        });
        return;
      }
      if (!shouldIntercept(a)) return;
      ev.preventDefault();
      go(a.href);
    }, true);

    window.addEventListener("popstate", function () { renderCurrent(false); });

    return { go: go, renderCurrent: renderCurrent };
  })();

  RouterRef = Router;
  window.CopperRouter = Router;

  // Bootstrap: check session once, start Jobs if authed, mount initial view
  (async function bootstrap() {
    try {
      var res = await api("GET", "/api/session", null, { allowUnauth: true });
      Store.state.session = {
        checked: true,
        authed: !!res.authed,
        agent_mode: res.agent_mode || "",
        agent_url: res.agent_url || "",
        agent_last_seen: res.agent_last_seen || "",
        agent_os: res.agent_os || "",
      };
      Store.emit("session");
      if (Store.state.session.authed) Jobs.start();
    } catch (_e) {
      Store.state.session.checked = true;
      Store.state.session.authed = false;
      Store.emit("session");
    }
    Router.renderCurrent(false);
  })();
})();
