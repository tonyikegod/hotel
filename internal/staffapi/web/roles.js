// Roles, permissions and supervisor approval (T15). Kept apart from app.js;
// joined into the app with one line (...rolesPage()).
function rolesPage() {
  return {
    permCatalog: [], defaults: {}, lastApprover: '', roleList: [], roleEdit: null, apr: { void: '', discount: '' }, approval: null,

    async loadRoles() {
      const r = await this.api('GET', '/permissions').catch(() => null);
      if (!r) return;
      this.permCatalog = r.permissions; this.defaults = r.defaults;
      this.roleList = await this.api('GET', '/roles').catch(() => []) || [];
      const a = await this.api('GET', '/settings/approvals').catch(() => null);
      if (a) this.apr = { void: a.void_limit_kobo == null ? '' : String(a.void_limit_kobo / 100), discount: a.discount_limit_kobo == null ? '' : String(a.discount_limit_kobo / 100) };
    },
    permQuery: "",
    matchingPerms() { const q = this.permQuery.trim().toLowerCase(); return this.permCatalog.filter(p => (p.area + " " + p.label + " " + p.key).toLowerCase().includes(q)); },
    permAreas() { return [...new Set(this.matchingPerms().map(p => p.area))]; },
    permsIn(area) { return this.matchingPerms().filter(p => p.area === area); },
    roleName(code) { const r = this.roleList.find(x => x.code === code); return r ? r.name : code; },
    baseRoles() { return this.roleList.filter(r => r.builtin && r.code !== 'admin'); },
    defaultsFor(base) { return [...((this.defaults || {})[base] || [])]; },
    // added / removed: how one person's permissions differ from their role's.
    permMark(s, key) {
      const role = this.roleList.find(r => r.code === s.role);
      if (!role) return '';
      const has = (s.perms || []).includes(key), roleHas = role.perms.includes(key);
      return has && !roleHas ? 'added' : !has && roleHas ? 'removed' : '';
    },

    // Cashier: sees bookings to find a bill, takes payments, runs a shift.
    // Can't check guests in or out, change prices, void, refund or discount.
    newRole(kind) {
      const cashier = ['booking.view', 'folio.post', 'invoice.manage', 'shift.own', 'maintenance.report', 'stock.request'];
      this.roleEdit = { id: 0, name: kind ? 'Cashier' : '', base: 'frontdesk', builtin: false, perms: kind ? cashier : this.defaultsFor('frontdesk') };
    },
    editRole(r) { this.roleEdit = { ...r, perms: [...r.perms] }; },
    async saveRole() {
      const r = this.roleEdit;
      const saved = await this.run(() => this.api('POST', '/roles', { id: r.id, name: r.name, base: r.base, perms: r.perms }), 'Role saved');
      if (saved) { this.roleEdit = null; this.loadRoles(); this.loadMe(); }
    },
    async deleteRole(r) {
      if (!await this.confirmAsk('Delete the role ' + r.name + '?', { yes: 'Delete', danger: true })) return;
      if (await this.run(() => this.api('DELETE', '/roles/' + r.id), 'Role deleted')) { this.roleEdit = null; this.loadRoles(); }
    },
    async saveStaffPerms(s) {
      const r = await this.run(() => this.api('POST', `/staff/${s.id}/permissions`, { perms: s.perms }), 'Permissions saved');
      if (r) { this.editing = { ...r, password: '' }; this.loadSetup(); }
    },
    async resetStaffPerms(s) {
      const r = await this.run(() => this.api('POST', `/staff/${s.id}/permissions`, { perms: null }), "Back to the role's permissions");
      if (r) { this.editing = { ...r, password: '' }; this.loadSetup(); }
    },
    async clearPIN(s) {
      if (!await this.confirmAsk('Remove ' + (s.full_name || s.username) + "'s supervisor PIN?", { body: 'They can set a new one under Password.', yes: 'Remove the PIN', danger: true })) return;
      if (await this.run(() => this.api('POST', `/staff/${s.id}/clear-pin`), 'PIN removed')) { this.editing = null; this.loadSetup(); }
    },
    async saveApprovals() {
      const kobo = v => String(v).trim() === '' ? null : Math.round(parseFloat(String(v).replace(/,/g, '')) * 100);
      const body = { void_limit_kobo: kobo(this.apr.void), discount_limit_kobo: kobo(this.apr.discount) };
      if ([body.void_limit_kobo, body.discount_limit_kobo].some(v => v !== null && !(v >= 0))) { this.toast('Enter an amount in naira, or leave it empty', true); return; }
      await this.run(() => this.api('POST', '/settings/approvals', body), 'Approval limits saved');
    },
    async setPIN() {
      const p = this.pw;
      const ok = await this.run(() => this.api('POST', '/auth/pin', { password: p.pinPass, pin: p.pin }), 'PIN saved');
      if (ok) { p.pinPass = ''; p.pin = ''; this.loadMe(); }
    },

    // A void or discount over the hotel's limit: the server asks for a
    // supervisor, and api() waits here for their username and PIN.
    askApproval(msg) {
      return new Promise(resolve => {
        this.approval = { msg, username: this.lastApprover || '', pin: '', resolve };
      });
    },
    approvalSubmit() {
      const a = this.approval; this.approval = null; this.lastApprover = a.username;
      a.resolve({ username: a.username.trim(), pin: a.pin });
    },
    approvalCancel() {
      const a = this.approval; this.approval = null;
      if (a) a.resolve(null);
    },
  };
}
