// Never answer the platform's /h/ routes, including cloud staff requests.
// Only the dedicated hotel server gets offline shell fallback.
const scope = new URL(self.registration.scope);
const prefix = 'hms-staff-' + scope.pathname + ':';
const version = prefix + 'BUILD';
const files = [
  './', 'app.css', 'app.js', 'install.js', 'alpine.min.js', 'dash.js', 'desk.js', 'roomready.js', 'pager.js', 'expenses.js', 'company.js', 'accounts.js', 'accounts.css', 'accounts.html', 'groups.js',
  'housekeeping.js', 'maintenance.js', 'content.js', 'content.css', 'content.html', 'guesthelp.js', 'guesthelp.html', 'notifications.js', 'pos_extras.js', 'power2.js', 'power.css', 'power.html',
  'help/', 'help/guide.css', 'help/today.png', 'help/stock.png', 'help/kitchen.png',
  'roles.js', 'shifts.js', 'shell.js', 'icons.svg', 'manifest.webmanifest', '192.png', '512.png', 'logo.svg', 'night.svg',
  'fonts/outfit-latin-400-normal.woff2', 'fonts/outfit-latin-500-normal.woff2', 'fonts/outfit-latin-600-normal.woff2'
].map(name => new URL(name,scope).href);
self.addEventListener('install', event => {
  if (scope.pathname === '/') event.waitUntil(caches.open(version).then(c => c.addAll(files)));
});
self.addEventListener('activate', event => event.waitUntil(caches.keys()
  .then(keys => Promise.all(keys.filter(k => k.startsWith(prefix) && k !== version).map(k => caches.delete(k))))
  .then(() => clients.claim())));
self.addEventListener('fetch', event => {
  const r = event.request;
  if (scope.pathname !== '/' || r.method !== 'GET' || !files.includes(r.url.split('#')[0])) return; // the page's own address ends in #/rooms and so on
  event.respondWith(fetch(r).catch(() => caches.open(version).then(c => c.match(r))));
});
