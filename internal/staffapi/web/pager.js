// Page numbers for every list (T87), shared by the staff app and the owner
// dashboard. In the page:
//   x-for="b in paged('bookings', bookings)"  then
//   <div class="pager" x-pager="['bookings', bookings]"></div>
function pagerPage() {
  return {
    pages: {}, // list name -> page number (kept when coming back)
    printingList: false,
    // ---- paging: 25 rows on a computer, 20 on a phone ----
    pageSize() { return window.innerWidth < 700 ? 20 : 25; },
    pageNo(name, total, size) {
      const last = Math.max(1, Math.ceil(total / (size || this.pageSize())));
      return Math.min(Math.max(1, this.pages[name] || 1), last);
    },
    // paged('guests', list, size): the rows of the current page. Size is for
    // short lists inside a screen; without it a list has 20 or 25 rows.
    paged(name, list, size) {
      list = list || [];
      if (this.printingList) return list; // print shows every row
      const n = size || this.pageSize(), p = this.pageNo(name, list.length, n);
      return list.slice((p - 1) * n, p * n);
    },
    // What a pager shows. v is [name, list, size], or for a list the server
    // sends page by page: { page, total, size, go }.
    pageInfo(v) {
      const far = !Array.isArray(v), n = (far ? v.size : v[2]) || this.pageSize(), total = far ? v.total : (v[1] || []).length;
      const last = Math.max(1, Math.ceil(total / n)), p = Math.min(last, far ? v.page : this.pageNo(v[0], total, n));
      const keep = [...new Set([1, p - 1, p, p + 1, last])].filter(x => x >= 1 && x <= last), near = [];
      for (const x of keep) {
        const gap = near.length ? x - near[near.length - 1] : 1;
        if (gap === 2) near.push(x - 1); else if (gap > 2) near.push(0); // 0: the dots
        near.push(x);
      }
      return { p, last, total, near, size: n, show: total > n || !!(far && this.rowsSet && total), range: (total ? (p - 1) * n + 1 : 0) + '–' + Math.min(total, p * n) + ' of ' + total.toLocaleString('en-NG') };
    },
    pageGo(v, to) { if (Array.isArray(v)) this.pages[v[0]] = to; else v.go(to); },
    pageReset(name) { this.pages[name] = 1; delete this.far[name]; },

    // ---- lists the server sends a page at a time (T105) ----
    // await this.farList('guests', '/guests?q=ada', rows => this.guestList = rows)
    // then x-pager="far.guests || ['guests', guestList]". Every row can be
    // reached, however old, and only one page is loaded. The same address
    // again keeps the page; another one (a new search) starts at page 1.
    far: {}, farAsk: {},
    async farList(name, path, set, size, read) { // read: finds the page inside a bigger answer
      const old = this.far[name], load = async p => {
        const ask = this.farAsk[name] = (this.farAsk[name] || 0) + 1;
        const r = await this.run(() => this.api('GET', path + (path.includes('?') ? '&' : '?') + 'page=' + p + '&size=' + (size || this.pageSize())));
        if (!r || ask !== this.farAsk[name]) return null; // failed, or a newer search has been typed
        const pg = read ? read(r) : r;
        set(pg.items);
        this.far[name] = { page: pg.page, total: pg.total, size: pg.size, go: load, path };
        return r;
      };
      return load(old && old.path === path ? old.page : 1);
    },
  };
}

// On paper there are no pages to tap: print every row, then go back.
for (const [when, all] of [['beforeprint', true], ['afterprint', false]]) {
  window.addEventListener(when, () => { if (window.Alpine) Alpine.$data(document.body).printingList = all; });
}

document.addEventListener('alpine:init', () => {
  Alpine.directive('pager', (el, { expression }, { evaluateLater, effect }) => {
    const get = evaluateLater(expression), app = Alpine.$data(el);
    let cur = null;
    el.setAttribute('role', 'navigation'); el.setAttribute('aria-label', 'Pages');
    el.addEventListener('click', e => {
      const b = e.target.closest('button'); if (!b || b.disabled || !cur) return;
      const text = b.textContent; // the keyboard stays on the same button
      app.pageGo(cur, +b.dataset.to);
      // back to the top of this list, so page 2 starts at its first row
      const box = el.closest('.card, section') || el.parentElement;
      if (box.getBoundingClientRect().top < 0) box.scrollIntoView({ block: 'start' });
      app.$nextTick(() => { const on = [...el.querySelectorAll('button:not(:disabled)')].filter(x => x.offsetParent);
        const n = on.find(x => x.textContent === text) || on.find(x => x.hasAttribute('aria-current')) || on[0];
        if (n) n.focus({ preventScroll: true });
      });
    });
    const btn = (text, to, off, cls, name) => {
      const b = document.createElement('button');
      b.type = 'button'; b.className = cls; b.textContent = text; b.dataset.to = to; b.disabled = off;
      if (name) b.setAttribute('aria-label', name);
      return b;
    };
    const word = (text, cls) => { const x = document.createElement('span'); x.className = cls; x.textContent = text; return x; };
    // On the platform console a list can show more rows, and a long one can be
    // opened at any page (T155). The staff app has no rowsSet, so no such boxes.
    const extras = (v, i) => {
      const out = [];
      if (Array.isArray(v) || !app.rowsSet) return out;
      const box = (cls, text, field) => { const l = document.createElement('label'); l.className = 'pgbox'; field.className = cls; l.append(text, field); out.push(l); return field; };
      if (v.rows && i.total > 10) {
        const s = document.createElement('select');
        for (const n of [...new Set([10, 25, 50, i.size])].sort((a, b) => a - b)) s.append(new Option(n, n, false, n === i.size));
        box('pgrows', 'Rows', s).addEventListener('change', () => app.rowsSet(+s.value));
      }
      if (i.last > 7) {
        const t = document.createElement('input'); t.type = 'number'; t.min = 1; t.max = i.last; t.placeholder = i.p; t.inputMode = 'numeric';
        const go = () => { const n = Math.min(i.last, Math.max(1, Math.round(+t.value))); t.value = ''; if (n && n !== i.p) app.pageGo(cur, n); };
        box('pggo', 'Go to page', t).addEventListener('change', go);
      }
      return out;
    };
    effect(() => get(v => {
      cur = v;
      const i = v ? app.pageInfo(v) : { show: false };
      el.hidden = !i.show;
      if (!i.show) { el.textContent = ''; return; }
      const had = document.activeElement && el.contains(document.activeElement) && document.activeElement.className;
      const nums = document.createElement('div'); nums.className = 'pgnums';
      for (const x of i.near) {
        if (!x) { nums.append(word('…', 'dots')); continue; }
        const b = btn(x, x, false, 'pg', 'Page ' + x);
        if (x === i.p) b.setAttribute('aria-current', 'page');
        nums.append(b);
      }
      const more = extras(v, i);
      if (i.last === 1) { el.replaceChildren(word(i.range, 'range'), ...more); return; }
      el.replaceChildren(word(i.range, 'range'), ...more, btn('Previous', i.p - 1, i.p < 2, 'btn sm ghost'), nums,
        word('Page ' + i.p + ' of ' + i.last, 'pgnow'), btn('Next', i.p + 1, i.p >= i.last, 'btn sm ghost'));
      const again = had && el.querySelector('.' + had.split(' ')[0]); if (again && again.tagName !== 'BUTTON') again.focus({ preventScroll: true });
    }));
  });
});
