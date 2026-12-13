// Power page additions (T31): power incidents, cleaning power, device health.
// Joined into app() with one line ("...powerPage(),") to keep merges small.
function powerPage() {
  return {
    pinc: [], pclean: [], cleanRoom: '', incNote: {},
    async loadIncidents() {
      const r = await this.run(() => this.api('GET', '/power/incidents'));
      if (r) { this.pinc = r.incidents; this.pclean = r.cleaning; }
      if (!this.rooms.length) this.rooms = (await this.run(() => this.api('GET', '/rooms'))) || [];
    },
    loadPowerAll() {
      return this.can('admin', 'frontdesk') ? Promise.all([this.loadPower(), this.loadIncidents()]) : this.loadIncidents();
    },
    openIncidents() { return this.pinc.filter(i => !i.resolved_at); },
    pastIncidents() { return this.pinc.filter(i => i.resolved_at).slice(0, 20); },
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
