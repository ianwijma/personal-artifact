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

  // LIVE-FEATURE-HOOK

  rt.features.forEach(function (f) {
    try { f(rt); } catch (e) { /* ignore */ }
  });
})();
