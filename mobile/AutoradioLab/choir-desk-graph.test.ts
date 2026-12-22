// Declarative graph Exact Texture model, layout and pipeline builder, written before them.
// Failure list:
//  G1 acyclic layering is deterministic, preserves input order inside a layer and carries outgoing edge badges.
//  G2 an explicit layer >= 0 is preserved as a floor; an edge pushes its target after its source.
//  G3 cycles (including self loops) terminate, report hasCycle, keep every node and show the back edge as an outgoing badge.
//  G4 empty ids and duplicate ids are dropped; edges to unknown nodes are filtered; malformed input never throws.
//  G5 an empty graph lays out cleanly with zero counts.
//  G6 pipelineGraphFromSnapshot builds the after-consolidation pipeline chain from the shipped snapshot.
//  G7 the graph contract exists, uses only shared Exact primitives and contains no raw HTML/SVG.
//  G8 no clock or randomness is read in the module.
import { describe, expect, test } from 'bun:test';
import { readFileSync } from 'node:fs';
import { layoutChoirGraph, pipelineGraphFromSnapshot, type ChoirGraph } from './choir-desk-graph.ts';
import shipped from './choir-desk-snapshot.json';
import { code } from './contract-rules.ts';

const node = (id: string, layer = -1, tone = 'neutral') => ({ id, label: `Node ${id}`, detail: `Detail ${id}`, layer, tone });
const graph = (nodes: ReturnType<typeof node>[], edges: { from: string; to: string; label: string }[], over: Partial<ChoirGraph> = {}): ChoirGraph => ({
  id: 'g1', title: 'Test graph', caption: 'A caption', nodes, edges, ...over,
});

describe('G1 to G5 the layered graph layout', () => {
  test('G1 deterministic layering for an acyclic graph with outgoing edge badges', () => {
    const g = graph([node('a'), node('b'), node('c'), node('d')], [
      { from: 'a', to: 'b', label: 'feeds' },
      { from: 'a', to: 'c', label: 'branch' },
      { from: 'b', to: 'd', label: 'feeds' },
      { from: 'c', to: 'd', label: 'joins' },
    ]);
    const out = layoutChoirGraph(g);
    expect(out.nodeCount).toBe(4);
    expect(out.edgeCount).toBe(4);
    expect(out.hasCycle).toBe(false);
    expect(out.layers.map((l) => l.index)).toEqual([0, 1, 2]);
    expect(out.layers[0].nodes.map((n) => n.id)).toEqual(['a']);
    expect(out.layers[1].nodes.map((n) => n.id)).toEqual(['b', 'c']);
    expect(out.layers[2].nodes.map((n) => n.id)).toEqual(['d']);
    expect(out.layers[0].nodes[0].outgoing).toEqual([
      { from: 'a', to: 'b', label: 'feeds' },
      { from: 'a', to: 'c', label: 'branch' },
    ]);
    expect(out.layers[1].nodes[0].outgoing.map((e) => e.to)).toEqual(['d']);
    expect(layoutChoirGraph(g)).toEqual(out);      // deterministic
    expect(out.id).toBe('g1');
    expect(out.title).toBe('Test graph');
    expect(out.caption).toBe('A caption');
  });

  test('G2 an explicit layer is preserved as a floor; an edge pushes its target after its source', () => {
    const g = graph([node('a', 2), node('b', 0), node('c')], [
      { from: 'a', to: 'c', label: 'feeds' },
      { from: 'b', to: 'a', label: 'starts' },
    ]);
    const out = layoutChoirGraph(g);
    expect(out.hasCycle).toBe(false);
    expect(out.layers.map((l) => l.index)).toEqual([0, 2, 3]);
    expect(out.layers.find((l) => l.index === 0)!.nodes.map((n) => n.id)).toEqual(['b']);
    expect(out.layers.find((l) => l.index === 3)!.nodes.map((n) => n.id)).toEqual(['c']);
    const a = out.layers.find((l) => l.index === 2)!.nodes.find((n) => n.id === 'a')!;
    expect(a.layer).toBe(2);
    expect(a.outgoing.map((e) => e.to)).toEqual(['c']);
  });

  test('G3 cycles terminate, report hasCycle and keep their back edges as outgoing badges', () => {
    const g = graph([node('a'), node('b'), node('c')], [
      { from: 'a', to: 'b', label: 'next' },
      { from: 'b', to: 'c', label: 'next' },
      { from: 'c', to: 'a', label: 'loops' },
    ]);
    const out = layoutChoirGraph(g);
    expect(out.hasCycle).toBe(true);
    expect(out.nodeCount).toBe(3);
    expect(out.edgeCount).toBe(3);
    expect(out.layers.map((l) => l.index)).toEqual([0, 1, 2]);
    expect(out.layers.flatMap((l) => l.nodes).map((n) => n.id).sort()).toEqual(['a', 'b', 'c']);
    const c = out.layers.flatMap((l) => l.nodes).find((n) => n.id === 'c')!;
    expect(c.outgoing.map((e) => e.to)).toEqual(['a']);
    const self = layoutChoirGraph(graph([node('a')], [{ from: 'a', to: 'a', label: 'self' }]));
    expect(self.hasCycle).toBe(true);
    expect(self.layers.length).toBe(1);
    expect(self.layers[0].nodes[0].outgoing.length).toBe(1);
    const twoCycle = layoutChoirGraph(graph([node('a'), node('b')], [
      { from: 'a', to: 'b', label: 'go' }, { from: 'b', to: 'a', label: 'back' },
    ]));
    expect(twoCycle.hasCycle).toBe(true);
    expect(twoCycle.layers.flatMap((l) => l.nodes).length).toBe(2);
  });

  test('G4 empty and duplicate ids are dropped; unknown edges filtered; malformed input is safe', () => {
    const g = graph([node('a'), node(''), node('a'), node('b')], [
      { from: 'a', to: 'b', label: 'ok' },
      { from: 'a', to: 'ghost', label: 'dropped' },
      { from: 'ghost', to: 'a', label: 'dropped' },
      { from: 'a', to: 'b', label: 'ok' },            // exact duplicate dropped
    ]);
    const out = layoutChoirGraph(g);
    expect(out.nodeCount).toBe(2);
    expect(out.edgeCount).toBe(1);
    expect(out.layers.flatMap((l) => l.nodes).map((n) => n.id)).toEqual(['a', 'b']);
    expect(out.layers[0].nodes[0].outgoing).toEqual([{ from: 'a', to: 'b', label: 'ok' }]);
    for (const bad of [null, undefined, {}, { nodes: [], edges: [] }, { nodes: 'x', edges: 7 }] as unknown[]) {
      const safe = layoutChoirGraph(bad as ChoirGraph);
      expect(safe.nodeCount).toBe(0);
      expect(safe.edgeCount).toBe(0);
      expect(safe.layers).toEqual([]);
      expect(safe.hasCycle).toBe(false);
    }
  });

  test('G5 an empty graph lays out cleanly', () => {
    const out = layoutChoirGraph(graph([], []));
    expect(out).toEqual({ id: 'g1', title: 'Test graph', caption: 'A caption', layers: [], nodeCount: 0, edgeCount: 0, hasCycle: false });
  });
});

describe('G6 pipelineGraphFromSnapshot', () => {
  test('builds the after-consolidation stage chain from the shipped snapshot', () => {
    const stages = shipped.architecture.pipelineStages.filter((s) => s.phase === 'after');
    const g = pipelineGraphFromSnapshot(shipped);
    expect(g.id).toBe('choir-pipeline');
    expect(g.title).toBe('Choir pipeline');
    expect(g.caption).toContain('after consolidation');
    expect(g.nodes.length).toBe(stages.length);
    expect(g.nodes.map((n) => n.label)).toEqual(stages.map((s, i) => `${i + 1}. ${s.name}`));
    expect(g.nodes.map((n) => n.detail)).toEqual(stages.map((s) => s.detail));
    expect(g.nodes.map((n) => n.id)).toEqual(stages.map((_, i) => `stage-${i + 1}`));
    expect(g.edges.length).toBe(stages.length - 1);
    expect(g.edges[0]).toEqual({ from: 'stage-1', to: 'stage-2', label: 'feeds' });
    const out = layoutChoirGraph(g);
    expect(out.hasCycle).toBe(false);
    expect(out.nodeCount).toBe(stages.length);
    expect(out.layers.map((l) => l.nodes.length)).toEqual(stages.map(() => 1));
    expect(out.layers[0].nodes[0].label).toContain('webxtract');
    // A snapshot with only before stages still yields one chain; no stages yields an empty graph.
    const before = { architecture: { pipelineStages: shipped.architecture.pipelineStages.filter((s) => s.phase === 'before') } };
    const b = pipelineGraphFromSnapshot(before);
    expect(b.nodes.length).toBe(before.architecture.pipelineStages.length);
    expect(b.edges.length).toBe(b.nodes.length - 1);
    const none = pipelineGraphFromSnapshot({ architecture: { pipelineStages: [] } });
    expect(layoutChoirGraph(none)).toMatchObject({ nodeCount: 0, edgeCount: 0, hasCycle: false, layers: [] });
  });
});

describe('G7, G8 contract and purity', () => {
  test('G7 the graph contract exists, uses the shared primitives and has no raw HTML or SVG', () => {
    const c = readFileSync(new URL('./choir-desk-graph.contract', import.meta.url), 'utf8');
    const body = c.split('\n').map(code).join('\n');
    expect(c).toContain('component ChoirGraphView');
    expect(c).toContain('use Theme from "@choir/autoradio"');
    expect(c).toContain('use Card from "./ui.contract"');
    expect(c).toContain('choir-desk-graph');
    expect(c).toContain('choir-desk-graph-node-');
    expect(c).toContain('choir-desk-graph-edge-');
    expect(c).toContain('choir-desk-graph-cycle');
    expect(body).not.toMatch(/<svg|<div|innerHTML|dangerously|\braw\s/);
  });

  test('G8 no clock or randomness is read in the module', () => {
    const src = readFileSync(new URL('./choir-desk-graph.ts', import.meta.url), 'utf8').split('\n').map(code).join('\n');
    expect(src).not.toMatch(/Date\.now|new Date\(|Math\.random|performance\.now/);
  });
});
