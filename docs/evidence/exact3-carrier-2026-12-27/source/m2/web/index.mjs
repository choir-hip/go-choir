import { mountWidgetSurface } from "./surface-host.mjs";

const clientId = new URLSearchParams(location.search).get("client") || "web";
const truthy = (v) => v === true || v === "true";
const b64 = (bytes) => {
  let s = "";
  for (let i = 0; i < bytes.length; i += 0x8000) s += String.fromCharCode(...bytes.subarray(i, i + 0x8000));
  return btoa(s);
};
const unb64 = (text) => Uint8Array.from(atob(text), (c) => c.charCodeAt(0));

class ItemEntry {
  constructor({ element, props, events }) {
    this.element = element;
    this.events = events;
    this.client = clientId;
    this.state = null;
    this.frame = null;
    this.offlinePending = false;
    this.lastSeq = String(props?.seq ?? "0");
    this.latest = props || {};
    this.booted = false;
    this.plotHost = document.createElement("div");
    this.plotHost.style.cssText = "width:100%;height:100%;min-height:336px;display:block;overflow:hidden";
    element.style.cssText = "display:block;width:100%;height:100%";
    element.append(this.plotHost);
    this.log = [];
    this.loadLocal();
    if (this.state) {
      this.emitAll();
      this.setStatus("Restored local data");
    }
    setTimeout(() => this.boot(), 50);
  }

  logLine(line) {
    this.log.push(`${Date.now()} ${line}`);
    if (this.log.length > 400) this.log = this.log.slice(-300);
    try { localStorage.setItem(`studio-log-${this.client}`, this.log.join("\n")); } catch {}
  }

  setProps(props) {
    this.latest = props || {};
    const seq = String(this.latest.seq ?? "0");
    if (seq !== this.lastSeq) {
      this.lastSeq = seq;
      const command = String(this.latest.command ?? "");
      this.logLine(`command=${command} seq=${seq}`);
      this.execute(command);
    }
  }

  destroy() {
    this.element.remove();
  }

  emit(name, value) {
    this.events.emit(name, String(value));
  }

  setStatus(text) {
    this.logLine(`status ${text}`);
    this.emit("status", text);
  }

  saveLocal() {
    try {
      localStorage.setItem(`studio-v1-${this.client}`, JSON.stringify({
        state: this.state,
        frame: this.frame ? b64(this.frame) : null,
        offlinePending: this.offlinePending,
      }));
    } catch (e) { this.logLine(`saveLocal ${e}`); }
  }

  loadLocal() {
    try {
      const raw = localStorage.getItem(`studio-v1-${this.client}`);
      if (!raw) { this.logLine("restore none"); return; }
      const snap = JSON.parse(raw);
      this.state = snap.state || null;
      this.frame = snap.frame ? unb64(snap.frame) : null;
      this.offlinePending = !!snap.offlinePending;
      if (this.frame) this.installPlot(this.frame);
      this.logLine(`restore state=${!!this.state} frame=${this.frame?.length || 0} offlinePending=${this.offlinePending}`);
    } catch (e) { this.logLine(`restore failed ${e}`); }
  }

  async installPlot(bytes) {
    try {
      this.plotHost.innerHTML = "";
      await mountWidgetSurface(this.plotHost, "/frame", {
        arenaId: 100,
        fetch: async () => new Response(bytes.slice().buffer),
      });
      this.logLine(`plot installed bytes=${bytes.length}`);
    } catch (e) { this.logLine(`plot failed ${e}`); }
  }

  currentDoc() {
    const s = this.state;
    if (!s) return null;
    return s.branch ? s.branch.doc : s.upstream.doc;
  }

  emitAll() {
    const s = this.state;
    if (!s) return;
    const doc = s.branch ? s.branch.doc : s.upstream.doc;
    const up = s.upstream;
    this.emit("loadedTitle", doc.title);
    this.emit("loadedLede", doc.lede);
    this.emit("loadedCaption", doc.caption);
    this.emit("loadedChartFirst", doc.chartFirst ? "true" : "false");
    this.emit("loadedCompact", doc.compact ? "true" : "false");
    this.emit("loadedBase", s.branch ? String(s.branch.baseVersion) : "0");
    this.emit("upstreamTitle", up.doc.title);
    this.emit("upstreamLede", up.doc.lede);
    this.emit("upstreamCaption", up.doc.caption);
    this.emit("upstreamChartFirst", up.doc.chartFirst ? "true" : "false");
    this.emit("upstreamCompact", up.doc.compact ? "true" : "false");
    this.emit("upstreamVersion", String(up.version));
    const p = s.proposal;
    const ps = !p ? "none" : p.status + (p.message ? ` · ${p.message}` : "");
    this.emit("proposalState", ps);
    this.logLine(`emitState title=${doc.title} base=${s.branch ? s.branch.baseVersion : 0} upstream=${up.version} proposal=${ps}`);
  }

  applyState(st, status, offline = false) {
    this.state = st;
    this.offlinePending = offline;
    this.saveLocal();
    this.emitAll();
    const doc = this.currentDoc();
    this.logLine(`stateApplied docTitle=${doc.title} base=${st.branch ? st.branch.baseVersion : 0} upstream=${st.upstream.version}`);
    this.setStatus(status);
  }

  async api(method, path, body) {
    const res = await fetch(path, {
      method,
      cache: "no-store",
      headers: body ? { "Content-Type": "application/json" } : {},
      body: body ? JSON.stringify(body) : undefined,
    });
    let data = null;
    try { data = await res.json(); } catch {}
    return { status: res.status, data };
  }

  async boot() {
    if (this.booted) return;
    this.booted = true;
    if (this.offlinePending && this.state?.branch) {
      await this.postBranch(this.state.branch.doc, false, String(this.state.branch.baseVersion), "sync");
    } else {
      await this.loadRemote("boot");
    }
  }

  async loadRemote(reason) {
    this.logLine(`fetchState start reason=${reason}`);
    try {
      const res = await this.api("GET", `/studio/state?client=${encodeURIComponent(this.client)}`);
      if (res.status !== 200 || !res.data) throw new Error(`status ${res.status}`);
      if (!this.frame) {
        try {
          const fr = await fetch("/frame", { cache: "no-store" });
          if (fr.ok) {
            const buf = new Uint8Array(await fr.arrayBuffer());
            this.frame = buf;
            await this.installPlot(buf);
          }
        } catch (e) { this.logLine(`frame fetch failed ${e}`); }
      }
      const st = res.data;
      const msg = st.branch
        ? `Fork saved · base v${st.branch.baseVersion} · upstream v${st.upstream.version}`
        : `Upstream v${st.upstream.version} loaded`;
      this.applyState(st, msg);
    } catch (e) {
      this.logLine(`fetchState error ${e}`);
      this.setStatus(this.state ? "Offline · showing local fork" : "Offline · no data");
    }
  }

  docFromProps() {
    return {
      title: String(this.latest.title ?? ""),
      lede: String(this.latest.lede ?? ""),
      caption: String(this.latest.caption ?? ""),
      chartFirst: truthy(this.latest.chartFirst),
      compact: truthy(this.latest.compact),
    };
  }

  async postBranch(doc, rebase, baseHint, reason) {
    this.logLine(`postBranch start reason=${reason} rebase=${rebase} baseHint=${baseHint}`);
    const body = { client: this.client, doc };
    if (rebase) body.rebase = true;
    if (baseHint && baseHint !== "0") body.baseHint = baseHint;
    try {
      const res = await this.api("POST", "/studio/branch", body);
      if (res.status === 200 && res.data) {
        const st = res.data;
        const msg = reason === "merge"
          ? `Merged upstream v${st.upstream.version} into fork · base v${st.branch?.baseVersion ?? 0}`
          : `Fork saved on this computer · base v${st.branch?.baseVersion ?? 0}`;
        this.applyState(st, msg);
        return;
      }
      if (res.status === 409 && res.data?.state) {
        this.applyState(res.data.state, `Stale base · upstream v${res.data.state.upstream.version}`);
        return;
      }
      if (res.status === 403 && res.data) {
        this.setStatus(`Refused · ${res.data.error}`);
        return;
      }
      this.setStatus(`Save failed · HTTP ${res.status}`);
    } catch (e) {
      this.logLine(`postBranch network error ${e}`);
      if (!this.state) { this.setStatus("Offline · no data"); return; }
      const st = JSON.parse(JSON.stringify(this.state));
      if (st.branch) {
        st.branch.version += 1;
        st.branch.doc = doc;
        if (rebase && Number(baseHint) === st.upstream.version) st.branch.baseVersion = st.upstream.version;
      } else {
        st.branch = { owner: this.client, version: 1, baseVersion: Number(baseHint) || st.upstream.version, doc };
      }
      this.applyState(st, "Offline · fork saved locally", true);
    }
  }

  async postProposal() {
    this.logLine("postProposal start");
    try {
      const res = await this.api("POST", "/studio/proposal", { client: this.client });
      if (res.status === 200 && res.data) { this.applyState(res.data, "Submitted for approval"); return; }
      if (res.status === 409 && res.data?.state) {
        this.applyState(res.data.state, `Stale base · upstream v${res.data.state.upstream.version}`);
        return;
      }
      this.setStatus(`Submit failed · HTTP ${res.status}`);
    } catch (e) {
      this.logLine(`postProposal network error ${e}`);
      this.setStatus("Offline · fork kept; not submitted");
    }
  }

  execute(command) {
    if (command === "refresh") {
      if (this.offlinePending && this.state?.branch) this.postBranch(this.state.branch.doc, false, String(this.state.branch.baseVersion), "sync");
      else this.loadRemote("refresh");
    }
    else if (command === "save") this.postBranch(this.docFromProps(), false, String(this.latest.baseVersion ?? "0"), "save");
    else if (command === "merge") this.postBranch(this.docFromProps(), true, String(this.latest.baseVersion ?? "0"), "merge");
    else if (command === "submit") this.postProposal();
    else this.logLine(`unknown command ${command}`);
  }
}

export const roster = { "item-entry": { view: ItemEntry } };
