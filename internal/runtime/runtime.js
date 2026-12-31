/* Personal Artifacts page runtime. Injected into served HTML; exposes window.pa. */
(function () {
  'use strict';
  var el = document.currentScript;
  if (!el || window.pa) return;

  // Workaround for brave-browser #62629: in opaque-origin documents Brave iOS wraps
  // fetch and never answers for string/Request input. URL objects are not intercepted.
  var nativeFetch = window.fetch;
  if (typeof nativeFetch === 'function') {
    window.fetch = function (input, init) {
      if (typeof input === 'string') {
        try { input = new URL(input, document.baseURI); } catch (e) { /* invalid: same rejection as before */ }
      }
      return nativeFetch.call(this, input, init);
    };
  }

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
      new Headers(init.headers || {}).forEach(function (v, k) { headers[k] = v; });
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
  };

  // Page data store (M7, D23): one shared key-value store per page, JSON values.
  // Failures reject with an Error that has .status and .code (e.g. quota_exceeded).
  function fail(res) {
    return res.json().catch(function () { return {}; }).then(function (d) {
      var e = new Error((d.error && d.error.message) || 'HTTP ' + res.status);
      e.status = res.status;
      e.code = d.error && d.error.code;
      throw e;
    });
  }
  var dataPath = '/_pa/data/' + encodeURIComponent(page);
  function dataKey(key) { return dataPath + '/' + encodeURIComponent(key); }
  window.pa.data = {
    // get(key): the value, or undefined when the key does not exist.
    get: function (key) {
      return rt.req(dataKey(key) + '?optional=1').then(function (res) {
        if (res.status === 204 || res.status === 404) return undefined;
        return res.ok ? res.json().then(function (d) { return d.value; }) : fail(res);
      });
    },
    set: function (key, value) {
      var body = JSON.stringify(value);
      if (body === undefined) return Promise.reject(new TypeError('pa.data.set: value is not JSON-serialisable (undefined, function or symbol)'));
      return rt.req(dataKey(key), { method: 'PUT', body: body, headers: { 'Content-Type': 'application/json' } })
        .then(function (res) { return res.ok ? undefined : fail(res); });
    },
    delete: function (key) {
      return rt.req(dataKey(key), { method: 'DELETE' }).then(function (res) {
        return res.ok || res.status === 404 ? undefined : fail(res);
      });
    },
    // list(prefix): [{key, value, updated_at}] sorted by key.
    list: function (prefix) {
      return rt.req(dataPath + '?prefix=' + encodeURIComponent(prefix || '')).then(function (res) {
        return res.ok ? res.json().then(function (d) { return d.items; }) : fail(res);
      });
    }
  };

  // Secret proxy (M7, D24): pa.fetch(name, path, init) calls the upstream of the secret
  // `name` with the key added by the server. Works only while the owner views the page
  // (else 403 owner_only). Resolves with the fetch Response; init is like fetch's
  // (method, body, and the headers Content-Type, Accept, Accept-Language).
  window.pa.fetch = function (name, path, init) {
    return rt.req('/_pa/proxy/' + encodeURIComponent(page) + '/' + encodeURIComponent(name) +
      '/' + String(path || '').replace(/^\/+/, ''), init);
  };

  // Page file storage (D45): pa.files.put(name, data) stores one file (a recording, an
  // upload). A page can only write; the owner reads the files back (file explorer, `pa files`).
  // data: Blob, File, ArrayBuffer, typed array or string. Resolves with {name, size, content_type, ...}.
  window.pa.files = {
    put: function (name, data, opts) {
      var type = (opts && opts.type) || (data && data.type) || 'application/octet-stream';
      return rt.req('/_pa/files/' + encodeURIComponent(page) + '/' + encodeURIComponent(name),
        { method: 'PUT', body: data, headers: { 'Content-Type': type } })
        .then(function (res) { return res.ok ? res.json() : fail(res); });
    }
  };

  // App bridge (D43): the page's frame is locked, so the browser refuses some features in
  // it (microphone, ...). The app shell around the frame does them for the page: rt.app()
  // sends one call and resolves with its answer; the shell can also send events.
  // Works in the framed and full page view, not on a bare /embed/ link.
  function appError(e) {
    e = e || {};
    var err = new Error(e.message || 'app call failed');
    if (e.name) err.name = e.name;
    err.code = e.code;
    return err;
  }
  var calls = {}, callSeq = 0, appEvents = {};
  rt.app = function (method, args) {
    var noApp = appError({ name: 'NotSupportedError', code: 'no_app',
      message: 'pa.' + method.split('.')[0] + ' needs the framed or full page view (/page/ or /full/), not the bare /embed/ link' });
    if (window.parent === window) return Promise.reject(noApp);
    return new Promise(function (resolve, reject) {
      var id = ++callSeq;
      // The app answers every call at once with pa:ack. No ack: the parent is not the app
      // (the page is embedded in another site).
      var c = calls[id] = { resolve: resolve, reject: reject };
      c.wait = setTimeout(function () { delete calls[id]; reject(noApp); }, 3000);
      window.parent.postMessage({ type: 'pa:call', id: id, method: method, args: args || {}, token: token }, rt.origin);
    });
  };
  // Tell the app when this document goes away, so it ends what it was doing for it.
  window.addEventListener('pagehide', function () {
    if (window.parent === window) return;
    try { window.parent.postMessage({ type: 'pa:unload' }, rt.origin); } catch (e) { /* no app */ }
  });
  window.addEventListener('message', function (e) {
    if (e.source !== window.parent || window.parent === window || (rt.origin && e.origin !== rt.origin)) return;
    var d = e.data;
    if (!d) return;
    if (d.type === 'pa:ack' && calls[d.id]) {
      clearTimeout(calls[d.id].wait);
    } else if (d.type === 'pa:result' && calls[d.id]) {
      var c = calls[d.id];
      delete calls[d.id];
      clearTimeout(c.wait);
      if (d.ok) c.resolve(d.value); else c.reject(appError(d.error));
    } else if (d.type === 'pa:event' && typeof appEvents[d.event] === 'function') {
      appEvents[d.event](d.data || {});
    }
  });

  // Microphone (D48, no page setting): the app asks the visitor for the microphone and
  // records for the page. pa.microphone.record({maxSeconds}) resolves
  // once recording runs, with {mimeType, done, stop(), cancel()}: stop() ends it and resolves
  // with the audio Blob; `done` resolves with the same Blob however the recording ended
  // (stop(), the app's Stop button, maxSeconds) and rejects (AbortError) on cancel().
  window.pa.microphone = {
    record: function (opts) {
      return rt.app('microphone.start', { maxSeconds: opts && opts.maxSeconds }).then(function (info) {
        var res, rej;
        var done = new Promise(function (a, b) { res = a; rej = b; });
        done.catch(function () { /* a page that only uses stop() gets no unhandled rejection */ });
        appEvents['microphone.end'] = function (d) {
          delete appEvents['microphone.end'];
          if (d.blob) res(d.blob); else rej(appError(d.error));
        };
        return {
          mimeType: info && info.mimeType,
          done: done,
          stop: function () { rt.app('microphone.stop').catch(function () { /* already ended */ }); return done; },
          cancel: function () { rt.app('microphone.cancel').catch(function () { /* already ended */ }); }
        };
      });
    }
  };

  rt.notifyUpdate = function (n) {
    rt.updateListeners.forEach(function (cb) {
      try { cb(n); } catch (e) { /* page code must not break the runtime */ }
    });
  };

  // Live update (D20): never reloads by itself; shows a bar in a shadow root so
  // page styles do not leak in. Only on current-version paths.
  // Print view (?_pa=print): no reload bar, no comment UI.
  var printing = /[?&]_pa=print(&|$)/.test(location.search);
  // Compare view (/embed/<id>@a~b/): marks are not in version b, so no comments.
  // A tokenized path is /embed/~<token>/<id>...
  var comparing = /^\/embed\/(~[^\/]+\/)?[^\/]*@\d+~\d+(\/|$)/.test(location.pathname);

  rt.features.push(function () {
    if (printing || !rt.current || !window.EventSource) return;
    var host = null, text = null, shown = 0, dismissed = 0;

    function showBar(n) {
      if (n === dismissed) return; // dismissed for N: only N+1 shows again
      shown = n;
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
        reload.onclick = function () {
          // Tell the app this move is the page's own reload, not a move to another site.
          if (window.parent !== window) window.parent.postMessage({ type: 'pa:reload' }, rt.origin);
          location.reload();
        };
        var close = document.createElement('button');
        close.className = 'x';
        close.setAttribute('aria-label', 'Dismiss');
        close.textContent = '×';
        close.onclick = function () { dismissed = shown; host.style.display = 'none'; };
        bar.appendChild(text); bar.appendChild(reload); bar.appendChild(close);
        root.appendChild(style); root.appendChild(bar);
        (document.body || document.documentElement).appendChild(host);
      }
      text.textContent = 'Version ' + n + ' is available.';
      host.style.display = '';
    }

    var es = null, last = 0;
    // The stream sends the current version on connect, so reconnecting is also
    // the check after the browser froze or killed the stream in the background.
    function connect() {
      if (es) es.close();
      es = new EventSource(rt.origin + '/_pa/live/' + encodeURIComponent(rt.page) +
        '?t=' + encodeURIComponent(rt.token));
      es.addEventListener('version', function (e) {
        var n = parseInt(e.data, 10);
        if (!n || n === rt.version || n === last) return;
        last = n;
        showBar(n);
        rt.notifyUpdate(n);
      });
    }
    connect();

    var timer = 0;
    function recheck() {
      clearTimeout(timer);
      timer = setTimeout(connect, 300);
    }
    document.addEventListener('visibilitychange', function () {
      if (document.visibilityState === 'visible') recheck();
    });
    window.addEventListener('pageshow', function (e) {
      if (e.persisted) recheck();
    });
    window.addEventListener('online', recheck);
  });

  // The bar's Reload reloads only this frame: tell the app shell which version
  // is now shown, so its version label follows.
  rt.features.push(function () {
    if (printing || !rt.current || !rt.version || window.parent === window) return;
    window.parent.postMessage({ type: 'pa:version', version: rt.version }, rt.origin);
  });

  // Pull down to reload (D53): a home screen app has no browser reload. Only this document
  // sees the finger, so it reports the pull and the app shell draws it and reloads.
  // Left alone: anything that scrolls up first, text areas, sliders, long presses, and pages that
  // use the gesture themselves (preventDefault, touch-action, overscroll-behavior).
  rt.features.push(function () {
    if (printing || window.parent === window) return;
    var x0 = 0, y0 = 0, t0 = 0, y = 0, state = 0; // 0 = no pull, 1 = finger down, 2 = pulling
    function send(end) { window.parent.postMessage({ type: 'pa:pull', y: y, end: end }, rt.origin); }
    function cancel() {
      if (state === 2) { y = 0; send(true); }
      state = 0;
    }
    function free(e) {
      if (e.touches.length !== 1 || (window.visualViewport && window.visualViewport.scale > 1.01)) return false;
      if (window.scrollY > 0) return false;
      return e.composedPath().every(function (n) {
        if (n.nodeType !== 1) return true;
        if (n.nodeName === 'TEXTAREA' || n.type === 'range' || n.isContentEditable || n.scrollTop > 0) return false;
        var s = getComputedStyle(n), over = s.overscrollBehaviorY;
        return /(^|\s)(auto|manipulation|pan-y|pan-up)(\s|$)/.test(s.touchAction || 'auto') && (!over || over === 'auto');
      });
    }
    var opt = { passive: true };
    window.addEventListener('touchstart', function (e) {
      cancel();
      if (e.defaultPrevented || !free(e)) return;
      x0 = e.touches[0].screenX; y0 = e.touches[0].screenY; t0 = Date.now(); state = 1;
    }, opt);
    // Moves and the end in capture, so a page that stops these events cannot leave the pull
    // hanging or at an old distance. preventDefault (the gesture is the page's) is only known
    // after the page's own handlers ran.
    var capture = { passive: true, capture: true };
    window.addEventListener('touchmove', function (e) {
      if (!state) return;
      if (e.touches.length !== 1 || window.scrollY > 0) { cancel(); return; }
      setTimeout(function () { if (e.defaultPrevented) cancel(); }, 0);
      var dx = Math.abs(e.touches[0].screenX - x0), dy = e.touches[0].screenY - y0;
      if (state === 1) {
        if (Math.max(dx, Math.abs(dy)) < 10) return;
        if (dy <= dx || Date.now() - t0 > 400) { state = 0; return; } // sideways, up, or a long press
        state = 2;
      }
      if (dx > Math.max(dy, 10)) { cancel(); return; } // turned into a sideways swipe
      y = Math.max(dy, 1);
      send(false);
    }, capture);
    window.addEventListener('touchend', function (e) {
      if (state !== 2) { state = 0; return; }
      setTimeout(function () {
        if (state !== 2) return;
        if (e.defaultPrevented) { cancel(); return; }
        send(true);
        state = 0;
      }, 0);
    }, capture);
    window.addEventListener('touchcancel', cancel, capture);
  });

  // --- Comments (M5): text anchors shared by review mode and the viewer UI ---
  var SKIP = { SCRIPT: 1, STYLE: 1, NOSCRIPT: 1, TEXTAREA: 1, TEMPLATE: 1 };

  // textModel: the page's visible text as one string plus the text nodes it came from.
  function textModel() {
    var nodes = [], full = '';
    var w = document.createTreeWalker(document.body || document.documentElement, NodeFilter.SHOW_TEXT, {
      acceptNode: function (n) {
        var p = n.parentNode;
        if (!p || SKIP[p.nodeName] || (p.closest && p.closest('[data-pa-host]'))) return NodeFilter.FILTER_REJECT;
        return NodeFilter.FILTER_ACCEPT;
      }
    });
    var n;
    while ((n = w.nextNode())) { nodes.push({ node: n, start: full.length }); full += n.nodeValue; }
    return { nodes: nodes, full: full };
  }

  // posOf: offset in the text model of a range boundary (-1 = not in page text).
  function posOf(m, c, o) {
    var i, e;
    if (c.nodeType === 3) {
      for (i = 0; i < m.nodes.length; i++) if (m.nodes[i].node === c) return m.nodes[i].start + o;
      return -1;
    }
    var ref = c.childNodes[o];
    for (i = 0; i < m.nodes.length; i++) {
      e = m.nodes[i];
      if (ref ? (ref === e.node || ref.contains(e.node) || (ref.compareDocumentPosition(e.node) & 4))
              : (!c.contains(e.node) && (c.compareDocumentPosition(e.node) & 4))) return e.start;
    }
    return m.full.length;
  }

  function rangeFor(m, start, end) {
    var r = document.createRange(), i, e, len, a = false, b = false;
    for (i = 0; i < m.nodes.length; i++) {
      e = m.nodes[i]; len = e.node.nodeValue.length;
      if (!a && start >= e.start && start < e.start + len) { r.setStart(e.node, start - e.start); a = true; }
      if (!b && end > e.start && end <= e.start + len) { r.setEnd(e.node, end - e.start); b = true; }
    }
    return a && b ? r : null;
  }

  function pagePath() {
    var p = location.pathname.replace(/^\/embed\/(~[^\/]+\/)?[^\/]+\//, '');
    try { p = decodeURIComponent(p); } catch (x) { /* keep raw */ }
    return (p === '' || p.slice(-1) === '/') ? p + 'index.html' : p;
  }

  // anchorFromSelection: the current selection as an anchor, or null.
  function anchorFromSelection() {
    var sel = window.getSelection();
    if (!sel || sel.isCollapsed || !sel.rangeCount) return null;
    var r = sel.getRangeAt(0), m = textModel();
    var s = posOf(m, r.startContainer, r.startOffset), e = posOf(m, r.endContainer, r.endOffset);
    if (s < 0 || e <= s) return null;
    var exact = m.full.slice(s, e);
    s += exact.length - exact.replace(/^\s+/, '').length;
    exact = exact.trim();
    if (!exact || exact.length > 2000) return null;
    e = s + exact.length;
    return {
      path: pagePath(),
      quote: { exact: exact, prefix: m.full.slice(Math.max(0, s - 32), s), suffix: m.full.slice(e, e + 32) },
      position: { start: s, end: e }
    };
  }

  function tail(a, b) { var n = 0; while (n < a.length && n < b.length && a[a.length - 1 - n] === b[b.length - 1 - n]) n++; return n; }
  function head(a, b) { var n = 0; while (n < a.length && n < b.length && a[n] === b[n]) n++; return n; }

  // findAnchor: text-quote search; prefix and suffix pick between several hits, the
  // old position breaks ties. Returns [start, end] or null (orphaned).
  function findAnchor(m, a) {
    var q = a.quote, full = m.full, hits = [], i = -1;
    if (!q || !q.exact) return null;
    while ((i = full.indexOf(q.exact, i + 1)) !== -1) hits.push(i);
    if (!hits.length) return null;
    var best = hits[0], bestScore = -Infinity;
    hits.forEach(function (p) {
      var sc = tail(full.slice(Math.max(0, p - (q.prefix || '').length), p), q.prefix || '') +
        head(full.substr(p + q.exact.length, (q.suffix || '').length), q.suffix || '');
      if (a.position) sc -= Math.min(0.9, Math.abs(p - a.position.start) / (full.length + 1));
      if (sc > bestScore) { bestScore = sc; best = p; }
    });
    return [best, best + q.exact.length];
  }

  // highlight: paints ranges with the CSS Custom Highlight API (no DOM changes).
  function highlight(ranges) {
    if (!window.CSS || !CSS.highlights || typeof Highlight === 'undefined') return;
    if (!document.getElementById('pa-hl-style')) {
      var st = document.createElement('style');
      st.id = 'pa-hl-style';
      st.textContent = '::highlight(pa-comment){background:rgba(250,204,21,.55);color:inherit}';
      (document.head || document.documentElement).appendChild(st);
    }
    var h = new Highlight();
    ranges.forEach(function (r) { h.add(r); });
    CSS.highlights.set('pa-comment', h);
  }

  // selectionButton: a small "Comment" button (shadow DOM) next to the selected
  // text; pick(anchor) runs when it is clicked.
  // With onTouch given and a touch screen (coarse pointer), no button is drawn (it would sit
  // under the native selection menu): onTouch(anchor or null) reports the selection instead.
  function selectionButton(pick, onTouch) {
    if (onTouch && window.matchMedia && window.matchMedia('(pointer: coarse)').matches) {
      var t = null;
      document.addEventListener('selectionchange', function () {
        clearTimeout(t);
        t = setTimeout(function () { onTouch(anchorFromSelection()); }, 150);
      });
      return;
    }
    var host = document.createElement('div');
    host.setAttribute('data-pa-host', '');
    host.style.cssText = 'all:initial;position:fixed;z-index:2147483646;display:none';
    var root = host.attachShadow({ mode: 'closed' });
    var style = document.createElement('style');
    style.textContent = 'button{font:13px system-ui,sans-serif;cursor:pointer;border:0;border-radius:4px;' +
      'padding:4px 10px;background:#1d4ed8;color:#fff;box-shadow:0 1px 4px #0006}';
    var b = document.createElement('button');
    b.textContent = 'Comment';
    b.addEventListener('mousedown', function (ev) { ev.preventDefault(); }); // keep the selection
    b.addEventListener('click', function () {
      var a = anchorFromSelection();
      host.style.display = 'none';
      if (a) pick(a);
    });
    root.appendChild(style); root.appendChild(b);
    (document.body || document.documentElement).appendChild(host);
    var timer = null;
    document.addEventListener('selectionchange', function () {
      clearTimeout(timer);
      timer = setTimeout(function () {
        var sel = window.getSelection();
        if (!sel || sel.isCollapsed || !sel.rangeCount || !anchorFromSelection()) { host.style.display = 'none'; return; }
        var rect = sel.getRangeAt(0).getBoundingClientRect();
        host.style.top = Math.min(window.innerHeight - 32, Math.max(0, rect.bottom + 4)) + 'px';
        host.style.left = Math.min(window.innerWidth - 90, Math.max(0, rect.left)) + 'px';
        host.style.display = 'block';
      }, 150);
    });
  }

  // Frame mode: inside the app shell frame. It starts with ?_pa=review or with
  // the first valid pa:anchors message from the parent, so it survives a link
  // inside the frame that drops the query. The link relay is always on once
  // enabled; the selection "Comment" button only when select is true.
  rt.features.push(function () {
    if (printing || comparing || window.parent === window) return;
    var on = false, selecting = false;
    function enable(select) {
      if (select && !selecting) {
        selecting = true;
        selectionButton(function (anchor) {
          window.parent.postMessage({ type: 'pa:select', anchor: anchor }, rt.origin);
        }, function (anchor) {
          window.parent.postMessage({ type: 'pa:selection', anchor: anchor }, rt.origin);
        });
      }
      if (on) return;
      on = true;
      // The sandboxed frame has no cookie on its own navigations: ask the parent to load the link.
      document.addEventListener('click', function (e) {
        var a = e.target && e.target.closest && e.target.closest('a[href]');
        if (!a || e.defaultPrevented || e.button || e.ctrlKey || e.metaKey || e.shiftKey ||
            (a.target && a.target !== '_self') || a.pathname.indexOf('/embed/') !== 0) return;
        // Tokenized links too: only a navigation started by the shell carries the owner cookie
        // (the shell accepts only this page's own paths; otherwise the frame follows the link itself).
        // The sandbox gives location.origin the value "null": compare with the configured origin.
        if (a.origin !== rt.origin) return;
        // Same document, only the hash differs: let the browser jump in the page.
        if (a.pathname === location.pathname && a.search === location.search) return;
        e.preventDefault();
        window.parent.postMessage({ type: 'pa:navigate', href: a.pathname + a.search }, rt.origin);
      });
    }
    if (/[?&]_pa=review(&|$)/.test(location.search)) enable(true);
    window.addEventListener('message', function (e) {
      if (e.source !== window.parent || (rt.origin && e.origin !== rt.origin)) return;
      var d = e.data;
      if (!d || d.type !== 'pa:anchors' || !Array.isArray(d.anchors)) return;
      enable(d.select !== false);
      var m = textModel(), result = {}, ranges = [], here = pagePath();
      d.anchors.forEach(function (it) {
        if (!it || !it.anchor) return;
        if (it.anchor.path !== here) { result[it.id] = 'other'; return; }
        var f = findAnchor(m, it.anchor), r = f && rangeFor(m, f[0], f[1]);
        result[it.id] = r ? 'ok' : 'orphan';
        if (r && it.state === 'open') ranges.push(r);
      });
      highlight(ranges);
      window.parent.postMessage({ type: 'pa:matches', matches: result }, rt.origin);
    });
  });

  // Viewer comments (D19, D26): when the page setting is on, a floating button opens
  // a panel (shadow DOM) listing all comments with reply and a form. Off = the
  // endpoint answers 403 and nothing is added to the page.
  rt.features.push(function () {
    if (el.getAttribute('data-pa-comments') !== 'true') return;
    if (printing || comparing || window.parent !== window || !window.fetch) return;
    var path = '/_pa/comments/' + encodeURIComponent(rt.page);
    rt.req(path).then(function (res) {
      return res.ok ? res.json() : null;
    }).then(function (data) {
      if (data) viewerUI(data.comments || []);
    }).catch(function () { /* no comments UI */ });

    function viewerUI(list) {
      var name = '', anchor = null, replyTo = null;
      var host = document.createElement('div');
      host.setAttribute('data-pa-host', '');
      host.style.cssText = 'all:initial;position:fixed;right:16px;bottom:16px;z-index:2147483645';
      var root = host.attachShadow({ mode: 'closed' });
      var style = document.createElement('style');
      style.textContent =
        '*{box-sizing:border-box;font:13px/1.4 system-ui,sans-serif}' +
        '.box{background:#fff;color:#111;border:1px solid #888;border-radius:6px;box-shadow:0 2px 12px #0005;' +
        'width:320px;max-width:calc(100vw - 32px);max-height:70vh;overflow:auto;padding:8px;margin-bottom:8px}' +
        '.c{border-top:1px solid #ddd;padding:6px 0}.r{margin-left:14px}.q{font-style:italic;color:#555;margin:2px 0}' +
        '.b{white-space:pre-wrap}.m{color:#555;font-size:12px}' +
        'input,textarea{width:100%;margin:2px 0}button{cursor:pointer}' +
        '.t{background:#1d4ed8;color:#fff;border:0;border-radius:4px;padding:6px 12px;float:right}.box{clear:both}' +
        '.err{color:#b91c1c}';
      var box = el('div', 'box'), toggle = el('button', 't');
      var listEl = el('div'), form = el('form'), who = el('input'), msg = el('textarea'), note = el('div', 'm'),
        send = el('button'), err = el('div', 'err');
      box.style.display = 'none';
      who.placeholder = 'Your name (max 40)'; who.maxLength = 40; who.required = true;
      msg.placeholder = 'Comment'; msg.rows = 3; msg.maxLength = 10240; msg.required = true;
      send.type = 'submit'; send.textContent = 'Send';
      form.appendChild(note); form.appendChild(who); form.appendChild(msg); form.appendChild(send); form.appendChild(err);
      box.appendChild(listEl); box.appendChild(form);
      root.appendChild(style); root.appendChild(box); root.appendChild(toggle);
      (document.body || document.documentElement).appendChild(host);

      function el(tag, cls) { var e = document.createElement(tag); if (cls) e.className = cls; return e; }
      function text(parent, tag, cls, s) { var e = el(tag, cls); e.textContent = s; parent.appendChild(e); return e; }

      function renderNote() {
        note.textContent = '';
        if (replyTo) note.textContent = 'Replying to ' + replyTo.author_label + ' (click Comments to cancel)';
        else if (anchor) note.textContent = 'On: "' + anchor.quote.exact.slice(0, 80) + '"';
      }

      function render() {
        toggle.textContent = 'Comments (' + list.length + ')';
        listEl.textContent = '';
        list.filter(function (c) { return !c.parent_id; }).forEach(function (c) {
          var d = text(listEl, 'div', 'c', '');
          text(d, 'div', 'm', c.author_label + ' ' + c.created_at.slice(0, 16).replace('T', ' ') + (c.state === 'resolved' ? ' (resolved)' : ''));
          if (c.quote) text(d, 'div', 'q', '"' + c.quote + '"');
          text(d, 'div', 'b', c.body);
          list.filter(function (r) { return r.parent_id === c.id; }).forEach(function (r) {
            var rd = text(d, 'div', 'r', '');
            text(rd, 'div', 'm', r.author_label + ' ' + r.created_at.slice(0, 16).replace('T', ' '));
            text(rd, 'div', 'b', r.body);
          });
          var rb = text(d, 'button', '', 'Reply');
          rb.onclick = function () { replyTo = c; anchor = null; renderNote(); msg.focus(); };
        });
        renderNote();
      }

      function open(show) { box.style.display = show ? 'block' : 'none'; }
      toggle.onclick = function () {
        var show = box.style.display === 'none';
        if (!show && replyTo) { replyTo = null; renderNote(); }
        open(show);
        if (show) refresh();
      };

      function refresh() {
        rt.req(path).then(function (res) { return res.ok ? res.json() : null; }).then(function (data) {
          if (data) { list = data.comments || []; render(); }
        }).catch(function () { /* keep the old list */ });
      }

      form.onsubmit = function (e) {
        e.preventDefault();
        name = who.value;
        var body = { name: name, body: msg.value };
        if (replyTo) body.parent_id = replyTo.id; else if (anchor) body.anchor = anchor;
        err.textContent = '';
        rt.req(path, { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) })
          .then(function (res) {
            return res.json().catch(function () { return {}; }).then(function (d) {
              if (!res.ok) throw new Error((d.error && d.error.message) || 'Could not send');
              msg.value = ''; replyTo = null; anchor = null;
              refresh();
            });
          }).catch(function (x) { err.textContent = x.message; });
      };

      who.value = name;
      render();
      selectionButton(function (a) { anchor = a; replyTo = null; renderNote(); open(true); msg.focus(); });
    }
  });

  rt.features.forEach(function (f) {
    try { f(rt); } catch (e) { /* ignore */ }
  });
})();
