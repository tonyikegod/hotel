// Progressive enhancement. Keep the actual search fields (including their
// names, limits and current values) in the same form, even in the dialog.
(() => {
  const form = document.querySelector('form.trip,form.sbar');
  if (!form || !window.HTMLDialogElement?.prototype.showModal) return;
  const home = form.classList.contains('trip');
  const field = key => form.elements.namedItem(key);
  const [arrival, departure, adults, children, rooms] =
    ['check_in', 'check_out', 'adults', 'children', 'rooms'].map(field);
  const inputs = [arrival, departure, adults, children, rooms];
  if (inputs.some(x => !x)) return;
  const destination = field('q');
  const placeholder = destination.placeholder;
  const selectedPlace = () => [field('city')?.value, field('state')?.value].filter(Boolean).join(', ');

  destination.addEventListener('focus', () => destination.placeholder = selectedPlace() || 'Try “Ikeja tonight”');
  destination.addEventListener('blur', () => destination.placeholder = selectedPlace() || placeholder);
  const node = (tag, cls, text) => {
    const el = document.createElement(tag);
    el.className = cls;
    if (text) el.textContent = text;
    return el;
  };
  const action = (label, cls, handler) => {
    const el = node('button', cls, label);
    el.type = 'button';
    el.onclick = handler;
    return el;
  };
  // A place chosen from suggestions is stored in separate filters. Let a
  // guest start another destination without clearing the dates or amenities.
  if (!home) {
    const change = action('Change place', 'stay-place', () => {
      for (const key of ['city','state','km','lat','lng']) {
        const input = field(key);
        if (input) {
          input.value = '';
          if (input.type === 'hidden') input.disabled = true;
        }
      }
      if (field('sort')?.value === 'distance') field('sort').value = '';
      destination.value = '';
      destination.dispatchEvent(new Event('input', {bubbles:true}));
      updatePlace();
      destination.focus();
    });
    function updatePlace() {
      const place = selectedPlace();
      change.hidden = !place;
      destination.placeholder = place || placeholder;
    }
    destination.closest('label').after(change);
    for (const key of ['city','state']) field(key)?.addEventListener('change',updatePlace);
    addEventListener('pageshow',updatePlace);
    updatePlace();
  }
  const plural = (n, one, many = one + 's') => n + ' ' + (+n === 1 ? one : many);
  const day = 86400000;
  const date = x => new Date(x + 'T00:00:00Z');
  const add = (x, n) => new Date(+date(x) + n * day).toISOString().slice(0, 10);
  // Nigeria is UTC+1 year round. A visitor can be in a different time zone.
  const today = () => new Date(Date.now() + 3600000).toISOString().slice(0, 10);
  const short = x => date(x).toLocaleDateString('en-GB', {
    day:'numeric', month:'short', timeZone:'UTC',
    year:x.slice(0,4) === today().slice(0,4) ? undefined : 'numeric'
  });
  const lengths = () => (date(departure.value) - date(arrival.value)) / day;
  const summary = () => {
    const group = [plural(adults.value, 'adult')];
    if (+children.value) group.push(plural(children.value, 'child', 'children'));
    group.push(plural(rooms.value, 'room'));
    const when = arrival.value && departure.value ? short(arrival.value) + ' – ' + short(departure.value) : 'Any dates';
    return when + ' · ' + group.join(', ');
  };

  const trigger = form.querySelector('.trip-more,.sbar-more') || action('', 'sbar-more', null);
  if (!home) form.insertBefore(trigger, form.querySelector('button:not([type])'));
  const panel = node('dialog', 'stay-picker');
  panel.id = 'stay-options';
  panel.setAttribute('aria-labelledby', 'stay-title');
  const head = node('div', 'stay-head');
  const title = node('h2', '', 'Dates and guests');
  title.id = 'stay-title';
  const close = action('×', 'stay-close', () => panel.close());
  close.setAttribute('aria-label', 'Cancel changes');
  head.append(title, close);
  const body = node('div', 'stay-body');
  const quick = node('div', 'stay-quick');
  const dateRow = node('div', 'stay-dates');
  dateRow.append(arrival.closest('label'), departure.closest('label'));
  const nights = node('div', 'stay-duration');
  const duration = node('strong', '');
  duration.setAttribute('role', 'status');
  const clear = action('Clear dates', 'stay-link', () => {
    arrival.value = departure.value = '';
    refresh();
  });
  const lengthStep = delta => {
    const button = action(delta > 0 ? '+' : '−', 'stay-step', () => {
      departure.value = add(departure.value, delta);
      refresh();
    });
    button.setAttribute('aria-label', delta > 0 ? 'Add a night' : 'Remove a night');
    return button;
  };
  const less = lengthStep(-1), more = lengthStep(1);
  nights.append(duration, clear);
  const length = node('div','stay-count stay-length');
  const number = node('strong','');
  number.setAttribute('role', 'status');
  length.append(node('span','','Nights'), less, number, more);
  body.append(quick, dateRow, nights, length);
  const counts = node('div', 'stay-counts');
  const steppers = [];
  for (const input of [adults, children, rooms]) {
    const row = node('div', 'stay-count');
    const label = input.closest('label');
    const name = label.textContent.trim();
    input.id = 'stay-' + input.name;
    input.inputMode = 'numeric';
    label.htmlFor = input.id;
    const step = delta => {
      const button = action(delta > 0 ? '+' : '−', 'stay-step', () => {
        delta > 0 ? input.stepUp() : input.stepDown();
        refresh();
      });
      button.setAttribute('aria-label', (delta > 0 ? 'Increase ' : 'Decrease ') + name.toLowerCase());
      steppers.push(() => button.disabled = input.value !== '' && (delta > 0 ? +input.value >= +input.max : +input.value <= +input.min));
      return button;
    };
    row.append(label, step(-1), input, step(1));
    counts.append(row);
  }
  body.append(counts);
  const footer = node('div', 'stay-footer');
  const error = node('div', 'stay-error');
  error.setAttribute('role','alert');
  const done = action('Done', 'stay-done', apply);
  footer.append(error, done);
  panel.append(head, body, footer);
  form.append(panel);
  form.classList.add('trip-ready');
  form.classList.remove('slim');
  if (home) form.classList.add('compact');
  trigger.setAttribute('aria-controls',panel.id);
  trigger.setAttribute('aria-haspopup','dialog');

  let saved, durationDays;
  function describe() {
    trigger.textContent = home && !arrival.value && !departure.value && +adults.value === 1 && !+children.value && +rooms.value === 1
      ? 'Add dates and guests' : summary();
    trigger.setAttribute('aria-expanded', String(panel.open));
  }
  function presets() {
    const now = today(), weekday = date(now).getUTCDay();
    const friday = weekday === 6 ? now : add(now, (5 - weekday + 7) % 7);
    return [['Tonight', now, 1], ['Tomorrow', add(now,1), 1], ['This weekend', friday, weekday === 6 ? 1 : 2]];
  }
  function refresh() {
    const start = arrival.value, end = departure.value;
    arrival.min = today();
    departure.min = add(start || today(), 1);
    departure.max = add(start || today(), 365);
    const len = lengths();
    const valid = len > 0 && len <= 365 && start >= today();
    if (valid) durationDays = len;
    length.hidden = !valid;
    number.textContent = valid ? len : '';
    less.disabled = !valid || len <= 1;
    more.disabled = !valid || len >= 365;
    duration.textContent = valid ? short(start) + ' – ' + short(end)
      : !start && !end ? 'Dates are optional' : !start ? 'Choose check-in' : !end ? 'Choose check-out' : 'Check your dates';
    clear.hidden = !start && !end;
    error.textContent = '';
    departure.setCustomValidity('');
    for (const update of steppers) update();
    presets().forEach(([,first,n],i) => quick.children[i].setAttribute('aria-pressed',String(start === first && len === n)));
  }
  for (const [i, [name]] of presets().entries()) {
    quick.append(action(name, '', () => {
      const [,first,n] = presets()[i];
      arrival.value = first;
      departure.value = add(first,n);
      refresh();
    }));
  }
  arrival.addEventListener('change', () => {
    if (arrival.value && arrival.value >= today()) departure.value = add(arrival.value,durationDays);
    if (!arrival.value) departure.value = '';
    refresh();
  });
  body.addEventListener('input', e => {
    if (e.target !== arrival) refresh();
  });
  function open() {
    if (panel.open) return;
    saved = inputs.map(i => i.value);
    durationDays = 1;
    refresh();
    panel.showModal();
    body.scrollTop = 0;
    trigger.setAttribute('aria-expanded','true');
  }
  function apply() {
    refresh();
    const incomplete = !!arrival.value !== !!departure.value;
    const bad = incomplete ? (arrival.value ? departure : arrival) : inputs.find(x => !x.validity.valid);
    if (bad) {
      error.textContent = incomplete ? 'Choose both dates, or clear dates to search without them.'
        : bad.type === 'date' ? 'Choose a stay of 1 to 365 nights starting today or later.'
        : 'Enter a whole number from ' + bad.min + ' to ' + bad.max + ' for ' + bad.name + '.';
      bad.focus();
      return;
    }
    if (+rooms.value > +adults.value) {
      error.textContent = 'Each room needs at least one adult. Add an adult or choose fewer rooms.';
      adults.focus();
      return;
    }
    saved = null;
    if (!arrival.value) for (const k of ['free','cancel']) {
      const check = field(k);
      if (check) check.checked = false;
    }
    panel.close();
    describe();
  }
  panel.addEventListener('close', () => {
    if (panel.open) return;
    if (saved) inputs.forEach((input,i) => input.value = saved[i]);
    saved = null;
    refresh();
    describe();
  });
  panel.addEventListener('keydown', e => {
    if (e.key === 'Enter' && e.target.tagName === 'INPUT') { e.preventDefault(); apply(); }
  });
  form.addEventListener('invalid', e => {
    if (panel.contains(e.target) && !panel.open) open();
  }, true);
  document.querySelector('.edit-guests')?.addEventListener('click', e => {
    e.preventDefault();
    open();
    adults.focus();
  });
  trigger.onclick = open;
  describe();
  addEventListener('pageshow',describe);

  // The shortcuts are the same checkboxes as the full filter panel.
  if (!home) {
    // The existing Show all link removes the whole trip. Offer a smaller
    // change first, and leave availability and payment requirements alone.
    const all = document.querySelector('#results .none .ctas a[href="/find"]');
    if (all) {
      const retry = new URL(location.href);
      const loosen = ['min','max','has','rating'];
      if (loosen.some(key => retry.searchParams.get(key))) {
        for (const key of [...loosen,'page']) retry.searchParams.delete(key);
        const link = node('a','btn stay-retry','Try without price, rating or facilities');
        link.href = retry.href;
        all.classList.add('light');
        all.before(link);
      }
    }
    const shelf = node('div','stay-filters');
    const checks = [...form.elements].filter(x => x.name === 'has');
    for (const key of ['power','wifi','pool','parking','ac']) {
      const c = checks.find(x => x.value === key);
      if (!c) continue;
      const button = action(c.closest('label').textContent.trim(), '', () => {
        c.checked = !c.checked;
        sync();
        form.requestSubmit();
      });
      function sync() { button.setAttribute('aria-pressed',String(c.checked)); }
      sync();
      c.addEventListener('change',sync);
      addEventListener('pageshow',sync);
      shelf.append(button);
    }
    if (shelf.childElementCount) {
      // On a phone the buttons and quick filters share one row to swipe (T224).
      const tools = form.nextElementSibling, phone = matchMedia('(max-width:860px)');
      const put = () => { if (phone.matches) tools?.append(shelf); else tools?.after(shelf); };
      put();
      phone.addEventListener('change',put);
    }
  }
})();
