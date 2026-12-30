// Failure list: 100 list rows allocate 100 duplicate CSS rules instead of sharing
// the 7 seeded contours; unmounting rows leaks dead CSS rules; resizing rows leaks old rules.
import { test, expect } from 'bun:test'
import { paintControls } from './surface-web.ts'

function createFakeDOM() {
  const rules: { selectorText: string; style: { props: Map<string, string>; setProperty(k: string, v: string): void; getPropertyValue(k: string): string; removeProperty(k: string): void } }[] = []
  const sheet = {
    get cssRules() { return rules },
    insertRule(text: string, index: number) {
      const selectorText = text.slice(0, text.indexOf('{')).trim()
      const props = new Map<string, string>()
      const rule = {
        selectorText,
        style: {
          props,
          setProperty: (k: string, v: string) => { props.set(k, v) },
          getPropertyValue: (k: string) => props.get(k) ?? '',
          removeProperty: (k: string) => { props.delete(k) },
        },
      }
      rules.splice(index, 0, rule)
      return index
    },
    deleteRule(index: number) { rules.splice(index, 1) },
  }

  let resizeCb: ((entries: any[]) => void) | null = null
  const observedResize = new Set<any>()
  class FakeResizeObserver {
    constructor(cb: (entries: any[]) => void) { resizeCb = cb }
    observe(el: any) { observedResize.add(el) }
    unobserve(el: any) { observedResize.delete(el) }
    disconnect() { observedResize.clear() }
  }

  const mutationCbs: { cb: (records: any[]) => void; childList: boolean }[] = []
  class FakeMutationObserver {
    entry: { cb: (records: any[]) => void; childList: boolean }
    constructor(cb: (records: any[]) => void) { this.entry = { cb, childList: false }; mutationCbs.push(this.entry) }
    observe(_target: any, opts?: any) { if (opts?.childList) this.entry.childList = true }
    disconnect() { this.entry.childList = false }
  }

  class FakeHTMLElement {
    nodeType = 1
    tagName: string
    dataset: Record<string, string>
    attrs = new Map<string, string>()
    isConnected = true
    parentElement: any = null
    children: FakeHTMLElement[] = []
    offsetWidth = 360
    offsetHeight = 52
    sheet = sheet
    textContent = ''
    constructor(tagName: string, testid: string, parent: any = null) {
      this.tagName = tagName
      this.dataset = testid ? { testid } : {}
      this.parentElement = parent
    }
    get childElementCount() { return this.children.length }
    setAttribute(k: string, v: string) { this.attrs.set(k, v) }
    getAttribute(k: string) { return this.attrs.get(k) ?? null }
    removeAttribute(k: string) { this.attrs.delete(k) }
    hasAttribute(k: string) { return this.attrs.has(k) }
    matches(sel: string) {
      const id = this.dataset.testid || ''
      if (sel.includes('raise-') && sel.includes('lift-') && !sel.includes('radio-next-')) return false
      if (sel.includes('radio-next-') && id.startsWith('radio-next-')) return true
      if (sel.includes('settings-page') && !sel.includes('item-')) return false
      if (sel.includes('item-') && id.startsWith('item-')) return true
      return false
    }
    querySelectorAll(sel: string) { return this.children.filter((c) => c.matches(sel)) }
    querySelector() { return null }
    remove() { this.isConnected = false }
  }

  const root = new FakeHTMLElement('HTML', '')
  const styleNodes: FakeHTMLElement[] = []
  const doc = {
    documentElement: root,
    head: { append: (el: FakeHTMLElement) => { styleNodes.push(el) } },
    createElement: (tag: string) => new FakeHTMLElement(tag.toUpperCase(), ''),
    addEventListener() {},
  }

  return {
    FakeHTMLElement,
    FakeResizeObserver,
    FakeMutationObserver,
    doc,
    root,
    rules,
    observedResize,
    fireResize: (els: FakeHTMLElement[], w: number, h: number) => {
      resizeCb?.(els.map((el) => ({ target: el, borderBoxSize: [{ inlineSize: w, blockSize: h }] })))
    },
    fireMutations: (added: FakeHTMLElement[], removed: FakeHTMLElement[]) => {
      for (const m of mutationCbs) if (m.childList) m.cb([{ addedNodes: added, removedNodes: removed }])
    },
  }
}

test('paintControls shares bounded CSS rules across 100 radio-next rows and frees them on unmount', () => {
  const g = globalThis as any
  const prev = {
    document: g.document,
    window: g.window,
    HTMLElement: g.HTMLElement,
    ResizeObserver: g.ResizeObserver,
    MutationObserver: g.MutationObserver,
    Node: g.Node,
    getComputedStyle: g.getComputedStyle,
  }
  const fake = createFakeDOM()
  g.document = fake.doc
  g.window = { choirWeb: { masks: ['AA==', 'BB==', 'CC=='] } }
  g.HTMLElement = fake.FakeHTMLElement
  g.ResizeObserver = fake.FakeResizeObserver
  g.MutationObserver = fake.FakeMutationObserver
  g.Node = { ELEMENT_NODE: 1 }
  g.getComputedStyle = () => ({ rowGap: '0px', getPropertyValue: () => '' })

  try {
    paintControls('rothko', '#3A070B', '#560D13', '#F4ECE2;#D6BEA6;#27B2AA;#E8C67D;#1A1210;#2E7D32;#C62828', false)

    // Mount 100 radio-next rows (60 at 360x52, 40 at 360x72)
    const rows: any[] = []
    for (let i = 0; i < 100; i++) {
      const row = new fake.FakeHTMLElement('DIV', `radio-next-${i}`, fake.root)
      rows.push(row)
      fake.root.children.push(row)
    }
    fake.fireMutations(rows, [])
    fake.fireResize(rows.slice(0, 60), 360, 52)
    fake.fireResize(rows.slice(60), 360, 72)

    // Every row is painted with a shared data-rothko rule id
    expect(rows.every((r) => r.hasAttribute('data-rothko'))).toBe(true)
    // 7 seeds * 2 heights = 14 shared rules (<= 15, NOT 100!)
    expect(fake.rules.length).toBeLessThanOrEqual(14)
    expect(fake.rules.length).toBe(14)
    // Adjacent rows have distinct contours, while i and i+7 of same height share the exact rule id
    expect(rows[0].getAttribute('data-rothko')).not.toBe(rows[1].getAttribute('data-rothko'))
    expect(rows[0].getAttribute('data-rothko')).toBe(rows[7].getAttribute('data-rothko'))
    expect(rows[60].getAttribute('data-rothko')).toBe(rows[67].getAttribute('data-rothko'))

    // Resizing all 100 rows to a new width replaces the rules without leaking old ones
    fake.fireResize(rows.slice(0, 60), 400, 52)
    fake.fireResize(rows.slice(60), 400, 72)
    expect(fake.rules.length).toBe(14)

    // Unmounting all 100 rows drops all 14 shared rules cleanly
    for (const r of rows) r.isConnected = false
    fake.root.children = []
    fake.fireMutations([], rows)
    expect(fake.rules.length).toBe(0)
    expect(fake.observedResize.size).toBe(0)
  } finally {
    Object.assign(g, prev)
  }
})
