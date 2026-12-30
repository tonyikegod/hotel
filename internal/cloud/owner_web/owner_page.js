// T121: a photo is made smaller before it is sent: at most 1600 px on its
// long side, as a JPEG, so a 6 MB camera photo goes up as a few hundred KB.
async function shrinkPhoto(file) {
  try {
    const bmp = await createImageBitmap(file, { imageOrientation: 'from-image' });
    const k = Math.min(1, 1600 / Math.max(bmp.width, bmp.height)), w = Math.round(bmp.width * k), h = Math.round(bmp.height * k);
    const c = document.createElement('canvas'); c.width = w; c.height = h;
    const g = c.getContext('2d'); g.fillStyle = '#fff'; g.fillRect(0, 0, w, h); g.drawImage(bmp, 0, 0, w, h); bmp.close?.();
    const blob = await new Promise(r => c.toBlob(r, 'image/jpeg', .82));
    if (!blob || blob.size >= file.size && /^image\/(jpeg|png|gif)$/.test(file.type)) return file;
    return new File([blob], (file.name || 'photo').replace(/\.[^.]*$/, '') + '.jpg', { type: 'image/jpeg' });
  } catch { return file; }
}

// The owner dashboard's "Booking page" tab (T26): the hotel's description,
// amenities, house rules and notes (T63), map link, WhatsApp number, photos,
// and each room type's details. Kept apart from
// owner.js so changes to other tabs don't collide with this one.
const mb = b => ((b || 0) / 1048576).toFixed(1) + ' MB';
// "2026-12-24" → "Thu 24 Dec"
const fmtDay = d => { const x = new Date(d + 'T12:00:00Z'); return isNaN(x) ? d : x.toLocaleDateString('en-GB', { weekday: 'short', day: 'numeric', month: 'short', timeZone: 'UTC' }); };
// The server keeps WhatsApp numbers as 2348031234567; owners know them as 0803 123 4567.
const localPhone = n => /^234\d{10}$/.test(n || '') ? '0' + n.slice(3, 6) + ' ' + n.slice(6, 9) + ' ' + n.slice(9) : (n || '');

function ownerPage() {
  return {
    ann: null, annFile: null, annForm: { id: 0, title: '', body: '', show_from: '', show_until: '', kind: 'news', urgent: false, photo: '' },
    pg: null, pgForm: { description: '', amenities: '', policies: '', rules: {}, map_url: '', whatsapp: '' }, uploading: '',
    mb,

    async loadPage() {
      try { this.setPage(await this.api('GET', '/page')); } catch (e) { this.toast(e.message, true); }
      this.loadAnnouncements();
      try { this.fx = await this.api('GET', '/facts'); } catch (e) { this.toast(e.message, true); }
    },
    // ---- questions guests ask (T194): each answer is saved as it is chosen ----
    fx: null, fxQ: { id: 0, question: '', answer: '' },
    fxDone() { return this.fx ? this.fx.facts.filter(f => f.answer).length + ' of ' + this.fx.facts.length + ' answered' : ''; },
    fxChoices(f) { return [['yes', 'Yes'], ...(f.extra ? [['paid', 'Costs extra']] : []), ['no', 'No'], ['', 'Not said']]; },
    async fxSave(f, answer, note) {
      if (this.busy) return;
      this.busy = true;
      try { this.fx = await this.api('POST', '/facts', { code: f.code, answer, note, rev: f.rev }); this.toast('Saved. Guests see it now.'); }
      catch (e) { this.toast(e.message, true); this.fx = await this.api('GET', '/facts').catch(() => this.fx); } finally { this.busy = false; }
    },
    async fxStill() {
      this.busy = true;
      try { this.fx = await this.api('POST', '/facts', { still: true }); this.toast('Thank you. The answers carry this month.'); }
      catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async fxAsk(q) {
      if (q.delete && !confirm('Delete this question from your page?')) return;
      this.busy = true;
      try { this.fx.questions = await this.api('POST', '/questions', q); this.fxQ = { id: 0, question: '', answer: '' }; this.toast('Saved'); }
      catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    // ---- announcements (T66) ----
    newAnnouncement() { this.annFile = null; return { id: 0, title: '', body: '', show_from: '', show_until: '', kind: 'news', urgent: false, photo: '' }; },
    kindName(k) { return { news: 'News', offer: 'Offer', notice: 'Notice' }[k] || 'News'; },
    async loadAnnouncements() {
      try { this.ann = await this.api('GET', '/announcements'); } catch (e) { this.toast(e.message, true); }
    },
    annState(a) {
      const today = this.ann.today;
      if (a.show_until && a.show_until < today) return 'Ended';
      if (a.show_from && a.show_from > today) return 'From ' + fmtDay(a.show_from);
      const showing = this.ann.announcements.filter(x => (!x.show_from || x.show_from <= today) && (!x.show_until || x.show_until >= today));
      return showing.indexOf(a) < this.ann.shown ? 'Showing now' : 'Waiting: ' + this.ann.shown + ' newer ones show first';
    },
    annDates(a) {
      if (a.show_from && a.show_until) return fmtDay(a.show_from) + ' to ' + fmtDay(a.show_until);
      if (a.show_until) return 'until ' + fmtDay(a.show_until);
      if (a.show_from) return 'from ' + fmtDay(a.show_from);
      return '';
    },
    editAnnouncement(a) { this.annFile = null; this.annForm = { ...a }; },
    async saveAnnouncement() {
      this.busy = true;
      try {
        const saved = await this.api('POST', '/announcements', this.annForm);
        if (this.annFile) { // T125: the post's photo, made smaller first
          const f = await shrinkPhoto(this.annFile);
          const res = await fetch('/owner/api/announcements/' + saved.id + '/photo', { method: 'POST', headers: { 'Content-Type': f.type || 'application/octet-stream', Authorization: 'Bearer ' + this.token }, body: f });
          if (!res.ok) { const d = await res.json().catch(() => ({})); this.toast('Posted, but the photo: ' + (d.error || 'Error ' + res.status), true); }
        }
        this.toast(this.annForm.id ? 'Post saved' : 'Posted on your page');
        this.annForm = this.newAnnouncement();
        await this.loadAnnouncements();
      } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    async deleteAnnouncement(a) {
      if (!confirm('Delete "' + a.title + '" from your booking page?')) return;
      try { await this.api('DELETE', '/announcements/' + a.id); this.toast('Post deleted'); await this.loadAnnouncements(); }
      catch (e) { this.toast(e.message, true); }
    },
    setPage(v) {
      for (const rt of v.room_types) rt.features = rt.features || [];
      this.pg = v;
      const p = v.page;
      this.pgForm = { description: p.description, amenities: p.amenities, policies: p.policies, rules: { ...(p.rules || {}) },
        map_url: p.map_url, whatsapp: localPhone(p.whatsapp) };
    },
    async savePage() {
      this.busy = true;
      try { this.setPage(await this.api('POST', '/page', this.pgForm)); this.toast('Booking page saved'); }
      catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    // T63: a room type's bed and features in words, and saving them (hotels
    // with no hotel PC; the others change them in the staff app).
    roomDetails(rt) {
      const label = (list, code) => (list.find(x => x.code === code) || {}).label;
      return [label(this.pg.bed_types, rt.bed), ...(rt.features || []).map(f => label(this.pg.room_features, f))].filter(Boolean).join(' · ');
    },
    async saveRoomDetails(rt) {
      this.busy = true;
      try {
        const { photos, ...type } = rt;
        await this.api('POST', '/room-types', type);
        this.toast(rt.name + ' saved');
        await this.loadPage();
      } catch (e) { this.toast(e.message, true); } finally { this.busy = false; }
    },
    // T127: what each photo of the hotel shows
    photoLabels: [['frontage', 'Frontage'], ['reception', 'Reception'], ['lobby', 'Lobby'], ['room', 'Room'], ['bathroom', 'Bathroom'], ['pool', 'Pool'], ['restaurant', 'Restaurant'], ['bar', 'Bar'], ['gym', 'Gym'], ['hall', 'Event hall'], ['garden', 'Garden'], ['parking', 'Parking'], ['view', 'View']],
    labelName(k) { const l = this.photoLabels.find(x => x[0] === k); return l ? l[1] : ''; },
    async labelPhoto(p, label) {
      try { this.setPage(await this.api('POST', '/photos/' + p.id + '/label', { label })); this.toast(label ? 'Labelled ' + this.labelName(label) : 'Label removed'); }
      catch (e) { this.toast(e.message, true); }
    },
    photoURL(p, size) { return this.pg.media_base + p.file + '-' + size + '.jpg'; },
    // upload sends the photo itself as the request body. The server shrinks
    // it, so owners can pick photos straight from their phone.
    async upload(ev, kind, roomTypeId) {
      const files = [...ev.target.files];
      ev.target.value = '';
      for (const raw of files) {
        this.uploading = kind === 'room' ? 'room' + roomTypeId : kind;
        const f = await shrinkPhoto(raw); // T121: smaller before it is sent
        if (f.size > this.pg.limits.upload_bytes) { this.toast(raw.name + ' is too large. Choose a photo under ' + mb(this.pg.limits.upload_bytes) + '.', true); this.uploading = ''; continue; }
        try {
          const q = kind === 'room' ? 'kind=room&room_type_id=' + roomTypeId : 'kind=' + kind;
          const res = await fetch('/owner/api/photos?' + q, { method: 'POST', headers: { 'Content-Type': f.type || 'application/octet-stream', Authorization: 'Bearer ' + this.token }, body: f });
          const data = await res.json().catch(() => ({}));
          if (res.status === 401) { this.logout(); return; }
          if (!res.ok) throw new Error(data.error || 'Error ' + res.status);
          this.setPage(data);
          this.toast(kind === 'cover' ? 'Cover photo saved' : 'Photo added');
        } catch (e) { this.toast(raw.name + ': ' + e.message, true); } // the next photo still goes up (T123: a repeated one is refused alone)
        finally { this.uploading = ''; }
      }
    },
    async deletePhoto(p) {
      if (!confirm('Delete this photo from your booking page?')) return;
      try { this.setPage(await this.api('DELETE', '/photos/' + p.id)); this.toast('Photo deleted'); }
      catch (e) { this.toast(e.message, true); }
    },
  };
}
