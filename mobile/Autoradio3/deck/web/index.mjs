// Web keeps its proven <audio> + cut-web.ts + surface-web.ts playback path and
// never calls local/autoradio-deck at runtime. Provide a minimal idle provider
// so Exact's shared Web and native builds resolve the same module contract.
export function implementation() {
  const idle = {
    state: "idle",
    itemId: "",
    elapsed: 0,
    duration: 0,
    rate: 1,
    seq: 0,
    ticket: 0,
    endedIds: [],
    error: "",
  };
  const readers = new Set();

  function subscribe() {
    let seen;
    let wake;
    const reader = {
      [Symbol.asyncIterator]() { return this; },
      async next() {
        if (readers.has(reader) && seen === idle) {
          await new Promise(resolve => { wake = resolve; });
        }
        seen = idle;
        return { value: idle, done: !readers.has(reader) };
      },
      notify() { wake?.(); wake = null; },
      return() {
        readers.delete(reader);
        reader.notify();
        return { done: true };
      },
    };
    readers.add(reader);
    return reader;
  }

  return {
    async deckPlay() { return idle; },
    async deckSyncQueue() { return idle; },
    async deckAct() { return idle; },
    async deckWipe() { return idle; },
    async deckSample() { return { ok: false }; },
    async deckStopSample() { return { ok: false }; },
    deckObserve() { return subscribe(); },
    destroy() {
      for (const reader of readers) reader.return();
    },
  };
}
