// Power page additions (T31): power incidents, cleaning power, device health.
// Joined into app() with one line ("...powerPage(),") to keep merges small.
function powerPage() {
  return {
    async importProject(form) {
      const data = form ? Object.fromEntries(new FormData(form)) : {};
      if (form) form.reset();
      const result = await this.run(() => this.api('POST', '/power/project', data));
      if (result) this.toast(result.devices + ' devices saved. Check them in Power.');
    },
    async forgetProject() {
      if (!await this.confirmAsk('Delete the Tuya project login from this PC?', { body: 'The switches you already added keep working.', yes: 'Delete', danger: true })) return;
      await this.run(() => this.api('DELETE', '/power/project'), 'Tuya login removed');
    },
    energyDay: '', energyRows: null,
    async loadEnergy() {
      this.energyRows = null;
      const path = '/power/energy?day=' + encodeURIComponent(this.energyDay);
      try { this.energyRows = await this.api('GET', path); }
      catch (e) { this.toast(e.message, true); }
    },
    energyReading(e) {
      return [this.fmtTime(e.last), e.watts != null && e.watts.toFixed(1) + ' W',
        e.volts != null && e.volts.toFixed(1) + ' V', e.amps != null && e.amps.toFixed(3) + ' A'].filter(Boolean).join(' · ');
    },
    discovered: null,
    async scanPower() {
      this.discovered = await this.run(() => this.api('GET', '/power/discovered'));
      await this.loadPower();
    },
    adoptDevice(found) {
      this.newDevice();
      Object.assign(this.pd, {name: found.name, device_id: found.device_id, ip: found.ip,
        version: found.version, room_id: found.room_id || '', auto: false});
      this.discovered = null;
    },
    pinc: [], pastInc: [], pclean: [], cleanRoom: '', incNote: {},
    // T32: bulk selection, schedules, check-out settings
    psel: {}, psched: [], pnew: { device_id: '', on_at: '18:00', off_at: '06:00' }, pset: null,
    kindName(k) { return { ac: 'AC', lights: 'Lights', socket: 'Socket', other: 'Other' }[k] || k; },
    selectedIDs() { return Object.keys(this.psel).filter(k => this.psel[k]).map(Number); },
    async powerReason(name, on) {
      return this.confirmAsk('Switch ' + name + (on ? ' on?' : ' off?'), { body: 'Automatic room devices return to booking control after 30 minutes or a guest arrival/departure. The owner is notified of this request.', input: 'Reason (required)', required: true, yes: 'Confirm switch', danger: !on });
    },
    async bulkSwitch(on) {
      const ids = this.selectedIDs();
      const reason = await this.powerReason(ids.length + ' selected devices', on); if (!reason) return;
      const res = await this.run(() => this.api('POST', '/power/bulk', { ids, on, reason }));
      if (res) { this.powerResultToast(res, on ? 'on' : 'off'); for (const k in this.psel) this.psel[k] = false; this.loadPowerAll(); }
    },
    deviceRooms() {
      const seen = {};
      for (const d of this.devices) if (d.room_id && !seen[d.room_id]) seen[d.room_id] = { id: d.room_id, number: d.room_number };
      return Object.values(seen).sort((a, b) => String(a.number).localeCompare(String(b.number), undefined, { numeric: true }));
    },
    async roomAllOff(r) {
      const reason = await this.powerReason('all devices in room ' + r.number, false); if (!reason) return;
      const res = await this.run(() => this.api('POST', `/power/rooms/${r.id}/off`, { reason }));
      if (res) { this.powerResultToast(res, 'off'); this.loadPowerAll(); }
    },
    powerResultToast(res, word) {
      const bad = res.filter(x => !x.ok);
      if (bad.length) this.toast(bad.map(x => x.name).join(', ') + ' did not answer', true);
      else this.toast(this.plural(res.length, 'device', 'devices') + ' ' + word);
    },
    async loadSchedules() {
      this.psched = (await this.run(() => this.api('GET', '/power/schedules'))) || [];
      const s = await this.run(() => this.api('GET', '/settings/power'));
      if (s) this.pset = { autoCorrect: s.auto_correct, kinds: s.kinds, off: Object.fromEntries(s.kinds.map(k => [k, s.checkout_off.includes(k)])) };
    },
    async addSchedule() {
      const s = await this.run(() => this.api('POST', '/power/schedules', { ...this.pnew, device_id: Number(this.pnew.device_id), enabled: true }), 'Schedule saved');
      if (s) { this.pnew.device_id = ''; this.loadSchedules(); }
    },
    async toggleSchedule(s) {
      const ok = await this.run(() => this.api('POST', '/power/schedules', { ...s, enabled: !s.enabled }), s.enabled ? 'Schedule paused' : 'Schedule on');
      if (ok) this.loadSchedules();
    },
    async removeSchedule(s) {
      const ok = await this.run(() => this.api('DELETE', `/power/schedules/${s.id}`), 'Schedule removed');
      if (ok) this.loadSchedules();
    },
    async savePowerSettings() {
      const checkout_off = this.pset.kinds.filter(k => this.pset.off[k]);
      const ok = await this.run(() => this.api('POST', '/settings/power', { checkout_off, auto_correct: this.pset.autoCorrect }), 'Saved');
      if (ok) this.loadSchedules();
    },
    async loadIncidents() {
      const r = await this.run(() => this.api('GET', '/power/incidents'));
      if (r) { this.pinc = r.incidents; this.pclean = r.cleaning; }
      if (this.has('power.view')) this.farList('incidents', '/power/incidents', v => { this.pastInc = v; }, 10);
      if (!this.rooms.length) this.rooms = (await this.run(() => this.api('GET', '/rooms'))) || [];
    },
    pwTab: 'rooms', pwPage: '',
    async loadPowerAll() {
      if (!this.pwPage) {
        try {
          const r = await fetch('power.html' + new URL(document.querySelector('script[src*="app.js"]').src).search); if (!r.ok) throw r;
          this.pwPage = await r.text();
        } catch { this.toast('Room power could not open. Check the connection to the hotel server, then try again.', true); return; }
      }
      return this.has('power.view') ? Promise.all([this.loadPower(), this.loadIncidents(), this.loadSchedules()]) : this.loadIncidents();
    },
    deviceError(d) { return /cannot reach|refused|timeout|no route/i.test(d.last_error) ? 'It does not answer. Check that it has power and is on the hotel Wi-Fi.' : d.last_error; },
    openIncidents() { return this.pinc.filter(i => !i.resolved_at); },
    incidentText(i) {
      const where = i.room_number ? 'Room ' + i.room_number : i.device_name;
      return (i.kind === 'tamper' ? 'Power on in an empty room: ' : 'Not answering: ') + where;
    },
    // Rooms nobody is checked into, for cleaning power.
    emptyRooms() { return this.rooms.filter(r => r.active && !r.occupied); },
    async startCleaning() {
      if (!this.cleanRoom) return;
      const a = await this.run(() => this.api('POST', `/power/rooms/${this.cleanRoom}/cleaning`, {}),
        'Power on for cleaning');
      if (a) { this.cleanRoom = ''; this.loadPowerAll(); }
    },
    async resolveIncident(i) {
      const ok = await this.run(() => this.api('POST', `/power/incidents/${i.id}/resolve`, { note: this.incNote[i.id] || '' }), 'Incident resolved');
      if (ok) { delete this.incNote[i.id]; this.loadPowerAll(); }
    },
  };
}
