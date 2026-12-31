// Gallery actions: forms and buttons with data-api call /api/v1 (or /login)
// with fetch; the session cookie authenticates. No inline script (CSP).
(function () {
  'use strict';

  function show(text, ok) {
    var m = document.getElementById('msg');
    if (!m) return;
    m.textContent = text;
    m.className = ok ? 'ok' : 'err';
  }

  // formBody builds the JSON body from a form's named fields.
  function formBody(form) {
    var body = {};
    Array.prototype.forEach.call(form.elements, function (el) {
      if (!el.name) return;
      if (el.type === 'checkbox' && el.hasAttribute('data-in-list')) { // checked boxes of one name form a list
        body[el.name] = body[el.name] || [];
        if (el.checked) body[el.name].push(el.value);
        return;
      }
      if (el.type === 'checkbox') { body[el.name] = el.checked; return; }
      var v = el.value;
      if (v === '' && el.hasAttribute('data-skip-empty')) return;
      if (v === '' && el.hasAttribute('data-null-empty')) { body[el.name] = null; return; }
      if (el.hasAttribute('data-int')) {
        var n = parseInt(v, 10);
        body[el.name] = isNaN(n) ? v : n; // not a number: the server rejects it, instead of null resetting the value
        return;
      }
      if (el.hasAttribute('data-list')) {
        body[el.name] = v.split(',').map(function (s) { return s.trim(); }).filter(Boolean);
        return;
      }
      body[el.name] = v;
    });
    return body;
  }

  function call(el, method, url, body, form) {
    var opts = { method: method, credentials: 'same-origin', headers: {} };
    if (body !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    show('Working...', true);
    fetch(url, opts).then(function (res) {
      if (res.status === 204) return { ok: true, data: {} };
      return res.json().catch(function () { return {}; }).then(function (data) {
        return { ok: res.ok, data: data };
      });
    }).then(function (r) {
      if (!r.ok) {
        show((r.data.error && r.data.error.message) || 'Request failed', false);
        return;
      }
      var out = el.getAttribute('data-show');
      if (out) {
        var box = document.getElementById('out');
        box.textContent = 'Copy it now, it is shown only once: ' + r.data[out];
        box.hidden = false;
        show('Created. Reload the page to see the list.', true);
        return;
      }
      var to = el.getAttribute('data-redirect');
      var field = el.getAttribute('data-redirect-field');
      if (field && form) to = form.elements[field].value;
      if (to) { window.location.assign(to); } else { window.location.reload(); }
    }).catch(function () { show('Network error', false); });
  }

  document.addEventListener('submit', function (e) {
    var f = e.target;
    if (!f.getAttribute || !f.getAttribute('data-api')) return;
    e.preventDefault();
    var url = f.getAttribute('data-api');
    var part = f.getAttribute('data-api-field'); // the named field's value is the last path segment
    if (part) url += '/' + encodeURIComponent(f.elements[part].value);
    call(f, f.getAttribute('data-method') || 'POST', url, formBody(f), f);
  });

  // A field with data-autosave saves its form as soon as it changes, so a
  // picked value is never lost by leaving the page. data-autosave-skip names a
  // value that needs more input first (it saves with the form's button).
  document.addEventListener('change', function (e) {
    var el = e.target;
    if (!el.hasAttribute || !el.hasAttribute('data-autosave') || !el.form) return;
    if (el.value === el.getAttribute('data-autosave-skip')) return;
    // A password typed for another mode would make the save fail: drop it.
    Array.prototype.forEach.call(el.form.querySelectorAll('input[type=password]'), function (p) { p.value = ''; });
    if (el.form.requestSubmit) el.form.requestSubmit(); else el.form.dispatchEvent(new Event('submit', { cancelable: true, bubbles: true }));
  });

  document.addEventListener('click', function (e) {
    var b = e.target.closest && e.target.closest('button[data-api]');
    if (!b) return;
    var c = b.getAttribute('data-confirm');
    if (c && !window.confirm(c)) return;
    var body = b.getAttribute('data-body');
    call(b, b.getAttribute('data-method') || 'POST', b.getAttribute('data-api'),
      body ? JSON.parse(body) : undefined, null);
  });

  // Pull down to reload (D53). Only as an iPhone/iPad home screen app: browsers and
  // Android have their own.
  if (window.navigator.standalone === true) (function () {
    var PULL = 130; // finger distance in px; same as the page view (shell.js)
    var ns = 'http://www.w3.org/2000/svg';
    var el = document.createElement('div'), svg = document.createElementNS(ns, 'svg'), path = document.createElementNS(ns, 'path');
    el.className = 'pull';
    el.setAttribute('aria-hidden', 'true');
    svg.setAttribute('viewBox', '0 0 24 24');
    path.setAttribute('d', 'M19 12a7 7 0 1 1-2-4.9L19 9M19 4v5h-5');
    svg.appendChild(path); el.appendChild(svg); document.body.appendChild(el);

    var x0 = 0, y0 = 0, t0 = 0, y = 0, state = 0; // 0 = no pull, 1 = finger down, 2 = pulling
    function draw() {
      el.classList.toggle('on', y > 0);
      el.classList.toggle('armed', y >= PULL);
      el.style.setProperty('--y', y / 2 + 'px');
      el.style.setProperty('--a', y * 2 + 'deg');
    }
    function cancel() { state = 0; y = 0; draw(); }
    var opt = { passive: true };
    document.addEventListener('touchstart', function (e) {
      cancel();
      if (e.touches.length !== 1 || window.scrollY > 0) return;
      x0 = e.touches[0].screenX; y0 = e.touches[0].screenY; t0 = Date.now(); state = 1;
    }, opt);
    document.addEventListener('touchmove', function (e) {
      if (!state) return;
      if (e.touches.length !== 1 || window.scrollY > 0) { cancel(); return; }
      var dx = Math.abs(e.touches[0].screenX - x0), dy = e.touches[0].screenY - y0;
      if (state === 1) {
        if (Math.max(dx, Math.abs(dy)) < 10) return;
        if (dy <= dx || Date.now() - t0 > 400) { state = 0; return; } // sideways, up, or a long press
        state = 2;
      }
      if (dx > Math.max(dy, 10)) { cancel(); return; } // turned into a sideways swipe
      y = Math.min(Math.max(dy, 0), PULL * 1.3);
      draw();
    }, opt);
    document.addEventListener('touchend', function () {
      if (state === 2 && y >= PULL) { state = 0; window.location.reload(); } else cancel();
    }, opt);
    document.addEventListener('touchcancel', cancel, opt);
  })();
})();
