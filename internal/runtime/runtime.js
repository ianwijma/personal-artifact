/* Personal Artifacts page runtime. Injected into served HTML; exposes window.pa. */
(function () {
  'use strict';
  var el = document.currentScript;
  if (!el || window.pa) return;

  var page = el.getAttribute('data-pa-page');
  var version = parseInt(el.getAttribute('data-pa-version'), 10);
  var current = el.getAttribute('data-pa-current') === 'true';
  var token = el.getAttribute('data-pa-token');
  var origin = el.getAttribute('data-pa-origin') || '';

  // rt is private to this file. M5 (comments) and M7 (data, fetch) hook in here:
  // req() makes an authorised runtime call, features run once at startup.
  var rt = {
    page: page, version: version, current: current, token: token, origin: origin,
    updateListeners: [],
    features: [],
    req: function (path, init) {
      init = init || {};
      var headers = {};
      for (var k in (init.headers || {})) headers[k] = init.headers[k];
      headers.Authorization = 'PA-Page ' + token;
      return window.fetch(origin + path, {
        method: init.method || 'GET', headers: headers, body: init.body,
        credentials: 'omit', mode: 'cors'
      });
    }
  };

  window.pa = {
    page: page,
    version: version,
    // onUpdate(cb): cb(newVersion) runs when a newer version is published.
    onUpdate: function (cb) {
      if (typeof cb === 'function') rt.updateListeners.push(cb);
    }
    // data and fetch arrive with M7.
  };

  rt.notifyUpdate = function (n) {
    rt.updateListeners.forEach(function (cb) {
      try { cb(n); } catch (e) { /* page code must not break the runtime */ }
    });
  };

  // Live update (D20): never reloads by itself; shows a bar in a shadow root so
  // page styles do not leak in. Only on current-version paths.
  rt.features.push(function () {
    if (!rt.current || !window.EventSource) return;
    var host = null, text = null;

    function showBar(n) {
      if (!host) {
        host = document.createElement('div');
        host.setAttribute('data-pa-bar', '');
        var root = host.attachShadow({ mode: 'closed' });
        var style = document.createElement('style');
        style.textContent =
          ':host{all:initial;position:fixed;top:0;left:0;right:0;z-index:2147483647}' +
          '.bar{display:flex;gap:12px;align-items:center;justify-content:center;padding:8px 12px;' +
          'background:#1d4ed8;color:#fff;font:14px/1.3 system-ui,sans-serif}' +
          'button{font:inherit;cursor:pointer;border:1px solid #fff;border-radius:4px;padding:2px 10px;' +
          'background:transparent;color:#fff}' +
          'button.x{border:0;padding:2px 6px;font-size:18px}';
        var bar = document.createElement('div');
        bar.className = 'bar';
        bar.setAttribute('role', 'status');
        text = document.createElement('span');
        var reload = document.createElement('button');
        reload.textContent = 'Reload';
        reload.onclick = function () { location.reload(); };
        var close = document.createElement('button');
        close.className = 'x';
        close.setAttribute('aria-label', 'Dismiss');
        close.textContent = '×';
        close.onclick = function () { host.style.display = 'none'; };
        bar.appendChild(text); bar.appendChild(reload); bar.appendChild(close);
        root.appendChild(style); root.appendChild(bar);
        (document.body || document.documentElement).appendChild(host);
      }
      text.textContent = 'Version ' + n + ' is available.';
      host.style.display = '';
    }

    var es = new EventSource(rt.origin + '/_pa/live/' + encodeURIComponent(rt.page) +
      '?t=' + encodeURIComponent(rt.token));
    es.addEventListener('version', function (e) {
      var n = parseInt(e.data, 10);
      if (!n || n === rt.version) return;
      showBar(n);
      rt.notifyUpdate(n);
    });
  });

  rt.features.forEach(function (f) {
    try { f(rt); } catch (e) { /* ignore */ }
  });
})();
