// The booking page's photos and house rules (#/content, T63 Part B): the
// hotel admin, or anyone given "content.manage", changes what guests see
// without the owner's dashboard. The pictures and rules are kept on
// ghms.ng, so on a hotel PC this screen needs the internet; everything else
// in the app does not. Nothing is queued: a change that couldn't be sent
// says so and can be sent again. Joined into the app with ...contentPage().

// A photo is made smaller on this device before it is sent: at most 1600 px
// on its long side, as a JPEG, so a 6 MB phone photo goes up as a few
// hundred KB on a slow line (the same as the owner dashboard, T121).
async function ctShrink(file) {
  try {
    const bmp = await createImageBitmap(file, { imageOrientation: 'from-image' });
    const k = Math.min(1, 1600 / Math.max(bmp.width, bmp.height)), w = Math.round(bmp.width * k), h = Math.round(bmp.height * k);
    const c = document.createElement('canvas'); c.width = w; c.height = h;
    const g = c.getContext('2d'); g.fillStyle = '#fff'; g.fillRect(0, 0, w, h); g.drawImage(bmp, 0, 0, w, h); bmp.close?.();
    const blob = await new Promise(r => c.toBlob(r, 'image/jpeg', .82));
    if (blob) return blob;
  } catch { /* the server checks and shrinks whatever it gets */ }
  return file;
}

const CT_THUMBS = new Map(); // photo file → blob: URL, kept for the session

function contentPage() {
  return {
    ct: null,            // what the server sent: photos, room types, rules, limits
    ctState: 'loading',  // loading | ready | offline | error
    ctError: '',
    ctRules: {},         // the rules as being edited
    ctSending: [],       // photos on their way: { key, place, name, preview, step: 'shrinking'|'sending'|'failed', error, blob }
    ctThumbs: {},        // file → blob URL, for the template

    async loadContent() {
      if (!this.ct) this.ctState = 'loading';
      try {
        const v = await this.send('GET', '/content');
        this.ct = v; this.ctState = 'ready'; this.ctError = '';
        this.ctRules = Object.assign({}, v.rules || {});
        this.ctLoadThumbs();
      } catch (e) {
        // Already open: keep what is on screen (and any photo waiting to
        // be sent again), and just say the refresh didn't work.
        if (this.ct) { this.toast(e.message, true); return; }
        this.ctError = e.message;
        this.ctState = e.status === 503 || e.network ? 'offline' : 'error';
      }
    },

    // ---- photos ----
    ctAll() {
      const v = this.ct; if (!v) return [];
      return [...(v.cover ? [v.cover] : []), ...(v.hotel_photos || []), ...(v.room_types || []).flatMap(r => r.photos || [])];
    },
    async ctLoadThumbs() {
      for (const p of this.ctAll()) {
        const name = p.file + '-400.jpg';
        if (CT_THUMBS.has(name)) { this.ctThumbs[p.file] = CT_THUMBS.get(name); continue; }
        try {
          const res = await fetch(BASE + '/content/thumb/' + name, { headers: { Authorization: 'Bearer ' + this.token } });
          if (!res.ok) continue;
          const url = URL.createObjectURL(await res.blob());
          CT_THUMBS.set(name, url); this.ctThumbs[p.file] = url;
        } catch { return; } // offline: the tiles keep their plain background
      }
    },
    ctPlaceName(place) {
      if (place.kind === 'cover') return 'Cover photo';
      if (place.kind === 'hotel') return 'Photos of the hotel';
      const rt = (this.ct.room_types || []).find(r => r.id === place.room);
      return rt ? rt.name : 'Room photos';
    },
    ctRoom(place) { return place.kind === 'room' ? (this.ct.room_types || []).find(r => r.id === place.room) : null; },
    // How many more photos fit in a place, and why not when none.
    ctRoomLeft(place) {
      const v = this.ct, L = v.limits || {};
      const total = (L.photos || 40) - (v.usage?.photos || 0) - this.ctSending.filter(s => s.step !== 'failed').length;
      let here = Infinity;
      if (place.kind === 'hotel') here = (L.hotel_photos || 12) - (v.hotel_photos || []).length - this.ctPending(place);
      if (place.kind === 'room') here = (L.per_room_type || 6) - ((this.ctRoom(place) || {}).photos || []).length - this.ctPending(place);
      if (place.kind === 'cover') here = 1;
      return Math.max(0, Math.min(here, total));
    },
    ctPending(place) { return this.ctSending.filter(s => s.place.kind === place.kind && s.place.room === place.room && s.step !== 'failed').length; },
    ctSendingIn(place) { return this.ctSending.filter(s => s.place.kind === place.kind && s.place.room === place.room); },
    ctPick(place) {
      const input = document.getElementById('ct-file'); if (!input) return;
      input.multiple = place.kind !== 'cover';
      input.onchange = () => { const files = [...input.files]; input.value = ''; this.ctAdd(place, files); };
      input.click();
    },
    async ctAdd(place, files) {
      files = files.filter(f => /^image\//.test(f.type) || /\.(jpe?g|png|webp|gif|heic)$/i.test(f.name));
      if (!files.length) { this.toast('Choose a photo (JPEG or PNG).', true); return; }
      const left = this.ctRoomLeft(place);
      if (left <= 0) { this.toast('There is no room for more photos here. Remove one first.', true); return; }
      if (files.length > left) { this.toast(`Only ${left} more photo${left === 1 ? '' : 's'} fit here, so the first ${left} will be sent.`); files = files.slice(0, left); }
      const fresh = files.map(f => ({ key: Math.random().toString(36).slice(2), place, name: f.name || 'photo', preview: URL.createObjectURL(f), step: 'shrinking', error: '', blob: null, file: f }));
      this.ctSending.push(...fresh);
      // One at a time: a slow line does better, and the server takes one photo at a time anyway.
      for (const s of fresh) {
        const live = this.ctSending.find(x => x.key === s.key); if (!live) continue; // removed meanwhile
        live.blob = await ctShrink(live.file); live.file = null;
        await this.ctSend(live, true);
      }
      if (fresh.some(s => !this.ctSending.includes(s) && !this.ctSending.find(x => x.key === s.key))) await this.loadContent();
    },
    async ctSend(s, many) {
      const live = this.ctSending.find(x => x.key === s.key) || s;
      live.step = 'sending'; live.error = ''; live.retry = false;
      const q = new URLSearchParams({ kind: live.place.kind }); if (live.place.room) q.set('room_type_id', live.place.room);
      try {
        const res = await fetch(BASE + '/content/photos?' + q, { method: 'POST', body: live.blob,
          headers: { Authorization: 'Bearer ' + this.token, 'Content-Type': 'image/jpeg', 'X-Request-Id': requestID() } });
        const data = await res.json().catch(() => ({}));
        if (res.status === 401) { this.logout(); return; }
        if (!res.ok) throw new Error(data.error || 'The photo could not be sent.');
        this.ctSending = this.ctSending.filter(x => x.key !== live.key);
        URL.revokeObjectURL(live.preview);
        if (!many) { this.toast('Photo added to the booking page'); await this.loadContent(); }
      } catch (e) {
        live.step = 'failed';
        live.retry = e instanceof TypeError; // only a lost connection is worth sending again
        live.error = e instanceof TypeError ? "Couldn't reach " + this.serverName() + '. The photo is still here; send it again when the connection is back.' : e.message;
      }
    },
    async ctRetry(s) { await this.ctSend(s, false); },
    ctForget(s) { URL.revokeObjectURL(s.preview); this.ctSending = this.ctSending.filter(x => x.key !== s.key); },
    async ctLabel(p, label) {
      const ok = await this.run(() => this.api('POST', `/content/photos/${p.id}/label`, { label }), label ? 'Label saved' : 'Label removed');
      if (ok) p.label = label; else this.loadContent();
    },
    async ctRemove(p, what) {
      const yes = await this.confirmAsk('Remove this photo?', { body: `It comes off the booking page (${what}) straight away. To show it again, upload it again.`, yes: 'Remove photo', danger: true });
      if (!yes) return;
      if (await this.run(() => this.api('DELETE', `/content/photos/${p.id}`), 'Photo removed')) await this.loadContent();
    },

    // ---- house rules ----
    ctRulesChanged() {
      const a = (this.ct && this.ct.rules) || {}, b = this.ctRules;
      return (this.ct?.rule_choices || []).some(c => (a[c.code] || '') !== (b[c.code] || ''));
    },
    ctSetRule(code, v) { this.ctRules = Object.assign({}, this.ctRules, { [code]: v }); },
    ctUndoRules() { this.ctRules = Object.assign({}, this.ct.rules || {}); },
    async ctSaveRules() {
      const rules = {}; for (const [k, v] of Object.entries(this.ctRules)) if (v) rules[k] = v;
      if (await this.run(() => this.api('POST', '/content/rules', { rules }), 'House rules saved. Guests see them now.')) await this.loadContent();
    },
    ctRuleWord(v) { return v === 'allowed' ? 'Allowed' : v === 'not_allowed' ? 'Not allowed' : 'Not shown'; },
    ctMB(b) { return ((b || 0) / 1048576).toFixed(1); },
  };
}
