/* ==========================================================================
   RingScope · dashboard application
   Vanilla JS, no build step, no dependencies.

   Two backends implement the same interface:
     · live  – talks to the ringd HTTP API
     · demo  – a browser-side mirror of the Go ring, so the dashboard also
               works as a static page (GitHub Pages, file://, offline)
   ========================================================================== */
(() => {
'use strict';

/* --------------------------------------------------------------------------
   1. Constants & small utilities
   -------------------------------------------------------------------------- */
const TAU = Math.PI * 2;
const TWO64 = 2 ** 64;

const PALETTE = [
  '#7c9fff', '#5ee2b0', '#f6c85f', '#ff7e9d', '#b58cff', '#59d0ff',
  '#ffa15c', '#9be564', '#ff6b6b', '#4dd6c1', '#d4a5ff', '#ffd166',
];

const VIEW_META = {
  overview:   { title: 'Overview',   subtitle: 'Ring health at a glance' },
  topology:   { title: 'Topology',   subtitle: 'Nodes, weights and health on the ring' },
  router:     { title: 'Router',     subtitle: 'Resolve a key to its primary and replicas' },
  playground: { title: 'Playground', subtitle: 'Measure key movement before you change production' },
  cache:      { title: 'Cache',      subtitle: 'Exercise the replicated cache through the cluster' },
};

const $  = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => [...root.querySelectorAll(sel)];

const esc = (value) => String(value).replace(/[&<>"']/g, (ch) => ({
  '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
}[ch]));

const fmtInt = (n) => Number(n || 0).toLocaleString('en-US');
const fmtPct = (v, digits = 1) => `${(Number(v || 0) * 100).toFixed(digits)}%`;
const fmtNum = (v, digits = 1) => Number(v || 0).toFixed(digits);
const clamp = (v, lo, hi) => Math.min(hi, Math.max(lo, v));
const nowTime = () => new Date().toLocaleTimeString('en-GB', { hour12: false });
const sum = (arr) => arr.reduce((a, b) => a + b, 0);

function debounce(fn, ms) {
  let timer;
  return (...args) => {
    clearTimeout(timer);
    timer = setTimeout(() => fn(...args), ms);
  };
}

let toastTimer;
function toast(message, kind = 'info') {
  const node = $('#toast');
  node.textContent = message;
  node.className = `toast toast--${kind} is-visible`;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => node.classList.remove('is-visible'), 3200);
}

/* --------------------------------------------------------------------------
   2. State
   -------------------------------------------------------------------------- */
const state = {
  mode: 'demo',            // 'live' | 'demo'
  backend: null,
  version: 'v0.3.0',
  view: 'overview',
  nodes: [],               // NodeInfo[]
  points: [],              // [{node, fraction, index}]
  ringConfig: null,        // RingConfig
  stats: null,             // ClusterStats
  colorMap: new Map(),
  routeResult: null,
  routeKey: null,
  routeHistory: [],
  cacheLog: [],
  simulation: null,
  refreshing: false,
};

function colorFor(node) {
  if (state.colorMap.has(node)) return state.colorMap.get(node);
  // Nodes outside the current topology (e.g. a simulated "after" ring)
  // still get a stable colour derived from their id.
  return PALETTE[Number(hash64(node) % 12n)];
}

function rebuildColors() {
  const ids = [...new Set(state.nodes.map((n) => n.id))].sort();
  state.colorMap = new Map(ids.map((id, i) => [id, PALETTE[i % PALETTE.length]]));
}

/* --------------------------------------------------------------------------
   3. Ring math shared by the demo backend and the canvases
   -------------------------------------------------------------------------- */
const MASK64 = (1n << 64n) - 1n;
const MURMUR_M = 0xc6a4a7935bd1e995n;
const MURMUR_R = 47n;
const UTF8 = new TextEncoder();

// murmur64A is a faithful JS port of MurmurHash64A, the hash behind the Go
// package's Murmur3 hasher, so the browser demo spreads vnodes just as well
// as the real ring.
function murmur64A(str, seed = 0n) {
  const bytes = UTF8.encode(str);
  let h = (seed ^ (BigInt(bytes.length) * MURMUR_M)) & MASK64;
  let i = 0;
  for (; i + 8 <= bytes.length; i += 8) {
    let k = 0n;
    for (let j = 7; j >= 0; j--) k = (k << 8n) | BigInt(bytes[i + j]);
    k = (k * MURMUR_M) & MASK64;
    k ^= k >> MURMUR_R;
    k = (k * MURMUR_M) & MASK64;
    h ^= k;
    h = (h * MURMUR_M) & MASK64;
  }
  const tail = bytes.length - i;
  for (let j = tail - 1; j >= 0; j--) h ^= BigInt(bytes[i + j]) << BigInt(8 * j);
  if (tail > 0) h = (h * MURMUR_M) & MASK64;
  h ^= h >> MURMUR_R;
  h = (h * MURMUR_M) & MASK64;
  h ^= h >> MURMUR_R;
  return h;
}

const hash64 = (str) => murmur64A(str);

const fractionOfHash = (h) => Number(h) / TWO64;

function angleOf(fraction) {
  return fraction * TAU - Math.PI / 2;
}

// searchIndex returns the index of the first point at or after h, wrapping
// to 0. Points must be sorted by hash.
function searchIndex(points, h) {
  let lo = 0;
  let hi = points.length;
  while (lo < hi) {
    const mid = (lo + hi) >> 1;
    if (points[mid].h < h) lo = mid + 1;
    else hi = mid;
  }
  return lo === points.length ? 0 : lo;
}

function ownerOf(points, h) {
  if (!points.length) return null;
  return points[searchIndex(points, h)].node;
}

function firstPointForNode(points, fromFraction, node) {
  const n = points.length;
  if (!n) return null;
  const start = searchIndex(points, BigInt(Math.floor(fromFraction * TWO64)));
  for (let i = 0; i < n; i++) {
    const p = points[(start + i) % n];
    if (p.node === node) return p;
  }
  return null;
}

function summarizeDistribution(nodes, samples = 0) {
  const totalError = sum(nodes.map((n) => Math.abs(n.error)));
  const sq = sum(nodes.map((n) => n.error * n.error));
  const maxDev = nodes.reduce((m, n) => Math.max(m, Math.abs(n.error)), 0);
  const entropy = nodes.length > 1
    ? -sum(nodes.filter((n) => n.share > 0).map((n) => n.share * Math.log2(n.share))) / Math.log2(nodes.length)
    : 1;
  return {
    samples,
    nodes,
    stdDev: Math.sqrt(sq / Math.max(1, nodes.length)),
    maxDeviation: maxDev,
    balanceScore: Math.max(0, 100 * (1 - totalError / 2)),
    chiSquare: 0,
    dof: Math.max(0, nodes.length - 1),
    entropy,
  };
}

/* --------------------------------------------------------------------------
   4. Demo ring – a browser mirror of the Go ring (FNV-1a hasher)
   -------------------------------------------------------------------------- */
class DemoRing {
  constructor(replicas = 150) {
    this.replicas = replicas;
    this.nodes = new Map(); // id -> {id, weight}
    this._points = null;
  }

  clone() {
    const copy = new DemoRing(this.replicas);
    for (const [id, node] of this.nodes) copy.nodes.set(id, { ...node });
    return copy;
  }

  addNode(id, weight = 1) {
    if (!id || this.nodes.has(id)) return false;
    this.nodes.set(id, { id, weight: Math.max(1, Math.trunc(weight) || 1) });
    this._points = null;
    return true;
  }

  removeNode(id) {
    const ok = this.nodes.delete(id);
    if (ok) this._points = null;
    return ok;
  }

  setWeight(id, weight) {
    const node = this.nodes.get(id);
    if (!node) return false;
    const next = Math.max(1, Math.trunc(weight) || 1);
    if (node.weight !== next) { node.weight = next; this._points = null; }
    return true;
  }

  points() {
    if (this._points) return this._points;
    const points = [];
    for (const [id, node] of this.nodes) {
      for (let i = 0; i < this.replicas * node.weight; i++) {
        points.push({ h: hash64(`${id}#${i}`), node: id });
      }
    }
    points.sort((a, b) => (a.h < b.h ? -1 : a.h > b.h ? 1 : 0));
    this._points = points;
    return points;
  }

  pointViews() {
    return this.points().map((p, i) => ({
      node: p.node,
      fraction: fractionOfHash(p.h),
      index: i,
    }));
  }

  get(key) {
    return ownerOf(this.points(), hash64(key));
  }

  getN(key, n) {
    const points = this.points();
    if (!points.length || n <= 0) return [];
    const start = searchIndex(points, hash64(key));
    const seen = new Set();
    const out = [];
    for (let i = 0; i < points.length && out.length < n; i++) {
      const p = points[(start + i) % points.length];
      if (!seen.has(p.node)) { seen.add(p.node); out.push(p.node); }
    }
    return out;
  }

  arcDistribution() {
    const points = this.points();
    const totalWeight = [...this.nodes.values()].reduce((s, n) => s + n.weight, 0);
    const arcs = new Map();
    for (let i = 0; i < points.length; i++) {
      const prev = points[(i - 1 + points.length) % points.length].h;
      let len = points[i].h - prev;
      if (len < 0n) len += 1n << 64n;
      arcs.set(points[i].node, (arcs.get(points[i].node) || 0n) + len);
    }
    return [...this.nodes.keys()].sort().map((id) => {
      const node = this.nodes.get(id);
      const arc = Number(arcs.get(id) || 0n) / TWO64;
      const ideal = node.weight / totalWeight;
      return {
        node: id, weight: node.weight, vnodes: this.replicas * node.weight,
        keys: 0, share: arc, ideal, error: arc - ideal, arc,
      };
    });
  }

  sampleDistribution(samples = 10000) {
    const counts = new Map();
    for (let i = 0; i < samples; i++) {
      const owner = this.get(`sample#${i}`);
      if (owner) counts.set(owner, (counts.get(owner) || 0) + 1);
    }
    const totalWeight = [...this.nodes.values()].reduce((s, n) => s + n.weight, 0);
    const nodes = [...this.nodes.keys()].sort().map((id) => {
      const keys = counts.get(id) || 0;
      const share = keys / samples;
      const ideal = this.nodes.get(id).weight / totalWeight;
      return {
        node: id, weight: this.nodes.get(id).weight,
        vnodes: this.replicas * this.nodes.get(id).weight,
        keys, share, ideal, error: share - ideal, arc: 0,
      };
    });
    return summarizeDistribution(nodes, samples);
  }
}

/* --------------------------------------------------------------------------
   5. Demo backend – mirrors the HTTP API surface
   -------------------------------------------------------------------------- */
class DemoBackend {
  constructor() {
    this.replicas = 150;
    this.replicationFactor = 3;
    this.nodeCapacity = 128;
    this.ring = new DemoRing(this.replicas);
    this.zones = new Map();
    this.statuses = new Map();
    this.caches = new Map();
    this.hits = 0;
    this.misses = 0;
    this.sets = 0;

    [['cache-a', 'zone-1'], ['cache-b', 'zone-1'], ['cache-c', 'zone-2'],
     ['cache-d', 'zone-2'], ['cache-e', 'zone-3']]
      .forEach(([id, zone]) => this.addNodeSync(id, zone, 1));
  }

  addNodeSync(id, zone, weight) {
    if (!this.ring.addNode(id, weight)) return;
    this.zones.set(id, zone || 'default');
    this.statuses.set(id, 'up');
    this.caches.set(id, new Map());
  }

  ringConfig() {
    return {
      replicas: this.replicas,
      hasher: 'murmur3 (browser demo)',
      salt: '',
      replicationFactor: this.replicationFactor,
      nodes: this.ring.nodes.size,
      vnodes: this.ring.points().length,
    };
  }

  nodeInfo(id) {
    const node = this.ring.nodes.get(id);
    const cache = this.caches.get(id) || new Map();
    return {
      id,
      zone: this.zones.get(id) || 'default',
      weight: node.weight,
      status: this.statuses.get(id) || 'up',
      vnodes: this.replicas * node.weight,
      items: cache.size,
      capacity: this.nodeCapacity,
      stats: {
        hits: 0, misses: 0, sets: 0, deletes: 0, evictions: 0, expirations: 0,
        items: cache.size, capacity: this.nodeCapacity, hitRate: 0,
      },
    };
  }

  nodeInfos() {
    return [...this.ring.nodes.keys()].sort().map((id) => this.nodeInfo(id));
  }

  requireNode(id) {
    if (!this.ring.nodes.has(id)) throw new Error(`node not found: ${id}`);
  }

  async getRing() {
    return { config: this.ringConfig(), nodes: this.nodeInfos() };
  }

  async getPoints() {
    return { points: this.ring.pointViews(), vnodes: this.ring.points().length };
  }

  async addNode(id, zone, weight) {
    if (!id) throw new Error('node id is required');
    if (this.ring.nodes.has(id)) throw new Error(`node already exists: ${id}`);
    this.addNodeSync(id, zone, weight);
    return this.nodeInfo(id);
  }

  async removeNode(id) {
    this.requireNode(id);
    this.ring.removeNode(id);
    this.zones.delete(id);
    this.statuses.delete(id);
    this.caches.delete(id);
  }

  async setWeight(id, weight) {
    this.requireNode(id);
    this.ring.setWeight(id, weight);
    return this.nodeInfo(id);
  }

  async setStatus(id, status) {
    this.requireNode(id);
    this.statuses.set(id, status);
    return this.nodeInfo(id);
  }

  zoneAwareOrder(candidates) {
    const seen = new Set();
    const first = [];
    const rest = [];
    for (const id of candidates) {
      const zone = this.zones.get(id);
      if (!seen.has(zone)) { seen.add(zone); first.push(id); } else rest.push(id);
    }
    return [...first, ...rest];
  }

  rankByStatus(candidates) {
    const rank = { up: 0, draining: 1, down: 2 };
    return [...candidates].sort(
      (a, b) => rank[this.statuses.get(a)] - rank[this.statuses.get(b)],
    );
  }

  route(key, n = this.replicationFactor) {
    const ringPrimary = this.ring.get(key);
    const keyHash = hash64(key);
    if (!ringPrimary) {
      return { key, primary: '', replicas: [], zones: [], keyHash: Number(keyHash), keyFraction: fractionOfHash(keyHash), failover: false, bounded: false };
    }
    const size = Math.max(1, Math.min(n || this.replicationFactor, this.ring.nodes.size));
    let candidates = this.zoneAwareOrder(this.ring.getN(key, this.ring.nodes.size));
    candidates = this.rankByStatus(candidates);
    const replicas = candidates.slice(0, size).map((id) => ({
      node: id,
      zone: this.zones.get(id),
      status: this.statuses.get(id),
      primary: false,
    }));
    replicas[0].primary = true;
    return {
      key,
      primary: replicas[0].node,
      replicas,
      zones: [...new Set(replicas.map((r) => r.zone))],
      keyHash: Number(keyHash),
      keyFraction: fractionOfHash(keyHash),
      failover: this.statuses.get(ringPrimary) === 'down' && replicas[0].node !== ringPrimary,
      bounded: false,
    };
  }

  ringView(ring) {
    return {
      nodes: [...ring.nodes.keys()].sort(),
      points: ring.pointViews(),
      distribution: summarizeDistribution(ring.arcDistribution()),
    };
  }

  async simulate({ mode, node, weight, keys }) {
    if (!node) throw new Error('node is required');
    const before = this.ring.clone();
    const after = before.clone();
    if (mode === 'add') {
      if (before.nodes.has(node)) throw new Error(`node already exists: ${node}`);
      after.addNode(node, weight);
    } else if (mode === 'remove') {
      if (!before.nodes.has(node)) throw new Error(`node not found: ${node}`);
      after.removeNode(node);
    } else {
      throw new Error('mode must be add or remove');
    }

    const beforePts = before.points();
    const afterPts = after.points();
    let moved = 0;
    const perNode = {};
    for (let i = 0; i < keys; i++) {
      const h = hash64(`simulation:${i}`);
      const oldOwner = ownerOf(beforePts, h);
      const newOwner = ownerOf(afterPts, h);
      if (oldOwner === newOwner) continue;
      moved++;
      perNode[oldOwner] = perNode[oldOwner] || { lost: 0, gained: 0 };
      perNode[newOwner] = perNode[newOwner] || { lost: 0, gained: 0 };
      perNode[oldOwner].lost++;
      perNode[newOwner].gained++;
    }

    const beforeTotal = [...before.nodes.values()].reduce((s, n) => s + n.weight, 0);
    const afterTotal = [...after.nodes.values()].reduce((s, n) => s + n.weight, 0);
    let stay = 0;
    for (const [id, n] of before.nodes) {
      const other = after.nodes.get(id);
      if (other) stay += Math.min(n.weight / beforeTotal, other.weight / afterTotal);
    }

    return {
      mode, node, weight, keys,
      churn: {
        keys, moved, stayed: keys - moved,
        movement: moved / keys,
        theoretical: Math.max(0, 1 - stay),
        perNode,
      },
      before: this.ringView(before),
      after: this.ringView(after),
    };
  }

  async distribution(samples = 10000) {
    return this.ring.sampleDistribution(samples);
  }

  async put(key, value) {
    const route = this.route(key);
    for (const rep of route.replicas) {
      if (rep.status === 'down') continue;
      this.caches.get(rep.node).set(key, value);
      this.sets++;
    }
    return { stored: true, route };
  }

  async get(key) {
    const route = this.route(key);
    for (let i = 0; i < route.replicas.length; i++) {
      const rep = route.replicas[i];
      if (rep.status === 'down') continue;
      const cache = this.caches.get(rep.node);
      if (cache.has(key)) {
        this.hits++;
        return { key, value: cache.get(key), found: true, servedBy: rep.node, fallback: i > 0, route };
      }
    }
    this.misses++;
    return { key, found: false, route };
  }

  async del(key) {
    const route = this.route(key);
    let deleted = false;
    for (const rep of route.replicas) {
      const cache = this.caches.get(rep.node);
      if (cache && cache.delete(key)) deleted = true;
    }
    return { deleted, route };
  }

  async stats() {
    const perNode = this.nodeInfos().map((info) => ({
      ...info, hits: 0, misses: 0, hitRate: 0,
    }));
    const totalItems = perNode.reduce((s, n) => s + n.items, 0);
    const totalHits = this.hits;
    const totalMisses = this.misses;
    return {
      nodes: perNode.length,
      healthy: perNode.filter((n) => n.status === 'up').length,
      down: perNode.filter((n) => n.status === 'down').length,
      draining: perNode.filter((n) => n.status === 'draining').length,
      zones: [...new Set(this.zones.values())].sort(),
      vnodes: this.ring.points().length,
      distribution: summarizeDistribution(this.ring.arcDistribution()),
      ring: this.ringConfig(),
      cache: {
        hits: totalHits, misses: totalMisses, sets: this.sets,
        deletes: 0, evictions: 0, expirations: 0,
        items: totalItems, capacity: perNode.length * this.nodeCapacity,
        hitRate: totalHits + totalMisses > 0 ? totalHits / (totalHits + totalMisses) : 0,
      },
      perNode,
    };
  }

  async exportRing() {
    const nodes = this.nodeInfos();
    return {
      ring: {
        version: 1, replicas: this.replicas, hasher: 'murmur3',
        replicationFactor: this.replicationFactor,
        nodes: nodes.map((n) => ({ id: n.id, weight: n.weight })),
      },
      nodes: nodes.map((n) => ({ id: n.id, zone: n.zone, weight: n.weight, status: n.status })),
    };
  }

  async importRing(snapshot) {
    if (!snapshot || !Array.isArray(snapshot.nodes)) throw new Error('invalid snapshot');
    const replicas = Number(snapshot.ring?.replicas) || this.replicas;
    const fresh = new DemoRing(replicas);
    const zones = new Map();
    const statuses = new Map();
    for (const node of snapshot.nodes) {
      if (!node.id) throw new Error('invalid snapshot: node without id');
      fresh.addNode(node.id, node.weight);
      zones.set(node.id, node.zone || 'default');
      statuses.set(node.id, node.status || 'up');
    }
    this.replicas = replicas;
    this.ring = fresh;
    this.zones = zones;
    this.statuses = statuses;
    this.caches = new Map([...fresh.nodes.keys()].map((id) => [id, new Map()]));
  }
}

/* --------------------------------------------------------------------------
   6. Live backend – talks to the ringd HTTP API
   -------------------------------------------------------------------------- */
class LiveBackend {
  constructor() {
    this.base = '';
  }

  async request(path, options = {}) {
    const res = await fetch(this.base + path, {
      headers: { 'Content-Type': 'application/json' },
      ...options,
    });
    const text = await res.text();
    let body = null;
    if (text) {
      try { body = JSON.parse(text); } catch { body = text; }
    }
    if (!res.ok) {
      const message = body && body.error && body.error.message
        ? body.error.message
        : `${res.status} ${res.statusText}`;
      const err = new Error(message);
      err.status = res.status;
      err.body = body;
      throw err;
    }
    return body;
  }

  async getRing() { return this.request('/api/v1/ring'); }
  async getPoints() { return this.request('/api/v1/ring/points'); }

  async addNode(id, zone, weight) {
    return this.request('/api/v1/ring/nodes', {
      method: 'POST',
      body: JSON.stringify({ id, zone, weight }),
    });
  }

  async removeNode(id) {
    return this.request(`/api/v1/ring/nodes/${encodeURIComponent(id)}`, { method: 'DELETE' });
  }

  async setWeight(id, weight) {
    return this.request(`/api/v1/ring/nodes/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ weight }),
    });
  }

  async setStatus(id, status) {
    return this.request(`/api/v1/ring/nodes/${encodeURIComponent(id)}`, {
      method: 'PATCH',
      body: JSON.stringify({ status }),
    });
  }

  async route(key, n) {
    const params = new URLSearchParams({ key, n: String(n || 0) });
    return this.request(`/api/v1/route?${params}`);
  }

  async distribution(samples) {
    return this.request(`/api/v1/distribution?samples=${encodeURIComponent(samples)}`);
  }

  async simulate({ mode, node, weight, keys }) {
    const params = new URLSearchParams({ mode, node, weight: String(weight), keys: String(keys) });
    return this.request(`/api/v1/simulate?${params}`);
  }

  async put(key, value) {
    return this.request(`/api/v1/cache/${encodeURIComponent(key)}`, {
      method: 'PUT',
      body: JSON.stringify({ value }),
    });
  }

  async get(key) {
    try {
      return await this.request(`/api/v1/cache/${encodeURIComponent(key)}`);
    } catch (err) {
      if (err.status === 404 && err.body && typeof err.body === 'object') {
        return { ...err.body, found: false };
      }
      throw err;
    }
  }

  async del(key) {
    return this.request(`/api/v1/cache/${encodeURIComponent(key)}`, { method: 'DELETE' });
  }

  async stats() { return this.request('/api/v1/stats'); }

  async exportRing() { return this.request('/api/v1/export'); }

  async importRing(snapshot) {
    return this.request('/api/v1/import', {
      method: 'POST',
      body: JSON.stringify(snapshot),
    });
  }
}

/* --------------------------------------------------------------------------
   7. Ring canvas rendering
   -------------------------------------------------------------------------- */
function drawRing(canvas, points, opts = {}) {
  if (!canvas) return;
  const rect = canvas.getBoundingClientRect();
  const size = Math.max(220, Math.round(rect.width || canvas.width || 320));
  const dpr = window.devicePixelRatio || 1;
  canvas.width = Math.round(size * dpr);
  canvas.height = Math.round(size * dpr);
  const ctx = canvas.getContext('2d');
  ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
  ctx.clearRect(0, 0, size, size);

  const cx = size / 2;
  const cy = size / 2;
  const radius = size * 0.355;
  const band = Math.max(9, size * 0.052);

  // Backdrop rings.
  ctx.save();
  ctx.strokeStyle = 'rgba(147, 161, 186, 0.10)';
  ctx.lineWidth = 1;
  for (const factor of [0.72, 1.14]) {
    ctx.beginPath();
    ctx.arc(cx, cy, radius * factor, 0, TAU);
    ctx.stroke();
  }
  ctx.restore();

  if (!points.length) {
    ctx.fillStyle = 'rgba(147, 161, 186, 0.6)';
    ctx.font = '13px Inter, sans-serif';
    ctx.textAlign = 'center';
    ctx.fillText('empty ring', cx, cy);
    return;
  }

  const n = points.length;

  // Ownership arcs: the arc ending at point i belongs to point i.
  ctx.lineCap = 'butt';
  const epsilon = 0.0008; // overlap neighbours slightly to hide seams
  for (let i = 0; i < n; i++) {
    const from = points[(i - 1 + n) % n].fraction;
    const to = points[i].fraction;
    let a0 = angleOf(from);
    let a1 = angleOf(to) + epsilon;
    if (a1 <= a0) a1 += TAU;
    ctx.beginPath();
    ctx.strokeStyle = colorFor(points[i].node);
    ctx.globalAlpha = 0.82;
    ctx.lineWidth = band;
    ctx.arc(cx, cy, radius, a0, a1);
    ctx.stroke();
  }
  ctx.globalAlpha = 1;

  // Inner sheen.
  ctx.beginPath();
  ctx.arc(cx, cy, radius - band / 2 - 2, 0, TAU);
  ctx.strokeStyle = 'rgba(8, 11, 18, 0.55)';
  ctx.lineWidth = 2;
  ctx.stroke();

  // Node labels at the widest arc of each node.
  if (size >= 300 && opts.labels !== false) {
    const spans = new Map();
    for (let i = 0; i < n; i++) {
      const from = points[(i - 1 + n) % n].fraction;
      const to = points[i].fraction;
      const span = to - from + (to <= from ? 1 : 0);
      const node = points[i].node;
      const cur = spans.get(node);
      if (!cur || span > cur.span) spans.set(node, { span, mid: (from + span / 2) % 1 });
    }
    if (spans.size <= 10) {
      ctx.font = '600 10px Inter, sans-serif';
      ctx.textBaseline = 'middle';
      for (const [node, info] of spans) {
        const a = angleOf(info.mid);
        const lx = cx + Math.cos(a) * (radius + band / 2 + 16);
        const ly = cy + Math.sin(a) * (radius + band / 2 + 16);
        ctx.fillStyle = colorFor(node);
        ctx.textAlign = Math.cos(a) >= 0 ? 'left' : 'right';
        ctx.fillText(node, lx, ly);
      }
    }
  }

  // Key highlight.
  if (opts.highlight && Number.isFinite(opts.highlight.fraction)) {
    const { fraction, primary, replicas = [] } = opts.highlight;
    const a = angleOf(fraction);

    ctx.save();
    ctx.setLineDash([2, 6]);
    ctx.strokeStyle = 'rgba(231, 238, 251, 0.35)';
    ctx.lineWidth = 1.2;
    ctx.beginPath();
    ctx.moveTo(cx + Math.cos(a) * 10, cy + Math.sin(a) * 10);
    ctx.lineTo(cx + Math.cos(a) * (radius - band / 2 - 10), cy + Math.sin(a) * (radius - band / 2 - 10));
    ctx.stroke();
    ctx.restore();

    // Key marker outside the band.
    const kx = cx + Math.cos(a) * (radius + band / 2 + 13);
    const ky = cy + Math.sin(a) * (radius + band / 2 + 13);
    ctx.save();
    ctx.shadowColor = '#6ee7ff';
    ctx.shadowBlur = 14;
    ctx.fillStyle = '#e7eefb';
    ctx.beginPath();
    ctx.arc(kx, ky, 4.5, 0, TAU);
    ctx.fill();
    ctx.restore();

    const drawMarker = (node, ringed) => {
      const p = firstPointForNode(points, fraction, node);
      if (!p) return;
      const ma = angleOf(p.fraction);
      const mx = cx + Math.cos(ma) * radius;
      const my = cy + Math.sin(ma) * radius;
      ctx.beginPath();
      ctx.arc(mx, my, ringed ? 5.5 : 8, 0, TAU);
      if (ringed) {
        ctx.strokeStyle = colorFor(node);
        ctx.lineWidth = 2;
        ctx.stroke();
      } else {
        ctx.fillStyle = colorFor(node);
        ctx.shadowColor = colorFor(node);
        ctx.shadowBlur = 16;
        ctx.fill();
        ctx.shadowBlur = 0;
      }
    };
    replicas.forEach((node) => { if (node !== primary) drawMarker(node, true); });
    if (primary) drawMarker(primary, false);
  }

  // Centre read-out.
  ctx.textAlign = 'center';
  ctx.fillStyle = '#e7eefb';
  ctx.font = `650 ${Math.round(size * 0.06)}px Inter, sans-serif`;
  ctx.fillText(String(new Set(points.map((p) => p.node)).size), cx, cy - 6);
  ctx.fillStyle = 'rgba(147, 161, 186, 0.85)';
  ctx.font = `500 ${Math.round(size * 0.028)}px Inter, sans-serif`;
  ctx.fillText('nodes', cx, cy + Math.round(size * 0.028));
  ctx.fillStyle = 'rgba(147, 161, 186, 0.55)';
  ctx.fillText(`${fmtInt(points.length)} vnodes`, cx, cy + Math.round(size * 0.058));
}

function attachRingHover(canvas, tooltip, getPoints) {
  if (!canvas || !tooltip) return;
  const hide = () => { tooltip.hidden = true; };
  canvas.addEventListener('mouseleave', hide);
  canvas.addEventListener('mousemove', (ev) => {
    const points = getPoints();
    if (!points || !points.length) { hide(); return; }
    const rect = canvas.getBoundingClientRect();
    const x = ev.clientX - rect.left;
    const y = ev.clientY - rect.top;
    const cx = rect.width / 2;
    const cy = rect.height / 2;
    const dx = x - cx;
    const dy = y - cy;
    const dist = Math.hypot(dx, dy);
    const radius = rect.width * 0.355;
    const band = Math.max(9, rect.width * 0.052);
    if (Math.abs(dist - radius) > band) { hide(); return; }

    const fraction = ((Math.atan2(dy, dx) + Math.PI / 2) / TAU + 1) % 1;
    let nearest = points[0];
    let best = Infinity;
    for (const p of points) {
      const d = Math.min(Math.abs(p.fraction - fraction), 1 - Math.abs(p.fraction - fraction));
      if (d < best) { best = d; nearest = p; }
    }
    tooltip.hidden = false;
    tooltip.innerHTML = `<strong style="color:${colorFor(nearest.node)}">${esc(nearest.node)}</strong> · vnode #${nearest.index}`;
    tooltip.style.left = `${x}px`;
    tooltip.style.top = `${y}px`;
  });
}

/* --------------------------------------------------------------------------
   8. Shared renderers
   -------------------------------------------------------------------------- */
function renderDistribution(container, distribution, compact = false) {
  if (!container) return;
  const nodes = distribution && distribution.nodes ? distribution.nodes : [];
  if (!nodes.length) {
    container.innerHTML = '<p class="empty">Nothing on the ring yet.</p>';
    return;
  }
  container.innerHTML = nodes.map((load) => `
    <div class="dist-row">
      <span class="dist-name" title="${esc(load.node)}">
        <strong style="color:${colorFor(load.node)}">${esc(load.node)}</strong>
      </span>
      <span class="dist-track">
        <span class="dist-fill" style="width:${(load.share * 100).toFixed(2)}%;background:${colorFor(load.node)}"></span>
        <span class="dist-ideal" style="left:calc(${(load.ideal * 100).toFixed(2)}% - 1px)" title="ideal ${fmtPct(load.ideal)}"></span>
      </span>
      <span class="dist-value">${fmtPct(load.share)}</span>
    </div>`).join('');
  if (compact) container.classList.add('dist--compact');
}

function renderLegend(container) {
  if (!container) return;
  const nodes = state.nodes || [];
  if (!nodes.length) { container.innerHTML = ''; return; }
  const loads = new Map(
    (state.stats?.distribution?.nodes || []).map((l) => [l.node, l]),
  );
  container.innerHTML = nodes.map((node) => {
    const load = loads.get(node.id);
    return `
      <span class="legend-item">
        <span class="legend-dot" style="background:${colorFor(node.id)}"></span>
        <strong>${esc(node.id)}</strong>
        ${load ? `<span class="legend-share">${fmtPct(load.share)}</span>` : ''}
      </span>`;
  }).join('');
}

function renderStatusChip(status) {
  const cls = { up: 'chip--up', down: 'chip--down', draining: 'chip--draining' }[status] || '';
  return `<span class="chip ${cls}"><span class="chip-dot"></span>${esc(status)}</span>`;
}

function renderRouteResult(container, route) {
  if (!container) return;
  if (!route || !route.replicas.length) {
    container.innerHTML = '<p class="empty">No nodes on the ring yet.</p>';
    return;
  }
  const replicas = route.replicas.map((rep, i) => `
    <div class="replica-row ${rep.primary ? 'is-primary' : ''}">
      <span class="replica-rank">#${i + 1}</span>
      <span class="node-name" style="flex:1">
        <span class="node-dot" style="background:${colorFor(rep.node)}"></span>
        ${esc(rep.node)}
      </span>
      <span class="replica-zone">${esc(rep.zone)}</span>
      ${renderStatusChip(rep.status)}
      ${rep.primary ? '<span class="pill pill--accent">primary</span>' : ''}
    </div>`).join('');

  const meta = [];
  if (route.failover) meta.push('<span class="pill pill--warn">failover</span>');
  if (route.bounded) meta.push('<span class="pill pill--accent">bounded load</span>');
  meta.push(`<span class="pill">${route.zones.length} zone${route.zones.length === 1 ? '' : 's'}</span>`);

  container.innerHTML = `
    <div class="result-card fade-in">
      <div class="result-primary">
        <div>
          <div class="result-label">Primary owner</div>
          <span class="node-name" style="font-size:16px">
            <span class="node-dot" style="background:${colorFor(route.primary)}"></span>
            ${esc(route.primary || 'none')}
          </span>
        </div>
        <div class="result-meta">${meta.join('')}</div>
      </div>
      <div>
        <div class="result-label" style="margin-bottom:8px">Replica set</div>
        <div class="replica-list">${replicas}</div>
      </div>
    </div>`;
}

/* --------------------------------------------------------------------------
   9. Data loading
   -------------------------------------------------------------------------- */
async function refreshData({ silent = false } = {}) {
  if (state.refreshing || !state.backend) return;
  state.refreshing = true;
  try {
    const [ringData, pointData, stats] = await Promise.all([
      state.backend.getRing(),
      state.backend.getPoints(),
      state.backend.stats(),
    ]);
    state.nodes = ringData.nodes || [];
    state.ringConfig = ringData.config || null;
    state.points = pointData.points || [];
    state.stats = stats;
    rebuildColors();
    renderOverview();
    renderTopology();
    renderRingSettings();
    if (!silent) renderRouterCanvas();
  } catch (err) {
    if (!silent) toast(err.message || 'failed to load ring', 'error');
    console.error(err);
  } finally {
    state.refreshing = false;
  }
}

/* --------------------------------------------------------------------------
   10. Overview view
   -------------------------------------------------------------------------- */
function renderOverview() {
  const stats = state.stats;
  if (!stats) return;
  const dist = stats.distribution || {};

  $('#stat-nodes').textContent = fmtInt(stats.nodes);
  $('#stat-nodes-sub').textContent =
    `${(stats.zones || []).length} zones · ${stats.healthy} healthy${stats.down ? ` · ${stats.down} down` : ''}`;
  $('#stat-vnodes').textContent = fmtInt(stats.vnodes);
  $('#stat-vnodes-sub').textContent =
    `${stats.ring?.replicas ?? '–'} replicas · ${stats.ring?.hasher ?? '–'}`;
  $('#stat-balance').textContent = dist.balanceScore != null ? fmtNum(dist.balanceScore) : '–';
  $('#stat-balance-sub').textContent =
    `max deviation ${fmtPct(dist.maxDeviation || 0)}`;
  $('#stat-hitrate').textContent = fmtPct(stats.cache?.hitRate || 0);
  $('#stat-hitrate-sub').textContent =
    `${fmtInt(stats.cache?.hits)} hits · ${fmtInt(stats.cache?.misses)} misses`;

  drawRing($('#ring-canvas'), state.points, { labels: true });
  renderLegend($('#ring-legend'));
  renderDistribution($('#distribution-list'), dist);

  const chips = [];
  if (stats.healthy) chips.push(`<span class="chip chip--up"><span class="chip-dot"></span>${stats.healthy} up</span>`);
  if (stats.draining) chips.push(`<span class="chip chip--draining"><span class="chip-dot"></span>${stats.draining} draining</span>`);
  if (stats.down) chips.push(`<span class="chip chip--down"><span class="chip-dot"></span>${stats.down} down</span>`);
  for (const zone of stats.zones || []) chips.push(`<span class="chip">${esc(zone)}</span>`);
  if (!chips.length) chips.push('<span class="chip">no nodes</span>');
  $('#health-chips').innerHTML = chips.join('');
  $('#health-hint').textContent = `${stats.ring?.replicationFactor ?? '–'}× replication`;

  const mini = [
    ['Ring hasher', esc(stats.ring?.hasher || '–')],
    ['Replication factor', stats.ring?.replicationFactor ?? '–'],
    ['Items cached', `${fmtInt(stats.cache?.items)} / ${fmtInt(stats.cache?.capacity)}`],
    ['Evictions', fmtInt(stats.cache?.evictions)],
    ['Arc entropy', dist.entropy != null ? fmtNum(dist.entropy, 3) : '–'],
    ['Std deviation', dist.stdDev != null ? fmtPct(dist.stdDev, 2) : '–'],
  ];
  $('#overview-mini').innerHTML = mini.map(
    ([label, value]) => `<div class="mini-stat"><span>${label}</span><strong>${value}</strong></div>`,
  ).join('');
}

/* --------------------------------------------------------------------------
   11. Topology view
   -------------------------------------------------------------------------- */
const ICONS = {
  power: '<svg viewBox="0 0 16 16"><path d="M8 1.5a.75.75 0 0 1 .75.75v5a.75.75 0 0 1-1.5 0v-5A.75.75 0 0 1 8 1.5z"/><path d="M4.6 3.6a.75.75 0 0 1-.1 1.06 5 5 0 1 0 7 0 .75.75 0 1 1 .96-1.15 6.5 6.5 0 1 1-8.92 0 .75.75 0 0 1 1.06.1z"/></svg>',
  drain: '<svg viewBox="0 0 16 16"><path d="M8 1.5a.75.75 0 0 1 .75.75v7.6l2.2-2.2a.75.75 0 0 1 1.06 1.06l-3.48 3.48a.75.75 0 0 1-1.06 0L3.99 8.71A.75.75 0 0 1 5.05 7.65l2.2 2.2V2.25A.75.75 0 0 1 8 1.5zM2.5 13.25a.75.75 0 0 1 .75-.75h9.5a.75.75 0 0 1 0 1.5h-9.5a.75.75 0 0 1-.75-.75z"/></svg>',
  trash: '<svg viewBox="0 0 16 16"><path d="M6.5 1.5a.75.75 0 0 0-.75.75V3H3.25a.75.75 0 0 0 0 1.5h.55l.55 8.15c.03.5.45.85.95.85h5.4c.5 0 .92-.35.95-.85l.55-8.15h.55a.75.75 0 0 0 0-1.5H10.25v-.75a.75.75 0 0 0-.75-.75h-3zM8 6v6a.75.75 0 0 1-1.5 0V6A.75.75 0 0 1 8 6zm2.25-.75a.75.75 0 0 0-.75.75v6a.75.75 0 0 0 1.5 0V6a.75.75 0 0 0-.75-.75z"/></svg>',
};

function renderTopology() {
  const tbody = $('#nodes-tbody');
  if (!tbody) return;
  if (!state.nodes.length) {
    tbody.innerHTML = '<tr><td colspan="7" class="empty">No nodes yet. Add one to start the ring.</td></tr>';
    return;
  }
  tbody.innerHTML = state.nodes.map((node) => `
    <tr data-id="${esc(node.id)}">
      <td>
        <span class="node-name">
          <span class="node-dot" style="background:${colorFor(node.id)}"></span>
          ${esc(node.id)}
        </span>
      </td>
      <td>${esc(node.zone)}</td>
      <td>
        <input class="weight-input" data-id="${esc(node.id)}" type="number"
               min="1" step="1" value="${node.weight}" aria-label="weight of ${esc(node.id)}"
               style="width:64px;padding:4px 7px;font-size:12px">
      </td>
      <td>${renderStatusChip(node.status)}</td>
      <td class="right mono">${fmtInt(node.vnodes)}</td>
      <td class="right mono">${fmtInt(node.items)}</td>
      <td class="right">
        <span class="actions-cell">
          <button class="icon-btn" data-action="toggle" data-id="${esc(node.id)}"
                  title="${node.status === 'down' ? 'Recover node' : 'Fail node'}">${ICONS.power}</button>
          <button class="icon-btn" data-action="drain" data-id="${esc(node.id)}"
                  title="${node.status === 'draining' ? 'Resume node' : 'Drain node'}">${ICONS.drain}</button>
          <button class="icon-btn icon-btn--danger" data-action="remove" data-id="${esc(node.id)}"
                  title="Remove node">${ICONS.trash}</button>
        </span>
      </td>
    </tr>`).join('');
}

function renderRingSettings() {
  const dl = $('#ring-settings');
  if (!dl || !state.ringConfig) return;
  const cfg = state.ringConfig;
  const rows = [
    ['Hasher', esc(cfg.hasher)],
    ['Replicas / node', cfg.replicas],
    ['Replication factor', cfg.replicationFactor],
    ['Virtual nodes', fmtInt(cfg.vnodes)],
    ['Salt', cfg.salt ? esc(cfg.salt) : '<span style="color:var(--text-faint)">none</span>'],
  ];
  dl.innerHTML = rows.map(([k, v]) => `<dt>${k}</dt><dd>${v}</dd>`).join('');
}

/* --------------------------------------------------------------------------
   12. Router view
   -------------------------------------------------------------------------- */
async function routeKey(key, n) {
  if (!key) return;
  try {
    const route = await state.backend.route(key, n);
    state.routeResult = route;
    state.routeKey = key;
    renderRouteResult($('#route-result'), route);
    renderRouterCanvas();
    state.routeHistory.unshift({ key, primary: route.primary, time: nowTime() });
    state.routeHistory = state.routeHistory.slice(0, 8);
    renderRouteHistory();
  } catch (err) {
    toast(err.message, 'error');
  }
}

function renderRouteHistory() {
  const box = $('#route-history');
  if (!box) return;
  if (!state.routeHistory.length) {
    box.innerHTML = '<p class="empty">No lookups yet.</p>';
    return;
  }
  box.innerHTML = state.routeHistory.map((item) => `
    <div class="history-row" data-key="${esc(item.key)}" title="Route ${esc(item.key)} again">
      <span class="history-key">${esc(item.key)}</span>
      <span class="history-node">
        <span class="node-dot" style="background:${colorFor(item.primary)};display:inline-block;margin-right:6px"></span>
        ${esc(item.primary)}
      </span>
      <span class="history-time">${item.time}</span>
    </div>`).join('');
}

function renderRouterCanvas() {
  const canvas = $('#router-canvas');
  if (!canvas) return;
  const route = state.routeResult;
  const highlight = route && Number.isFinite(route.keyFraction)
    ? {
        fraction: route.keyFraction,
        primary: route.primary,
        replicas: route.replicas.map((r) => r.node),
      }
    : null;
  drawRing(canvas, state.points, { labels: false, highlight });
  $('#router-hint').textContent = route
    ? `key “${state.routeKey}” → ${route.primary}`
    : 'route a key to highlight it';
}

/* --------------------------------------------------------------------------
   13. Playground view
   -------------------------------------------------------------------------- */
async function runSimulation() {
  const mode = $('#sim-mode').value;
  const node = $('#sim-node').value.trim();
  const weight = clamp(parseInt($('#sim-weight').value, 10) || 1, 1, 1000);
  const keys = clamp(parseInt($('#sim-keys').value, 10) || 50000, 100, 1000000);
  if (!node) { toast('node id is required', 'error'); return; }

  const button = $('#sim-form button[type="submit"]');
  button.disabled = true;
  try {
    const sim = await state.backend.simulate({ mode, node, weight, keys });
    state.simulation = sim;
    renderSimulation(sim);
  } catch (err) {
    toast(err.message, 'error');
  } finally {
    button.disabled = false;
  }
}

function renderSimulation(sim) {
  const result = $('#sim-result');
  const report = $('#sim-report');
  result.hidden = false;
  report.hidden = false;

  // Use one colour map for both rings so nodes keep distinct colours
  // across the before/after pair.
  withColorMap([...sim.before.nodes, ...sim.after.nodes], () => {
    $('#sim-before-label').textContent = `${sim.before.nodes.length} nodes · balance ${fmtNum(sim.before.distribution.balanceScore)}`;
    $('#sim-after-label').textContent = `${sim.after.nodes.length} nodes · balance ${fmtNum(sim.after.distribution.balanceScore)}`;

    drawRing($('#sim-before-canvas'), sim.before.points, { labels: false });
    drawRing($('#sim-after-canvas'), sim.after.points, { labels: false });

    renderDistribution($('#sim-before-dist'), sim.before.distribution, true);
    renderDistribution($('#sim-after-dist'), sim.after.distribution, true);

    $('#sim-movement').textContent = fmtPct(sim.churn.movement);
    $('#sim-theoretical').textContent = fmtPct(sim.churn.theoretical);
    $('#sim-moved').textContent = `${fmtInt(sim.churn.moved)} / ${fmtInt(sim.churn.stayed)}`;
    $('#sim-balance').textContent = fmtNum(sim.after.distribution.balanceScore);

    const rows = Object.entries(sim.churn.perNode || {})
      .sort((a, b) => (b[1].lost + b[1].gained) - (a[1].lost + a[1].gained))
      .map(([node, mv]) => `
        <tr>
          <td><span class="node-name"><span class="node-dot" style="background:${colorFor(node)}"></span>${esc(node)}</span></td>
          <td class="right mono">${fmtInt(mv.lost)}</td>
          <td class="right mono">${fmtInt(mv.gained)}</td>
        </tr>`).join('');
    $('#sim-table').innerHTML = rows || '<tr><td colspan="3" class="empty">No keys moved.</td></tr>';
  });
}

// withColorMap runs fn with a colour assignment for exactly the given node
// ids, restoring the previous assignment afterwards.
function withColorMap(ids, fn) {
  const previous = state.colorMap;
  state.colorMap = new Map(
    [...new Set(ids)].sort().map((id, i) => [id, PALETTE[i % PALETTE.length]]),
  );
  try {
    return fn();
  } finally {
    state.colorMap = previous;
  }
}

/* --------------------------------------------------------------------------
   14. Cache view
   -------------------------------------------------------------------------- */
function cacheLogEntry(op, key, detail) {
  state.cacheLog.unshift({ op, key, detail, time: nowTime() });
  state.cacheLog = state.cacheLog.slice(0, 20);
  renderCacheLog();
}

function renderCacheLog() {
  const box = $('#cache-log');
  if (!box) return;
  if (!state.cacheLog.length) {
    box.innerHTML = '<p class="empty">No operations yet.</p>';
    return;
  }
  box.innerHTML = state.cacheLog.map((entry) => `
    <div class="log-row">
      <span class="log-time">${entry.time}</span>
      <span class="log-op log-op--${entry.op.toLowerCase()}">${entry.op}</span>
      <span class="log-key">${esc(entry.key)}</span>
      <span class="log-detail">${esc(entry.detail)}</span>
    </div>`).join('');
}

function renderCacheResult(html) {
  $('#cache-result').innerHTML = html
    ? `<div class="result-card fade-in">${html}</div>`
    : '<p class="empty">PUT, GET or DELETE a key through the cluster.</p>';
}

async function cacheOperation(op) {
  const key = $('#cache-key').value.trim();
  const value = $('#cache-value').value;
  if (!key) { toast('key is required', 'error'); return; }
  try {
    if (op === 'put') {
      const res = await state.backend.put(key, value);
      cacheLogEntry('PUT', key, `→ ${res.route.primary} (+${Math.max(0, res.route.replicas.length - 1)} replicas)`);
      renderCacheResult(`
        <div class="result-primary">
          <div><div class="result-label">Stored on primary</div>
            <span class="node-name" style="font-size:15px"><span class="node-dot" style="background:${colorFor(res.route.primary)}"></span>${esc(res.route.primary)}</span>
          </div>
          <span class="pill pill--ok">stored</span>
        </div>
        <div class="replica-list">
          ${res.route.replicas.map((rep, i) => `
            <div class="replica-row ${i === 0 ? 'is-primary' : ''}">
              <span class="replica-rank">#${i + 1}</span>
              <span class="node-name" style="flex:1"><span class="node-dot" style="background:${colorFor(rep.node)}"></span>${esc(rep.node)}</span>
              ${renderStatusChip(rep.status)}
            </div>`).join('')}
        </div>`);
    } else if (op === 'get') {
      const res = await state.backend.get(key);
      cacheLogEntry('GET', key, res.found ? `hit ${res.servedBy}` : 'miss');
      renderCacheResult(res.found
        ? `<div class="result-primary">
             <div><div class="result-label">Value</div>
               <span class="mono" style="font-size:15px;color:var(--text)">${esc(res.value)}</span>
             </div>
             <span class="pill pill--ok">hit</span>
           </div>
           <div class="result-meta">
             <span class="pill">served by ${esc(res.servedBy)}</span>
             ${res.fallback ? '<span class="pill pill--warn">replica fallback</span>' : ''}
           </div>`
        : `<div class="result-primary">
             <div><div class="result-label">Result</div><span style="color:var(--text-muted)">not cached</span></div>
             <span class="pill pill--danger">miss</span>
           </div>`);
    } else {
      const res = await state.backend.del(key);
      cacheLogEntry('DELETE', key, res.deleted ? 'removed from replicas' : 'not found');
      renderCacheResult(`
        <div class="result-primary">
          <div><div class="result-label">Delete ${esc(key)}</div>
            <span style="color:var(--text-muted)">${res.deleted ? 'removed from all replicas' : 'key was not cached'}</span>
          </div>
          <span class="pill ${res.deleted ? 'pill--ok' : ''}">${res.deleted ? 'deleted' : 'miss'}</span>
        </div>`);
    }
    await refreshData({ silent: true });
  } catch (err) {
    toast(err.message, 'error');
  }
}

/* --------------------------------------------------------------------------
   15. Import / export
   -------------------------------------------------------------------------- */
async function exportRing() {
  try {
    const snapshot = await state.backend.exportRing();
    const blob = new Blob([JSON.stringify(snapshot, null, 2)], { type: 'application/json' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = 'ring-snapshot.json';
    a.click();
    URL.revokeObjectURL(url);
    toast('ring exported', 'success');
  } catch (err) {
    toast(err.message, 'error');
  }
}

async function importRing(file) {
  if (!file) return;
  try {
    const snapshot = JSON.parse(await file.text());
    await state.backend.importRing(snapshot);
    await refreshData();
    toast(`imported ${snapshot.nodes?.length ?? 0} nodes`, 'success');
  } catch (err) {
    toast(err.message || 'invalid snapshot', 'error');
  }
}

/* --------------------------------------------------------------------------
   16. Navigation & wiring
   -------------------------------------------------------------------------- */
function showView(view) {
  if (!VIEW_META[view]) return;
  state.view = view;
  $$('.nav-item').forEach((btn) => btn.classList.toggle('is-active', btn.dataset.view === view));
  $$('.view').forEach((section) => section.classList.toggle('is-active', section.id === `view-${view}`));
  $('#view-title').textContent = VIEW_META[view].title;
  $('#view-subtitle').textContent = VIEW_META[view].subtitle;
  if (view === 'overview' || view === 'router' || view === 'topology') {
    // Canvases can only be measured while visible.
    requestAnimationFrame(() => {
      if (view === 'overview') drawRing($('#ring-canvas'), state.points, { labels: true });
      if (view === 'router') renderRouterCanvas();
    });
  }
}

function wireNavigation() {
  $$('.nav-item').forEach((btn) => {
    btn.addEventListener('click', () => showView(btn.dataset.view));
  });
}

function wireTopology() {
  $('#add-node-form').addEventListener('submit', async (ev) => {
    ev.preventDefault();
    const id = $('#node-id').value.trim();
    const zone = $('#node-zone').value.trim() || 'default';
    const weight = Math.max(1, parseInt($('#node-weight').value, 10) || 1);
    if (!id) return;
    try {
      await state.backend.addNode(id, zone, weight);
      $('#node-id').value = '';
      $('#node-weight').value = '1';
      await refreshData();
      toast(`node ${id} added`, 'success');
    } catch (err) {
      toast(err.message, 'error');
    }
  });

  $('#nodes-tbody').addEventListener('click', async (ev) => {
    const btn = ev.target.closest('button[data-action]');
    if (!btn) return;
    const id = btn.dataset.id;
    const node = state.nodes.find((n) => n.id === id);
    if (!node) return;
    try {
      if (btn.dataset.action === 'remove') {
        if (!window.confirm(`Remove node “${id}” from the ring?`)) return;
        await state.backend.removeNode(id);
        toast(`node ${id} removed`, 'success');
      } else if (btn.dataset.action === 'toggle') {
        const next = node.status === 'down' ? 'up' : 'down';
        await state.backend.setStatus(id, next);
        toast(`${id} is now ${next}`, 'success');
      } else if (btn.dataset.action === 'drain') {
        const next = node.status === 'draining' ? 'up' : 'draining';
        await state.backend.setStatus(id, next);
        toast(`${id} is now ${next}`, 'success');
      }
      await refreshData();
    } catch (err) {
      toast(err.message, 'error');
    }
  });

  $('#nodes-tbody').addEventListener('change', async (ev) => {
    const input = ev.target.closest('.weight-input');
    if (!input) return;
    const weight = Math.max(1, parseInt(input.value, 10) || 1);
    try {
      await state.backend.setWeight(input.dataset.id, weight);
      await refreshData();
      toast(`weight of ${input.dataset.id} set to ${weight}`, 'success');
    } catch (err) {
      toast(err.message, 'error');
    }
  });

  $('#ring-export').addEventListener('click', exportRing);
  $('#ring-import').addEventListener('change', (ev) => {
    importRing(ev.target.files[0]);
    ev.target.value = '';
  });
}

function wireRouter() {
  $('#route-form').addEventListener('submit', (ev) => {
    ev.preventDefault();
    routeKey($('#route-key').value.trim(), parseInt($('#route-n').value, 10) || 3);
  });
  $('#route-history').addEventListener('click', (ev) => {
    const row = ev.target.closest('.history-row');
    if (!row) return;
    $('#route-key').value = row.dataset.key;
    routeKey(row.dataset.key, parseInt($('#route-n').value, 10) || 3);
  });
}

function wirePlayground() {
  $('#sim-form').addEventListener('submit', (ev) => {
    ev.preventDefault();
    runSimulation();
  });
  $('#sim-mode').addEventListener('change', () => {
    const mode = $('#sim-mode').value;
    $('#sim-node').value = mode === 'add'
      ? `cache-${String.fromCharCode(102 + (state.nodes.length % 20))}`
      : (state.nodes[0]?.id || 'cache-a');
  });
}

function wireCache() {
  $('#cache-form').addEventListener('submit', (ev) => {
    ev.preventDefault();
    cacheOperation(ev.submitter?.dataset.op || 'put');
  });
  $$('#cache-form button[data-op]').forEach((btn) => {
    if (btn.type !== 'submit') btn.addEventListener('click', () => cacheOperation(btn.dataset.op));
  });
  $('#cache-log-clear').addEventListener('click', () => {
    state.cacheLog = [];
    renderCacheLog();
  });
}

/* --------------------------------------------------------------------------
   17. Boot
   -------------------------------------------------------------------------- */
async function detectLive() {
  if (!/^https?:$/.test(location.protocol)) return false;
  try {
    const controller = new AbortController();
    const timer = setTimeout(() => controller.abort(), 1500);
    const res = await fetch('/api/v1/health', { signal: controller.signal });
    clearTimeout(timer);
    if (!res.ok) return false;
    const body = await res.json();
    state.version = body.version || state.version;
    return true;
  } catch {
    return false;
  }
}

function setMode(live) {
  state.mode = live ? 'live' : 'demo';
  state.backend = live ? new LiveBackend() : new DemoBackend();
  const badge = $('#mode-badge');
  badge.textContent = live ? 'live' : 'demo mode';
  badge.className = `badge ${live ? 'badge--live' : 'badge--demo'}`;
  const conn = $('#conn-badge');
  conn.className = `conn ${live ? 'conn--live' : 'conn--demo'}`;
  $('#conn-text').textContent = live ? 'connected · ringd' : 'offline · local simulation';
  $('#app-version').textContent = state.version;
  $('#ring-hint').textContent = live
    ? 'hover a point for details'
    : 'hover a point · client-side demo';
}

async function boot() {
  wireNavigation();
  wireTopology();
  wireRouter();
  wirePlayground();
  wireCache();

  const live = await detectLive();
  setMode(live);

  attachRingHover($('#ring-canvas'), $('#ring-tooltip'), () => state.points);

  await refreshData();
  showView('overview');
  drawRing($('#ring-canvas'), state.points, { labels: true });

  window.addEventListener('resize', debounce(() => {
    if (state.view === 'overview') drawRing($('#ring-canvas'), state.points, { labels: true });
    if (state.view === 'router') renderRouterCanvas();
    if (state.view === 'playground' && state.simulation) {
      drawRing($('#sim-before-canvas'), state.simulation.before.points, { labels: false });
      drawRing($('#sim-after-canvas'), state.simulation.after.points, { labels: false });
    }
  }, 150));

  $('#refresh-btn').addEventListener('click', async () => {
    await refreshData();
    toast('ring refreshed', 'success');
  });

  if (live) {
    setInterval(() => {
      if (document.visibilityState === 'visible' && ['overview', 'topology'].includes(state.view)) {
        refreshData({ silent: true });
      }
    }, 8000);
  }
}

document.addEventListener('DOMContentLoaded', boot);
})();
