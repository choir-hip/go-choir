// Declarative `graph` Exact Texture model and pure layered layout (docs/definitions/choir-exact-textures-cutover-and-markdown-deprecation-2026-12-22.md).
// A graph is only data: nodes with an optional explicit layer >= 0 and a tone word, and labeled directed edges. layoutChoirGraph validates it, drops
// empty or duplicate node ids and edges to unknown nodes, breaks cycles deterministically, and returns layers with each node's outgoing edge badges.
// No clock, no randomness, no rendering here: choir-desk-graph.contract draws the result with the shared Exact primitives. Failure list: choir-desk-graph.test.ts.

export type ChoirGraphNode = { id: string; label: string; detail: string; layer: number; tone: string };
export type ChoirGraphEdge = { from: string; to: string; label: string };
export type ChoirGraph = { id: string; title: string; caption: string; nodes: ChoirGraphNode[]; edges: ChoirGraphEdge[] };
export type ChoirGraphLayerNode = { id: string; label: string; detail: string; layer: number; tone: string; outgoing: ChoirGraphEdge[] };
export type ChoirGraphLayer = { index: number; nodes: ChoirGraphLayerNode[] };
export type ChoirGraphLayout = {
  id: string; title: string; caption: string;
  layers: ChoirGraphLayer[];
  nodeCount: number; edgeCount: number; hasCycle: boolean;
};

/** The snapshot fields the pipeline diagram reads (ChoirDeskSnapshot.architecture). */
export type PipelineSnapshotLike = {
  architecture?: { pipelineStages?: { phase?: unknown; name?: unknown; detail?: unknown }[] };
};

const text = (v: unknown): string => (typeof v === 'string' ? v : '');
const list = (v: unknown): unknown[] => (Array.isArray(v) ? v : []);
const isObj = (v: unknown): v is Record<string, unknown> => v !== null && typeof v === 'object' && !Array.isArray(v);

/** Lay out a declarative graph deterministically: validate nodes and edges, break cycles, and return layers plus summary counts. Never throws. */
export function layoutChoirGraph(graph: ChoirGraph): ChoirGraphLayout {
  const g = isObj(graph) ? graph : ({} as Record<string, unknown>);
  const id = text(g.id);
  const title = text(g.title);
  const caption = text(g.caption);

  const nodes: ChoirGraphNode[] = [];
  const explicit: number[] = [];
  const index = new Map<string, number>();
  for (const raw of list(g.nodes)) {
    if (!isObj(raw)) continue;
    const nodeId = text(raw.id).trim();
    if (nodeId === '' || index.has(nodeId)) continue;
    const declared = typeof raw.layer === 'number' && Number.isFinite(raw.layer) && raw.layer >= 0 ? Math.floor(raw.layer) : -1;
    index.set(nodeId, nodes.length);
    nodes.push({
      id: nodeId,
      label: text(raw.label) || nodeId,
      detail: text(raw.detail),
      layer: declared >= 0 ? declared : 0,
      tone: text(raw.tone) || 'neutral',
    });
    explicit.push(declared);
  }
  const n = nodes.length;

  const edges: ChoirGraphEdge[] = [];
  const seenEdge = new Set<string>();
  for (const raw of list(g.edges)) {
    if (!isObj(raw)) continue;
    const from = text(raw.from).trim();
    const to = text(raw.to).trim();
    const label = text(raw.label);
    if (!index.has(from) || !index.has(to)) continue;
    const key = `${from}\u0000${to}\u0000${label}`;
    if (seenEdge.has(key)) continue;
    seenEdge.add(key);
    edges.push({ from, to, label });
  }

  const outgoing: number[][] = nodes.map(() => []);
  edges.forEach((e, i) => { outgoing[index.get(e.from)!].push(i); });

  // Iterative DFS: an edge to a node still on the stack closes a cycle. Dropping those back edges leaves a DAG for layering.
  const state = new Array<number>(n).fill(0);      // 0 unvisited, 1 on stack, 2 done
  const back = new Set<number>();
  let hasCycle = false;
  for (let start = 0; start < n; start++) {
    if (state[start] !== 0) continue;
    state[start] = 1;
    const stack: { idx: number; next: number }[] = [{ idx: start, next: 0 }];
    while (stack.length > 0) {
      const top = stack[stack.length - 1];
      const outs = outgoing[top.idx];
      if (top.next >= outs.length) { state[top.idx] = 2; stack.pop(); continue; }
      const ei = outs[top.next];
      top.next += 1;
      const j = index.get(edges[ei].to)!;
      if (state[j] === 1) { back.add(ei); hasCycle = true; }
      else if (state[j] === 0) { state[j] = 1; stack.push({ idx: j, next: 0 }); }
    }
  }

  // Kahn's topological pass over the forward edges: an explicit layer is a floor, an edge puts its target after its source.
  const layer = nodes.map((_, i) => (explicit[i] >= 0 ? explicit[i] : 0));
  const indeg = new Array<number>(n).fill(0);
  const forward: number[][] = nodes.map(() => []);
  edges.forEach((e, ei) => {
    if (back.has(ei)) return;
    const i = index.get(e.from)!;
    const j = index.get(e.to)!;
    forward[i].push(ei);
    indeg[j] += 1;
  });
  const queue: number[] = [];
  for (let i = 0; i < n; i++) if (indeg[i] === 0) queue.push(i);
  for (let head = 0; head < queue.length; head++) {
    const i = queue[head];
    for (const ei of forward[i]) {
      const j = index.get(edges[ei].to)!;
      if (layer[j] < layer[i] + 1) layer[j] = layer[i] + 1;
      indeg[j] -= 1;
      if (indeg[j] === 0) queue.push(j);
    }
  }

  // Any node left unprocessed only by a malformed graph gets a stable layer (never loops).
  for (let i = 0; i < n; i++) if (!Number.isFinite(layer[i])) layer[i] = 0;

  const groups = new Map<number, ChoirGraphLayerNode[]>();
  for (let i = 0; i < n; i++) {
    const node = nodes[i];
    const badges = outgoing[i].map((ei) => ({ ...edges[ei] }));
    const placed: ChoirGraphLayerNode = { id: node.id, label: node.label, detail: node.detail, layer: layer[i], tone: node.tone, outgoing: badges };
    const group = groups.get(layer[i]);
    if (group) group.push(placed);
    else groups.set(layer[i], [placed]);
  }
  const layers: ChoirGraphLayer[] = [...groups.keys()].sort((a, b) => a - b).map((index) => ({ index, nodes: groups.get(index)! }));

  return { id, title, caption, layers, nodeCount: n, edgeCount: edges.length, hasCycle };
}

/** The after-consolidation pipeline stages as one declarative graph: each stage feeds the next. Falls back to the before stages when there are none. */
export function pipelineGraphFromSnapshot(snapshot: PipelineSnapshotLike): ChoirGraph {
  const stages = list(snapshot?.architecture?.pipelineStages).filter(isObj) as { phase?: unknown; name?: unknown; detail?: unknown }[];
  const after = stages.filter((s) => text(s.phase) === 'after');
  const chosen = after.length > 0 ? after : stages;
  const nodes: ChoirGraphNode[] = chosen.map((s, i) => ({
    id: `stage-${i + 1}`,
    label: `${i + 1}. ${text(s.name)}`,
    detail: text(s.detail),
    layer: i,
    tone: i === 0 ? 'info' : (i === chosen.length - 1 ? 'ok' : 'neutral'),
  }));
  const edges: ChoirGraphEdge[] = nodes.slice(1).map((node, i) => ({ from: `stage-${i + 1}`, to: node.id, label: 'feeds' }));
  const caption = after.length > 0
    ? `One pipeline, after consolidation: ${nodes.length} ${nodes.length === 1 ? 'stage' : 'stages'} from raw pages to published Textures.`
    : (nodes.length > 0 ? `Pipeline stages in this snapshot: ${nodes.length}.` : 'No pipeline stages in this snapshot.');
  return { id: 'choir-pipeline', title: 'Choir pipeline', caption, nodes, edges };
}
