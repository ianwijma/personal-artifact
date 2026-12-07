// Page shell: bar/menu, comments panel, share and versions popovers.
// All data goes in via textContent; no innerHTML.
(function () {
  'use strict';
  var body = document.body;
  var frame = document.getElementById('frame');
  if (!frame) return;
  var slug = body.getAttribute('data-slug');
  var shown = parseInt(body.getAttribute('data-version'), 10) || 0;
  var owner = body.getAttribute('data-owner') === 'true';
  var commentsOn = body.getAttribute('data-comments') === 'true';
  var token = body.getAttribute('data-token') || '';
  var embedURL =body.getAttribute('data-embed-url') || '';
  var mode = body.getAttribute('data-mode') === 'full' ? 'full' : 'page';
  var apiPage = '/api/v1/pages/' + encodeURIComponent(slug);
  var viewerBase = '/_pa/comments/' + encodeURIComponent(slug);

  function $(id) { return document.getElementById(id); }
  function el(tag, text, cls) {
    var e = document.createElement(tag);
    if (text) e.textContent = text;
    if (cls) e.className = cls;
    return e;
  }
  function btn(label, fn, cls) {
    var b = el('button', label, cls);
    b.type = 'button';
    b.addEventListener('click', fn);
    return b;
  }

  var toastTimer = null;
  function toast(text, bad) {
    var t = $('toast');
    t.textContent = text;
    t.className = 'toast' + (bad ? ' bad' : '');
    t.hidden = false;
    clearTimeout(toastTimer);
    toastTimer = setTimeout(function () { t.hidden = true; }, bad ? 5000 : 1800);
  }
  function fail(err) { toast((err && err.message) || 'Request failed', true); }

  function request(method, url, data, headers) {
    var opts = { method: method, credentials: 'same-origin', headers: headers || {} };
    if (data !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(data);
    }
    return fetch(url, opts).then(function (res) {
      if (res.status === 204) return {};
      return res.json().catch(function () { return {}; }).then(function (d) {
        if (!res.ok) throw new Error((d.error && d.error.message) || 'Request failed');
        return d;
      });
    });
  }

  function copy(text) {
    var done = function () { toast('Copied'); };
    var fallback = function () { window.prompt('Copy this link', text); };
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(done, fallback);
    } else {
      fallback();
    }
  }

  function shellURL(m, rest) { return '/' + m + '/' + encodeURIComponent(slug) + rest; }

  // ---- menu (full page) ----
  var menu = $('menu');
  var menuBtn = $('menu-btn');
  function setMenu(open) {
    if (!menu) return;
    menu.hidden = !open;
    menuBtn.setAttribute('aria-expanded', open ? 'true' : 'false');
  }
  if (menu) {
    menuBtn.addEventListener('click', function (e) { e.stopPropagation(); closePops(); setMenu(menu.hidden); });
    menu.addEventListener('click', function (e) {
      if (e.target.closest && e.target.closest('.mi')) setMenu(false);
    });
  }

  // ---- popovers ----
  var pops = [$('share-pop'), $('versions-pop')].filter(Boolean);
  function closePops(except) {
    pops.forEach(function (p) { if (p !== except) p.hidden = true; });
  }
  function togglePop(p, fill) {
    var open = p.hidden;
    closePops();
    setMenu(false);
    if (open) { p.hidden = false; fill(p); } else { p.hidden = true; }
  }
  document.addEventListener('click', function (e) {
    var t = e.target;
    if (menu && !menu.hidden && !menu.contains(t) && t !== menuBtn && !menuBtn.contains(t)) setMenu(false);
    pops.forEach(function (p) {
      if (p.hidden || p.contains(t)) return;
      var a = t.closest && t.closest('#act-share, #act-versions');
      if (!a) p.hidden = true;
    });
  });
  // A click inside the frame does not reach this document: it blurs the window instead.
  window.addEventListener('blur', function () {
    if (document.activeElement !== frame) return;
    setMenu(false);
    closePops();
  });
  document.addEventListener('keydown', function (e) {
    if (e.key !== 'Escape') return;
    setMenu(false);
    closePops();
  });

  function popHead(p, title) {
    p.textContent = '';
    var h = el('div', '', 'ph');
    h.appendChild(el('b', title));
    h.appendChild(btn('Close', function () { p.hidden = true; }, 'lnk'));
    p.appendChild(h);
  }

  // ---- share ----
  function fillShare(p) {
    popHead(p, 'Share');
    var holder = el('div', 'Loading...', 'pb');
    p.appendChild(holder);
    request('GET', apiPage).then(function (pg) {
      holder.textContent = '';
      var cur = pg.share_mode || 'private';
      var modes = [['private', 'Private'], ['link', 'Link'], ['password', 'Password'], ['public', 'Public']];
      var radios = {};
      modes.forEach(function (m) {
        var lab = el('label', '', 'row');
        var r = document.createElement('input');
        r.type = 'radio';
        r.name = 'share-mode';
        r.value = m[0];
        r.checked = m[0] === cur;
        r.addEventListener('change', sync);
        radios[m[0]] = r;
        lab.appendChild(r);
        lab.appendChild(el('span', m[1]));
        holder.appendChild(lab);
      });
      var pw = document.createElement('input');
      pw.type = 'password';
      pw.placeholder = 'New password';
      pw.autocomplete = 'new-password';
      var pwWrap = el('div', '', 'fld');
      pwWrap.appendChild(pw);
      holder.appendChild(pwWrap);
      var ex = document.createElement('input');
      ex.type = 'text';
      ex.placeholder = 'Link expiry: 7d or RFC3339, empty = never';
      if (pg.share_expires_at) ex.value = pg.share_expires_at;
      var exWrap = el('div', '', 'fld');
      exWrap.appendChild(ex);
      holder.appendChild(exWrap);
      var vcLab = el('label', '', 'row');
      var vc = document.createElement('input');
      vc.type = 'checkbox';
      vc.checked = !!pg.viewer_comments;
      vcLab.appendChild(vc);
      vcLab.appendChild(el('span', 'Viewers can comment'));
      holder.appendChild(vcLab);
      function sync() {
        var m = selected();
        pwWrap.hidden = m !== 'password';
        exWrap.hidden = m !== 'link';
      }
      function selected() {
        for (var k in radios) if (radios[k].checked) return k;
        return cur;
      }
      sync();
      var acts = el('div', '', 'acts');
      acts.appendChild(btn('Save', function () {
        var m = selected();
        var data = { mode: m, viewer_comments: vc.checked };
        if (m === 'password' && pw.value) data.password = pw.value;
        if (m === 'link') data.expire = ex.value.trim() === '' ? null : ex.value.trim();
        request('PUT', apiPage + '/share', data).then(function () {
          toast('Saved');
          fillShare(p);
        }).catch(fail);
      }, 'pri'));
      acts.appendChild(btn('Copy share link', function () {
        request('GET', apiPage).then(function (g) {
          copy((g.share_mode === 'link' && g.secret_url) ? g.secret_url : g.url);
        }).catch(fail);
      }));
      holder.appendChild(acts);
    }).catch(function (err) { holder.textContent = err.message; });
  }

  // ---- versions ----
  function fillVersions(p) {
    popHead(p, 'Versions');
    var holder = el('div', 'Loading...', 'pb');
    p.appendChild(holder);
    request('GET', apiPage + '/versions').then(function (d) {
      var vs = d.versions || [];
      holder.textContent = '';
      var ul = el('ul', '', 'vl');
      vs.forEach(function (v) {
        var li = el('li', '', 'vr');
        li.appendChild(el('b', 'v' + v.number));
        li.appendChild(el('span', (v.created_at || '').slice(0, 16).replace('T', ' '), 'mut'));
        if (v.current) li.appendChild(el('span', 'current', 'tag'));
        li.appendChild(el('span', '', 'sp'));
        li.appendChild(btn('Open', function () {
          location.href = shellURL(mode, v.current ? '' : '?v=' + v.number);
        }, 'lnk'));
        if (!v.current) {
          li.appendChild(btn('Roll back', function () {
            if (!window.confirm('Roll back to v' + v.number + '?')) return;
            request('POST', apiPage + '/rollback', { to: v.number }).then(function () {
              location.href = shellURL(mode, '');
            }).catch(fail);
          }, 'lnk'));
        }
        ul.appendChild(li);
      });
      holder.appendChild(ul);
      if (vs.length > 1) {
        var cmp = el('div', '', 'cmp');
        var a = document.createElement('select');
        var b = document.createElement('select');
        vs.slice().sort(function (x, y) { return x.number - y.number; }).forEach(function (v) {
          [a, b].forEach(function (s) {
            var o = document.createElement('option');
            o.value = String(v.number);
            o.textContent = 'v' + v.number;
            s.appendChild(o);
          });
        });
        a.selectedIndex = 0;
        b.selectedIndex = b.options.length - 1;
        cmp.appendChild(el('span', 'Compare', 'mut'));
        cmp.appendChild(a);
        cmp.appendChild(el('span', '→', 'mut'));
        cmp.appendChild(b);
        cmp.appendChild(btn('Go', function () {
          if (a.value === b.value) { toast('Pick two different versions', true); return; }
          location.href = '/' + mode + '/' + encodeURIComponent(slug) + '@' + a.value + '~' + b.value;
        }, 'pri'));
        holder.appendChild(cmp);
      }
    }).catch(function (err) { holder.textContent = err.message; });
  }

  // ---- trash ----
  function trash() {
    if (!window.confirm('Move this page to the trash?')) return;
    request('DELETE', apiPage).then(function () { location.href = '/'; }).catch(fail);
  }

  // ---- comments ----
  var panel = $('comments-panel');
  var cBody = $('comments-body');
  var comments = [];
  var matches = {};
  var pending = null;
  var replyTo = null;
  var poll = null;
  var listEl, formEl, textEl, targetEl, replyEl, nameEl;

  function nameGet() { try { return localStorage.getItem('pa-name') || ''; } catch (e) { return ''; } }
  function nameSet(v) { try { localStorage.setItem('pa-name', v); } catch (e) { /* ignore */ } }

  function cReq(method, url, data) {
    if (owner) return request(method, url, data);
    return request(method, url, data, { Authorization: 'PA-Page ' + token });
  }
  function listURL() { return owner ? apiPage + '/comments' : viewerBase; }

  function sendAnchors() {
    var anchors = commentsOn ? comments.filter(function (c) { return !c.parent_id && c.anchor; })
      .map(function (c) { return { id: c.id, state: c.state, anchor: c.anchor }; }) : [];
    try {
      frame.contentWindow.postMessage({ type: 'pa:anchors', anchors: anchors, select: commentsOn }, '*');
    } catch (e) { /* frame gone */ }
  }

  function loadComments() {
    if (!commentsOn) return Promise.resolve();
    return cReq('GET', listURL()).then(function (d) {
      comments = d.comments || [];
      renderComments();
      sendAnchors();
    }).catch(fail);
  }

  function act(fn) {
    return function () {
      Promise.resolve(fn()).then(loadComments).catch(fail);
    };
  }

  function commentItem(c, replies) {
    var li = el('li', '', 'c ' + c.state);
    var head = el('div', '', 'chead');
    head.appendChild(el('strong', c.author_label));
    head.appendChild(el('span', ' v' + c.version + ' ' + (c.created_at || '').slice(0, 16).replace('T', ' '), 'mut'));
    if (c.state === 'resolved') head.appendChild(el('span', 'resolved', 'tag'));
    if (c.anchor && matches[c.id] === 'orphan') head.appendChild(el('span', 'orphaned', 'tag orphan'));
    li.appendChild(head);
    if (c.quote) li.appendChild(el('blockquote', c.quote));
    li.appendChild(el('p', c.body, 'cbody'));
    var acts = el('div', '', 'acts');
    if (!c.parent_id) {
      acts.appendChild(btn('Reply', function () { setReply(c); }, 'lnk'));
      if (owner) {
        acts.appendChild(btn(c.state === 'open' ? 'Resolve' : 'Reopen', act(function () {
          return request('PATCH', '/api/v1/comments/' + c.id, { state: c.state === 'open' ? 'resolved' : 'open' });
        }), 'lnk'));
      }
    }
    if (owner) {
      acts.appendChild(btn('Delete', act(function () {
        if (!window.confirm('Delete this comment' + (c.parent_id ? '?' : ' and its replies?'))) return null;
        return request('DELETE', '/api/v1/comments/' + c.id);
      }), 'lnk'));
    }
    li.appendChild(acts);
    if (replies && replies.length) {
      var ul = el('ul', '', 'replies');
      replies.forEach(function (r) { ul.appendChild(commentItem(r, null)); });
      li.appendChild(ul);
    }
    return li;
  }

  function renderComments() {
    if (!listEl) return;
    listEl.textContent = '';
    var roots = comments.filter(function (c) { return !c.parent_id; });
    roots.forEach(function (c) {
      listEl.appendChild(commentItem(c, comments.filter(function (r) { return r.parent_id === c.id; })));
    });
    if (!roots.length) listEl.appendChild(el('li', 'No comments yet.', 'empty'));
  }

  function setReply(c) {
    replyTo = c;
    replyEl.textContent = '';
    replyEl.hidden = !c;
    if (c) {
      replyEl.appendChild(el('span', 'Replying to ' + c.author_label + ' '));
      replyEl.appendChild(btn('Cancel', function () { setReply(null); }, 'lnk'));
      textEl.focus();
    }
    updateTarget();
  }
  function updateTarget() {
    var show = pending && !replyTo;
    targetEl.hidden = !show;
    targetEl.textContent = '';
    if (show) {
      targetEl.appendChild(el('span', 'On: "' + pending.quote.exact.slice(0, 120) + '" '));
      targetEl.appendChild(btn('Clear', function () { pending = null; updateTarget(); }, 'lnk'));
    }
  }

  function buildPanel() {
    cBody.textContent = '';
    listEl = el('ul', '', 'clist');
    cBody.appendChild(listEl);
    formEl = el('form', '', 'cform');
    replyEl = el('div', '', 'note');
    replyEl.hidden = true;
    targetEl = el('div', '', 'note');
    targetEl.hidden = true;
    formEl.appendChild(replyEl);
    formEl.appendChild(targetEl);
    if (!owner) {
      nameEl = document.createElement('input');
      nameEl.type = 'text';
      nameEl.maxLength = 40;
      nameEl.placeholder = 'Your name';
      nameEl.value = nameGet();
      formEl.appendChild(nameEl);
    }
    textEl = document.createElement('textarea');
    textEl.rows = 3;
    textEl.placeholder = 'Add a comment';
    formEl.appendChild(textEl);
    var send = el('button', 'Send', 'pri');
    send.type = 'submit';
    formEl.appendChild(send);
    formEl.addEventListener('submit', function (e) {
      e.preventDefault();
      var data = { body: textEl.value };
      if (!owner) {
        data.name = nameEl.value.trim();
        if (!data.name) { toast('Enter your name', true); return; }
        nameSet(data.name);
      }
      if (replyTo) data.parent_id = replyTo.id;
      else {
        if (owner) data.version = shown;
        if (pending) data.anchor = pending;
      }
      cReq('POST', listURL(), data).then(function () {
        textEl.value = '';
        pending = null;
        setReply(null);
        return loadComments();
      }).catch(fail);
    });
    cBody.appendChild(formEl);
  }

  function openPanel(open) {
    if (!panel) return;
    if (open === undefined) open = panel.hidden;
    panel.hidden = !open;
    body.classList.toggle('with-panel', open);
    clearInterval(poll);
    if (open) {
      closePops();
      if (!formEl) buildPanel();
      loadComments();
      poll = setInterval(loadComments, 10000);
    }
  }

  function validAnchor(a) {
    return a && typeof a.path === 'string' && a.quote && typeof a.quote.exact === 'string' &&
      a.quote.exact.length > 0 && a.quote.exact.length <= 2000 &&
      typeof a.quote.prefix === 'string' && typeof a.quote.suffix === 'string';
  }

  // ---- frame protocol ----
  window.addEventListener('message', function (e) {
    if (e.source !== frame.contentWindow || !e.data) return;
    var d = e.data;
    if (d.type === 'pa:navigate') {
      var u;
      try { u = new URL(String(d.href), location.origin); } catch (err) { return; }
      // Allowed: /embed/<id>... or /embed/~<any token>/<id>... (the frame may pick up a new token
      // after a redirect; the server verifies it).
      var p = u.pathname;
      var pres = ['/embed/' + encodeURIComponent(slug)];
      var tm = /^\/embed\/~[A-Za-z0-9_.-]+/.exec(p);
      if (tm) pres.push(tm[0] + '/' + encodeURIComponent(slug));
      var rest = null;
      for (var i = 0; i < pres.length && rest === null; i++) {
        if (p.indexOf(pres[i]) === 0) rest = p.slice(pres[i].length);
      }
      if (u.origin !== location.origin || rest === null || !/^(@\d+(~\d+)?)?\//.test(rest)) return;
      frame.src = u.pathname + u.search;
    } else if (d.type === 'pa:select' && commentsOn && validAnchor(d.anchor)) {
      openPanel(true);
      pending = d.anchor;
      setReply(null);
      textEl.focus();
    } else if (d.type === 'pa:matches' && d.matches && typeof d.matches === 'object') {
      matches = d.matches;
      renderComments();
    }
  });
  frame.addEventListener('load', sendAnchors);

  // ---- wiring ----
  function on(id, fn) {
    var n = $(id);
    if (n) n.addEventListener('click', fn);
  }
  on('act-comments', function () { setMenu(false); openPanel(); });
  on('comments-close', function () { openPanel(false); });
  on('act-embed', function () { copy(embedURL); });
  on('act-share', function () { togglePop($('share-pop'), fillShare); });
  on('act-versions', function () { togglePop($('versions-pop'), fillVersions); });
  on('act-trash', function () { setMenu(false); trash(); });

  if (commentsOn && body.getAttribute('data-open-comments') === 'true') openPanel(true);
  else loadComments();
})();
