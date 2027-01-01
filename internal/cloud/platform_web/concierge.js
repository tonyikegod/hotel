(() => {
  function showResults() {
    const results = document.getElementById('concierge-results');
    if (!results || typeof HTMLDialogElement === 'undefined') return;
    const dialog = document.createElement('dialog');
    dialog.className = 'cc-dialog';
    dialog.setAttribute('aria-labelledby', 'cc-results-title');
    const close = document.createElement('button');
    close.type = 'button';
    close.className = 'light cc-close';
    close.textContent = 'Close results';
    const place = document.createComment('concierge results');
    results.before(place);
    dialog.append(close, results);
    document.body.append(dialog);
    close.addEventListener('click', () => dialog.close());
    dialog.addEventListener('close', () => {
      place.replaceWith(results);
      dialog.remove();
      document.getElementById('cc-question')?.focus();
    });
    try { dialog.showModal(); } catch {
      place.replaceWith(results);
      dialog.remove();
    }
  }

  function connect() {
    const form = document.getElementById('concierge-form');
    if (!form || !window.fetch) return;
    const gps = form.querySelector('#cc-gps');
    if (gps && navigator.geolocation) {
      gps.hidden = false;
      const use = gps.querySelector('#cc-use-gps');
      const clear = gps.querySelector('#cc-clear-gps');
      const status = gps.querySelector('#cc-gps-status');
      const lat = gps.querySelector('[name="lat"]');
      const lng = gps.querySelector('[name="lng"]');
      const reset = () => {
        lat.value = ''; lng.value = ''; clear.hidden = true;
        status.textContent = 'Using your selected state and town.';
      };
      clear.addEventListener('click', reset);
      form.querySelector('[name="state"]')?.addEventListener('change', reset);
      form.querySelector('[name="location"]')?.addEventListener('input', reset);
      use.addEventListener('click', () => {
        use.disabled = true; status.textContent = 'Waiting for location permission…';
        navigator.geolocation.getCurrentPosition(position => {
          lat.value = position.coords.latitude.toFixed(3);
          lng.value = position.coords.longitude.toFixed(3);
          clear.hidden = false; use.disabled = false;
          status.textContent = 'Approximate location ready. Choose a radius and find hotels.';
        }, () => {
          reset(); use.disabled = false;
          status.textContent = 'Location unavailable. Choose your town and state instead.';
        }, { enableHighAccuracy: false, maximumAge: 60000, timeout: 12000 });
      });
    }
    form.addEventListener('submit', async event => {
      event.preventDefault();
      if (form.getAttribute('aria-busy') === 'true') return;
      const data = new URLSearchParams(new FormData(form));
      if (event.submitter?.name) data.set(event.submitter.name, event.submitter.value);
      form.querySelector('[data-concierge-status]')?.remove();
      const status = document.createElement('p');
      status.dataset.conciergeStatus = '';
      status.setAttribute('role', 'status');
      status.textContent = 'Checking your request…';
      form.append(status);
      form.setAttribute('aria-busy', 'true');
      const buttons = Array.from(form.querySelectorAll('button'));
      buttons.forEach(button => { button.disabled = true; });
      const controller = new AbortController();
      const timer = setTimeout(() => controller.abort(), 15000);
      try {
        const response = await fetch(form.action, {
          method: 'POST', body: data, credentials: 'same-origin', signal: controller.signal,
          headers: { 'Accept': 'text/html' }
        });
        if (response.status === 429) throw new Error('wait');
        if (!response.ok) throw new Error('Request failed');
        const page = new DOMParser().parseFromString(await response.text(), 'text/html');
        const next = page.getElementById('concierge');
        if (!next) throw new Error('Missing assistant');
        document.getElementById('concierge').replaceWith(next);
        connect();
        if (document.getElementById('concierge-results')) showResults();
        else next.querySelector('#cc-answer')?.focus(); // the answer first, read out and in view
      } catch (error) {
        status.textContent = error.message === 'wait' ? 'Too many searches just now. Please wait a minute and try again.' : 'Unable to check right now. Try again or open the hotel search.';
        form.removeAttribute('aria-busy');
        buttons.forEach(button => { button.disabled = false; });
      } finally {
        clearTimeout(timer);
      }
    });
  }
  connect();
  showResults();
})();
