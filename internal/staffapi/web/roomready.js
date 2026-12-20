// A room that isn't clean yet (T102). The server refuses to put a guest in
// it; this asks the desk which of the three allowed things to do instead:
// another room, record the guest as waiting, or ask a manager.
function roomReady() {
  return {
    rr: null,
    // Resolves to 'room', 'wait', { reason } for a manager, or null (Not now).
    // can.wait: what the waiting choice is called; leave it out where a guest
    // is already in the hotel.
    askRoom(msg, can) {
      return new Promise(resolve => {
        this.rr = { msg: msg.charAt(0).toUpperCase() + msg.slice(1).split('. ')[0] + '.', wait: can.wait || '', room: can.room || 'Choose another room',
          manager: false, reason: '', resolve };
      });
    },
    rrDone(v) { const a = this.rr; this.rr = null; if (a) a.resolve(v); },
    // Sends body; if the room isn't clean, asks, and sends the manager's
    // reason. Returns the answer, 'room', 'wait' or null. Other problems are
    // shown here, except those in pass (the caller handles them).
    async sendRoom(path, body, can, pass) {
      this.busy = true;
      try { return await this.api('POST', path, body); }
      catch (e) {
        if (pass && e.code === pass) throw e;
        if (e.code !== 'room_not_ready') { this.toast(e.message, true); return null; }
        this.busy = false;
        const pick = await this.askRoom(e.message, can);
        if (!pick || typeof pick === 'string') return pick;
        return await this.sendRoom(path, { ...body, override_reason: pick.reason }, can, pass);
      } finally { this.busy = false; }
    },
    async guestWaits(ref) {
      const b = await this.run(() => this.api('POST', `/bookings/${ref}/arrived`, {}));
      if (b) { this.toast(b.guest.name + " is waiting. You will be told when room " + b.room_number + ' is ready.'); this.refreshStatus(); this.load(); }
      return b;
    },
    notClean(s) { return s === 'dirty' || s === 'cleaning'; },
    // For a booked guest: the chip beside their name.
    roomChip(b) {
      if (b.status !== 'confirmed' || b.check_in > this.today || !b.room_status) return null;
      const since = b.arrived_at ? ' · waiting since ' + fmtTime(b.arrived_at) : '';
      if (b.room_status === 'out_of_order') return { cls: 'bad', short: 'Out of order', text: 'Room out of order' + since };
      if (this.notClean(b.room_status)) return { cls: 'warn', short: b.room_status === 'cleaning' ? 'Being cleaned' : 'Not clean yet', text: (b.room_status === 'cleaning' ? 'Room being cleaned' : 'Room not clean yet') + since };
      return b.arrived_at ? { cls: 'good', short: 'Room ready', text: 'Room ready' + since } : null;
    },
  };
}
