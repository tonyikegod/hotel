// A relative registration keeps every hotel in its own staff scope.
if (window.isSecureContext && 'serviceWorker' in navigator) {
  navigator.serviceWorker.register('./staff-sw.js', {scope:'./', updateViaCache:'none'}).catch(() => {});
}
let pendingInstall;
window.addEventListener('beforeinstallprompt', event => {
  event.preventDefault();
  pendingInstall = event;
});
async function installStaff() {
  if (pendingInstall) {
    const event = pendingInstall;
    pendingInstall = null;
    await event.prompt();
    return;
  }
  alert('Open your browser menu on Android, or tap Share in Safari on iPhone. Choose Add to Home Screen. On a plain HTTP hotel address choose Create shortcut. Stay on the hotel Wi-Fi to work.');
}
