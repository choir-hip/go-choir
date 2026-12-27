const LOG_KEY = "inbox-probe-log";

class InboxProbeBus {
  constructor({ element, props, events }) {
    this.element = element;
    this.events = events;
    this.latest = props || {};
    this.lastSeq = String(this.latest.seq ?? "0");
    this.lastSeenLayout = String(this.latest.layout ?? "1");
    this.logs = [];
    this.closed = false;
    this.pollTimer = null;
    this.pollFailing = false;
    this.pollOk = false;
    this.tickTimer = null;
    this.ctx = null;
    this.osc = null;
    this.gain = null;
    this.startedAt = 0;
    this.element.style.cssText = "display:block;width:1px;height:1px;overflow:hidden";
    this.log(`boot layout=${this.lastSeenLayout} draft=${this.latest.draft ?? ""} playFlag=${this.latest.playFlag ?? "false"}`);
    if (this.lastSeq !== "0" || (this.latest.command && this.latest.command !== "")) {
      // Initial props can carry the current command after a remount; do not replay it.
    }
    this.schedulePoll(60);
  }

  log(line) {
    const entry = `${Date.now()} ${line}`;
    this.logs.push(entry);
    if (this.logs.length > 600) this.logs = this.logs.slice(-500);
    try {
      window.__inboxLog = this.logs;
      localStorage.setItem(LOG_KEY, this.logs.join("\n"));
    } catch {}
  }

  focusDesc() {
    const ae = document.activeElement;
    if (!ae) return "none";
    if (ae.tagName === "INPUT" || ae.tagName === "TEXTAREA") {
      return `${ae.tagName}[aria=${ae.getAttribute("aria-label") || ""}] value=${JSON.stringify(ae.value)} sel=${ae.selectionStart},${ae.selectionEnd}`;
    }
    return `${ae.tagName}${ae.getAttribute("aria-label") ? `[aria=${ae.getAttribute("aria-label")}]` : ""}`;
  }

  emit(name, value) {
    this.events.emit(name, String(value));
  }

  setProps(props) {
    const prev = this.latest;
    this.latest = props || {};
    if (String(this.latest.layout ?? "1") !== String(prev?.layout ?? "1")) {
      this.lastSeenLayout = String(this.latest.layout ?? "1");
      this.log(`layoutProp layout=${this.lastSeenLayout} draft=${JSON.stringify(this.latest.draft ?? "")} playFlag=${this.latest.playFlag ?? "false"} focus=${this.focusDesc()}`);
    }
    const seq = String(this.latest.seq ?? "0");
    if (seq !== this.lastSeq) {
      this.lastSeq = seq;
      const command = String(this.latest.command ?? "");
      this.log(`command=${command} seq=${seq} focus=${this.focusDesc()}`);
      this.execute(command);
    }
  }

  schedulePoll(delay) {
    if (this.closed) return;
    clearTimeout(this.pollTimer);
    this.pollTimer = setTimeout(() => this.pollOnce(), delay);
  }

  async pollOnce() {
    if (this.closed) return;
    try {
      const res = await fetch("/probe/layout", { cache: "no-store" });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = await res.json();
      const layout = String(data.layout ?? "1");
      if (this.pollFailing) this.log("poll recovered");
      this.pollFailing = false;
      if (!this.pollOk) {
        this.pollOk = true;
        this.log(`poll first layout=${layout}`);
      }
      if (layout !== this.lastSeenLayout) {
        this.lastSeenLayout = layout;
        this.log(`poll layout=${layout} focus=${this.focusDesc()}`);
        this.emit("layoutVersion", layout);
      }
    } catch (e) {
      if (!this.pollFailing) {
        this.pollFailing = true;
        this.log(`poll error ${e}`);
      }
    }
    this.schedulePoll(300);
  }

  execute(command) {
    if (command === "play") this.startTone();
    else if (command === "stop") this.stopTone("stop");
    else if (command !== "") this.log(`unknown command ${command}`);
  }

  async startTone() {
    if (this.osc) {
      this.log("playback already playing");
      return;
    }
    try {
      const AC = window.AudioContext || window.webkitAudioContext;
      this.ctx = this.ctx || new AC();
      if (this.ctx.state !== "running") await this.ctx.resume();
      const osc = this.ctx.createOscillator();
      const gain = this.ctx.createGain();
      osc.type = "sine";
      osc.frequency.value = 440;
      gain.gain.value = 0.05;
      osc.connect(gain);
      gain.connect(this.ctx.destination);
      osc.start();
      this.osc = osc;
      this.gain = gain;
      this.startedAt = this.ctx.currentTime;
      this.log(`playback start ctx=${this.ctx.state} sampleRate=${this.ctx.sampleRate} startedAt=${this.startedAt.toFixed(3)} focus=${this.focusDesc()}`);
      this.emit("playingState", "true");
      this.startTick();
    } catch (e) {
      this.log(`playback start error ${e}`);
      this.emit("playingState", "false");
    }
  }

  stopTone(reason) {
    if (!this.osc || !this.ctx) {
      this.log(`playback stop ignored reason=${reason}`);
      return;
    }
    const pos = Math.round((this.ctx.currentTime - this.startedAt) * 1000);
    try {
      this.osc.stop();
      this.osc.disconnect();
      this.gain.disconnect();
    } catch (e) {
      this.log(`playback stop error ${e}`);
    }
    this.osc = null;
    this.gain = null;
    if (this.tickTimer) clearInterval(this.tickTimer);
    this.tickTimer = null;
    this.log(`playback stop reason=${reason} pos=${pos} ctx=${this.ctx.state} focus=${this.focusDesc()}`);
    this.emit("position", String(pos));
    this.emit("playingState", "false");
  }

  startTick() {
    if (this.tickTimer) clearInterval(this.tickTimer);
    let lastLog = 0;
    this.tickTimer = setInterval(() => {
      if (!this.osc || !this.ctx || this.closed) return;
      const pos = Math.round((this.ctx.currentTime - this.startedAt) * 1000);
      this.emit("position", String(pos));
      const now = Date.now();
      if (now - lastLog >= 500) {
        lastLog = now;
        this.log(`playback tick pos=${pos} ctx=${this.ctx.state} focus=${this.focusDesc()}`);
      }
    }, 150);
  }

  destroy() {
    this.closed = true;
    if (this.pollTimer) clearTimeout(this.pollTimer);
    if (this.tickTimer) clearInterval(this.tickTimer);
    const wasPlaying = !!this.osc;
    if (this.osc) {
      try {
        this.osc.stop();
        this.osc.disconnect();
        this.gain.disconnect();
      } catch {}
    }
    this.log(`destroy wasPlaying=${wasPlaying}`);
    try {
      if (this.ctx) this.ctx.close();
    } catch {}
    this.osc = null;
    this.tickTimer = null;
    this.element.remove();
  }
}

export const roster = { "item-entry": { view: InboxProbeBus } };
