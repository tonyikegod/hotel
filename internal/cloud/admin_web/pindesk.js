// The Pin desk (T145): one hotel at a time beside our own map. A person finds
// it, taps the spot, says how they know, and gets the next one.
const DESK_HOW = ['Called the hotel, and they described the spot', 'Know this place in person', 'The hotel’s own website or page shows it', 'The hotel’s sign or name is on our map'];
const DESK_LEAVE = { not_found: 'I can’t find it', address: 'The address is wrong or too short', closed: 'It seems to have closed' };
let mapFiles = null;
function getMapFiles(m) { // Leaflet and the drawing library, once
  return mapFiles ||= (async () => {
    const css = document.createElement('link'); css.rel = 'stylesheet'; css.href = m.style; document.head.append(css);
    for (const src of m.files) await new Promise((ok, no) => { const s = document.createElement('script'); s.src = src; s.onload = ok; s.onerror = () => no(new Error('The map could not load')); document.head.append(s); });
  })().catch(e => { mapFiles = null; throw e; });
}
function pinDesk() { let map = null, pin = null, marks = null, gone = false; return { HOW: DESK_HOW, LEAVE: DESK_LEAVE, h: null, n: null, m: null, town: null, near: 14, state: '', ready: false, err: '', spot: null, exact: 'building', how: '', link: '', q: '', found: null, why: '',
  init() { this.state = this.p.state || ''; this.next(); this.$watch('route', () => { if (this.tab === 'pindesk' && (this.p.state || '') !== this.state) { this.state = this.p.state || ''; this.next(); } }); },
  destroy() { gone = true; if (map) map.remove(); map = null; },
  async next() {
    this.err = ''; this.ready = false;
    try {
      const r = await this.api('POST', '/guide/pin-desk/next', { state: this.state }); if (gone) return;
      Object.assign(this, { h: r.hotel, n: r.counts, m: r.map, town: r.town || null, near: r.near || 14, spot: null, exact: 'building', how: '', link: '', q: r.hotel ? r.hotel.address : '', found: null, why: '', ready: true });
      if (this.h && this.m) { await getMapFiles(this.m); if (!gone) this.$nextTick(() => this.draw()); }
    } catch (e) { this.err = e.message; this.ready = true; }
  },
  draw() {
    const box = this.$refs.map; if (!box || gone) return;
    if (map && map.getContainer() !== box) { map.remove(); map = null; }
    if (!map) {
      const [w, s, e, n] = this.m.bounds.split(',').map(Number), base = this.m.squares;
      map = L.map(box, { attributionControl: false, minZoom: 5, maxBounds: L.latLngBounds([s, w], [n, e]).pad(.3) }).setView([9, 8], 6);
      L.control.attribution({ prefix: false }).addTo(map);
      protomapsL.leafletLayer({ url: { getZxy: async (z, x, y, signal) => { const r = await fetch(base + z + '/' + x + '/' + y, { signal }); if (!r.ok || r.status === 204) return null; return { data: await r.arrayBuffer() }; } }, maxDataZoom: this.m.zoom, flavor: 'light', lang: 'en', maxZoom: 19, attribution: '<a href="https://www.openstreetmap.org/copyright">© OpenStreetMap contributors</a> <a href="https://protomaps.com">Protomaps</a>' }).addTo(map);
      map.on('click', e => this.put(e.latlng));
    }
    if (pin) pin.remove(); pin = null; if (marks) marks.remove(); marks = L.layerGroup().addTo(map);
    (this.h.points || []).forEach((x, i) => L.marker([x.lat_e6 / 1e6, x.lng_e6 / 1e6], { title: 'Suggestion ' + (i + 1) + ', ' + x.source, icon: L.divIcon({ className: 'desk-mark', html: '<b>' + (i + 1) + '</b>', iconSize: [28, 28] }) }).on('click', () => this.use(x)).addTo(marks));
    map.invalidateSize();
    const p = (this.h.points || [])[0];
    if (p) map.setView([p.lat_e6 / 1e6, p.lng_e6 / 1e6], 16); else if (this.town) map.setView([this.town[0], this.town[1]], this.near); else map.setView([9, 8], 6);
  },
  put(at) {
    this.spot = { lat: +at.lat.toFixed(6), lng: +at.lng.toFixed(6) };
    if (!map) return;
    if (!pin) { pin = L.marker(at, { draggable: true, title: 'The hotel', icon: L.divIcon({ className: 'desk-pin', html: '<b></b>', iconSize: [30, 30], iconAnchor: [15, 30] }) }).addTo(map); pin.on('dragend', () => this.put(pin.getLatLng())); }
    pin.setLatLng(at);
  },
  use(x) { const at = { lat: x.lat_e6 / 1e6, lng: x.lng_e6 / 1e6 }; this.put(at); if (map) map.setView(at, 17); },
  web() { return 'https://www.google.com/search?q=' + encodeURIComponent([this.h.name, this.h.address, this.h.state].filter(Boolean).join(' ')); },
  async find() {
    if (this.busy || this.q.trim().length < 3) return; this.busy = true;
    try { this.found = (await this.api('POST', '/guide/pin-desk/find', { q: this.q, state: this.h.state, city: this.h.city })).places; } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
  },
  go(x) { if (map) map.setView([x.lat, x.lng], x.zoom || 16); },
  async place() {
    const at = this.link.trim() ? { link: this.link.trim() } : this.spot; if (!at) return;
    const name = this.h.name; if (await this.act('/guide/pin-desk/' + this.h.id + '/place', { ...at, exact: this.exact, how: this.how }, name + ' is on the map')) this.next();
  },
  async leave() { if (this.why && await this.act('/guide/pin-desk/' + this.h.id + '/leave', { why: this.why }, 'Put aside for two months')) this.next(); } }; }

// The second check (Agent D): another person looks at a building pin someone
// approved, on the same map, and says right, not right, or can't tell. A
// "not right" doesn't move the pin: a third person settles it.
function secondCheck() { let map = null, mark = null, gone = false; return { c: null, n: null, m: null, ready: false, err: '', verdict: '', note: '',
  init() { this.next(); },
  destroy() { gone = true; if (map) map.remove(); map = null; },
  async next() {
    this.err = ''; this.ready = false;
    try {
      const r = await this.api('POST', '/guide/second-check/next', {}); if (gone) return;
      Object.assign(this, { c: r.pin, n: r.counts, m: r.map, verdict: '', note: '', ready: true });
      if (this.c && this.m) { await getMapFiles(this.m); if (!gone) this.$nextTick(() => this.draw()); }
    } catch (e) { this.err = e.message; this.ready = true; }
  },
  draw() {
    const box = this.$refs.cmap; if (!box || gone) return;
    if (map && map.getContainer() !== box) { map.remove(); map = null; }
    if (!map) {
      const [w, s, e, n] = this.m.bounds.split(',').map(Number), base = this.m.squares;
      map = L.map(box, { attributionControl: false, minZoom: 5, maxBounds: L.latLngBounds([s, w], [n, e]).pad(.3) }).setView([9, 8], 6);
      L.control.attribution({ prefix: false }).addTo(map);
      protomapsL.leafletLayer({ url: { getZxy: async (z, x, y, signal) => { const r = await fetch(base + z + '/' + x + '/' + y, { signal }); if (!r.ok || r.status === 204) return null; return { data: await r.arrayBuffer() }; } }, maxDataZoom: this.m.zoom, flavor: 'light', lang: 'en', maxZoom: 19, attribution: '<a href="https://www.openstreetmap.org/copyright">© OpenStreetMap contributors</a> <a href="https://protomaps.com">Protomaps</a>' }).addTo(map);
    }
    const at = [this.c.lat_e6 / 1e6, this.c.lng_e6 / 1e6];
    if (mark) mark.remove();
    mark = L.marker(at, { title: 'The approved pin', icon: L.divIcon({ className: 'desk-pin', html: '<b></b>', iconSize: [30, 30], iconAnchor: [15, 30] }) }).addTo(map);
    map.invalidateSize(); map.setView(at, 18);
  },
  when(t) { return t ? new Date(t).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' }) : ''; },
  web() { return 'https://www.google.com/search?q=' + encodeURIComponent([this.c.name, this.c.address, this.c.state].filter(Boolean).join(' ')); },
  async save() {
    if (!this.verdict) return;
    const name = this.c.name, words = { agree: 'right', dispute: 'not right: a third person will settle it', unsure: 'can’t tell' }[this.verdict];
    if (await this.act('/guide/second-check/' + this.c.pin, { at: this.c.decided_at, verdict: this.verdict, note: this.note }, name + ': ' + words)) this.next();
  } }; }

// One position of the audit (T220). The person is told nothing about who
// put the pin there or whether anyone looked before.
function auditDesk() { let map = null, mark = null, gone = false; return { c: null, m: null, V: {}, P: {}, ORDER: ['right', 'near', 'street', 'place', 'other', 'gone', 'cannot', 'no_proof'], PROOFS: ['visit', 'know', 'call', 'photo', 'page'], ready: false, err: '', f: {},
  init() { this.next(); },
  destroy() { gone = true; if (map) map.remove(); map = null; },
  async next() {
    this.err = ''; this.ready = false;
    try {
      const r = await this.api('POST', '/guide/map-audits/next', {}); if (gone) return;
      Object.assign(this, { c: r.pin, m: r.map, V: r.verdicts, P: r.proofs, f: { verdict: '', proof: '', note: '', found: '' }, ready: true });
      if (this.c && this.m) { await getMapFiles(this.m); if (!gone) this.$nextTick(() => this.draw()); }
    } catch (e) { this.err = e.message; this.ready = true; }
  },
  draw() {
    const box = this.$refs.amap; if (!box || gone) return;
    if (map && map.getContainer() !== box) { map.remove(); map = null; }
    if (!map) {
      const [w, s, e, n] = this.m.bounds.split(',').map(Number), base = this.m.squares;
      map = L.map(box, { attributionControl: false, minZoom: 5, maxBounds: L.latLngBounds([s, w], [n, e]).pad(.3) }).setView([9, 8], 6);
      L.control.attribution({ prefix: false }).addTo(map);
      protomapsL.leafletLayer({ url: { getZxy: async (z, x, y, signal) => { const r = await fetch(base + z + '/' + x + '/' + y, { signal }); if (!r.ok || r.status === 204) return null; return { data: await r.arrayBuffer() }; } }, maxDataZoom: this.m.zoom, flavor: 'light', lang: 'en', maxZoom: 19, attribution: '<a href="https://www.openstreetmap.org/copyright">© OpenStreetMap contributors</a> <a href="https://protomaps.com">Protomaps</a>' }).addTo(map);
    }
    const at = [this.c.lat_e6 / 1e6, this.c.lng_e6 / 1e6];
    if (mark) mark.remove();
    mark = L.marker(at, { title: 'The pin', icon: L.divIcon({ className: 'desk-pin', html: '<b></b>', iconSize: [30, 30], iconAnchor: [15, 30] }) }).addTo(map);
    map.invalidateSize(); map.setView(at, 18);
  },
  spot() { return (this.c.lat_e6 / 1e6).toFixed(6) + ', ' + (this.c.lng_e6 / 1e6).toFixed(6); },
  unclear() { return ['cannot', 'no_proof'].includes(this.f.verdict); },
  web() { return 'https://www.google.com/search?q=' + encodeURIComponent([this.c.name, this.c.address, this.c.state].filter(Boolean).join(' ')); },
  async save() { if (this.f.verdict && await this.act('/guide/map-audit-positions/' + this.c.id, { ...this.f, proof: this.f.proof || 'none' }, 'Written down')) this.next(); },
  async pass(why) { if (await this.act('/guide/map-audit-positions/' + this.c.id, { pass: why }, 'Someone else will look at it')) this.next(); } }; }
