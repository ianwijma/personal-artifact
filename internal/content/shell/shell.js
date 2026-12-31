// Page shell: bar/menu, comments panel, share and versions popovers.
// All data goes in via textContent; no innerHTML.
(function () {
  'use strict';
  var body = document.body;
  var frame = document.getElementById('frame');
  if (!frame) return;
  var slug = body.getAttribute('data-slug');
  var shown = parseInt(body.getAttribute('data-version'), 10) || 0;
  var onCurrent = body.getAttribute('data-current') === 'true'; // not a pinned or compare view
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

  // Phones: keep --vvh/--vvt on the visual viewport so the sheets sit above the on-screen keyboard.
  var phone = window.matchMedia('(max-width: 700px)');
  var vv = window.visualViewport;
  function syncViewport() {
    var root = document.documentElement;
    root.style.setProperty('--vvh', vv.height + 'px');
    root.style.setProperty('--vvt', vv.offsetTop + 'px');
    root.classList.toggle('kb', vv.height < window.innerHeight - 100);
  }
  if (vv) {
    vv.addEventListener('resize', syncViewport);
    vv.addEventListener('scroll', syncViewport);
    syncViewport();
  }

  function shellURL(m, rest) { return '/' + m + '/' + encodeURIComponent(slug) + rest; }

  // ---- menu (full page) ----
  var menu = $('menu');
  var menuBtn = $('menu-btn');
  function setMenu(open) {
    if (!menu) return;
    var was = !menu.hidden;
    menu.hidden = !open;
    menuBtn.setAttribute('aria-expanded', open ? 'true' : 'false');
    if (open && !was) {
      var first = menu.querySelector('.mi');
      if (first) first.focus();
    } else if (!open && was && menu.contains(document.activeElement)) {
      menuBtn.focus(); // focus goes back to the button that opened the menu
    }
  }
  if (menu) {
    menuBtn.addEventListener('click', function (e) { e.stopPropagation(); closePops(); setMenu(menu.hidden); });
    menu.addEventListener('click', function (e) {
      if (e.target.closest && e.target.closest('.mi')) setMenu(false);
    });
    menu.addEventListener('keydown', function (e) {
      if (e.key !== 'ArrowDown' && e.key !== 'ArrowUp') return;
      var items = Array.prototype.slice.call(menu.querySelectorAll('.mi'));
      var i = items.indexOf(document.activeElement);
      i = e.key === 'ArrowDown' ? (i + 1) % items.length : (i - 1 + items.length) % items.length;
      items[i].focus();
      e.preventDefault();
    });
  }

  // ---- popovers ----
  var pops = [$('share-pop'), $('versions-pop'), $('files-pop')].filter(Boolean);
  var popOpener = {}; // pop id -> element that opened it (gets the focus back on close)
  var popTrigger = { 'share-pop': 'act-share', 'versions-pop': 'act-versions', 'files-pop': 'act-files' };
  function setPop(p, open) {
    var was = !p.hidden;
    p.hidden = !open;
    [popTrigger[p.id], p.id === 'versions-pop' ? 'act-ver' : null].forEach(function (id) {
      var b = id && $(id);
      if (b) b.setAttribute('aria-expanded', open ? 'true' : 'false');
    });
    if (!open && was) {
      var o = popOpener[p.id];
      delete popOpener[p.id];
      if (p.contains(document.activeElement) || document.activeElement === document.body) {
        if (o && o.isConnected && o.offsetParent !== null) o.focus();
        else if (menuBtn && menuBtn.offsetParent !== null) menuBtn.focus();
      }
    }
  }
  function closePops(except) {
    pops.forEach(function (p) { if (p !== except) setPop(p, false); });
  }
  function togglePop(p, fill) {
    var open = p.hidden;
    var from = document.activeElement;
    if (from && menu && menu.contains(from)) from = menuBtn;
    closePops();
    setMenu(false);
    if (open && phone.matches) openPanel(false); // both are bottom sheets
    if (open) {
      popOpener[p.id] = from;
      setPop(p, true);
      fill(p);
      p.tabIndex = -1;
      var f = p.querySelector('button, input, select') || p;
      f.focus();
    } else setPop(p, false);
  }
  document.addEventListener('click', function (e) {
    var t = e.target;
    if (menu && !menu.hidden && !menu.contains(t) && t !== menuBtn && !menuBtn.contains(t)) setMenu(false);
    pops.forEach(function (p) {
      if (p.hidden || p.contains(t)) return;
      var a = t.closest && t.closest('#act-share, #act-versions, #act-files, #act-ver, [data-do]');
      if (!a) setPop(p, false);
    });
  });
  // A click inside the frame does not reach this document: it blurs the window instead.
  window.addEventListener('blur', function () {
    if (document.activeElement !== frame) return;
    setMenu(false);
    closePops();
  });
  // Escape closes the top-most layer: a sheet, then the menu, then (phones) the comments sheet.
  document.addEventListener('keydown', function (e) {
    if (e.key !== 'Escape') return;
    if (pops.some(function (p) { return !p.hidden; })) { closePops(); return; }
    if (menu && !menu.hidden) { setMenu(false); return; }
    if (phone.matches && panel && !panel.hidden) openPanel(false);
  });

  function popHead(p, title) {
    p.textContent = '';
    var h = el('div', '', 'ph');
    h.appendChild(el('b', title));
    h.appendChild(btn('Close', function () { setPop(p, false); }, 'lnk'));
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
        r.addEventListener('change', function () {
          sync();
          // Save at once, so a picked mode is never lost by closing the sheet.
          // Password needs the field first: it saves with the Save button.
          if (r.checked && m[0] !== 'password') autoSave();
        });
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
      vc.addEventListener('change', function () { if (selected() !== 'password' || pg.share_mode === 'password') autoSave(); });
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
      // Saves run one after another, so the last pick always wins.
      var chain = Promise.resolve(), timer = 0;
      function save(redraw) {
        clearTimeout(timer);
        chain = chain.then(function () {
          var m = selected();
          var data = { mode: m, viewer_comments: vc.checked };
          if (m === 'password' && pw.value) data.password = pw.value;
          if (m === 'link') data.expire = ex.value.trim() === '' ? null : ex.value.trim();
          return request('PUT', apiPage + '/share', data).then(function () {
            pg.share_mode = m;
            toast('Saved');
            if (redraw) fillShare(p);
          }).catch(function (err) {
            fail(err);
            fillShare(p); // show what is really stored
          });
        });
      }
      // Auto-save waits a moment: arrow keys step through every mode, and
      // only the one the user stops on should be saved (no re-render meanwhile).
      function autoSave() {
        clearTimeout(timer);
        timer = setTimeout(function () { if (selected() !== 'password') save(false); }, 600);
      }
      sync();
      var acts = el('div', '', 'acts');
      acts.appendChild(btn('Save', function () { save(true); }, 'pri'));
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

  // ---- files: what the page is made of, and what it stored (D45) ----
  function fmtSize(n) {
    if (n < 1024) return n + ' B';
    if (n < 1048576) return (n / 1024).toFixed(n < 10240 ? 1 : 0) + ' KB';
    return (n / 1048576).toFixed(n < 10485760 ? 1 : 0) + ' MB';
  }
  function plural(n, word) { return n + ' ' + word + (n === 1 ? '' : 's'); }
  function fileLink(text, href, download) {
    var a = el('a', text, 'fn');
    a.href = href;
    a.title = text;
    if (download) a.setAttribute('download', text);
    else { a.target = '_blank'; a.rel = 'noopener'; }
    return a;
  }
  function fillFiles(p) {
    popHead(p, 'Files');
    var holder = el('div', 'Loading...', 'pb');
    p.appendChild(holder);
    var vseg = onCurrent ? 'current' : String(shown);
    Promise.all([
      request('GET', apiPage + '/versions/' + vseg + '/files'),
      request('GET', apiPage + '/files')
    ]).then(function (r) {
      var pub = r[0], st = r[1];
      var pubFiles = pub.files || [], stFiles = st.files || [];
      holder.textContent = '';

      var h1 = el('div', '', 'fh');
      h1.appendChild(el('b', 'Page files'));
      h1.appendChild(el('span', 'v' + pub.version + ' · ' + plural(pubFiles.length, 'file') + ' · ' + fmtSize(pub.size_bytes || 0), 'mut'));
      holder.appendChild(h1);
      var base = '/embed/' + encodeURIComponent(slug) + (onCurrent ? '' : '@' + pub.version) + '/';
      var ul = el('ul', '', 'fl');
      pubFiles.forEach(function (f) {
        var li = el('li', '', 'fr');
        li.appendChild(fileLink(f.path, base + f.path.split('/').map(encodeURIComponent).join('/'), false));
        if (f.path === pub.entry) li.appendChild(el('span', 'entry', 'tag'));
        else if (f.role === 'rendered') li.appendChild(el('span', 'rendered', 'tag'));
        li.appendChild(el('span', fmtSize(f.size), 'mut fs'));
        ul.appendChild(li);
      });
      holder.appendChild(ul);

      var h2 = el('div', '', 'fh');
      h2.appendChild(el('b', 'Stored by the page'));
      h2.appendChild(el('span', plural(stFiles.length, 'file') + ' · ' + fmtSize(st.bytes || 0) + ' of ' + st.max_page_mb + ' MB', 'mut'));
      holder.appendChild(h2);
      if (!stFiles.length) holder.appendChild(el('p', 'Nothing stored yet. A page stores files with pa.files.put().', 'mut'));
      var ul2 = el('ul', '', 'fl');
      stFiles.forEach(function (f) {
        var li = el('li', '', 'fr');
        var url = apiPage + '/files/' + encodeURIComponent(f.name);
        li.appendChild(fileLink(f.name, url, true));
        li.appendChild(el('span', fmtSize(f.size), 'mut fs'));
        li.appendChild(el('span', (f.updated_at || '').slice(0, 16).replace('T', ' '), 'mut'));
        li.appendChild(btn('Delete', function () {
          if (!window.confirm('Delete ' + f.name + '?')) return;
          request('DELETE', url).then(function () { fillFiles(p); }).catch(fail);
        }, 'lnk'));
        if (/^audio\//.test(f.content_type || '')) {
          var au = document.createElement('audio');
          au.controls = true;
          au.preload = 'none';
          au.src = url;
          li.appendChild(au);
        }
        ul2.appendChild(li);
      });
      holder.appendChild(ul2);
      var foot = el('div', '', 'acts');
      foot.appendChild(el('span', 'Max ' + st.max_file_mb + ' MB per file.', 'mut'));
      if (!st.enabled) foot.appendChild(el('span', 'File storage is off for this page.', 'mut'));
      var set = el('a', 'Storage settings', 'lnk');
      set.href = '/details/' + encodeURIComponent(slug) + '#storage';
      foot.appendChild(set);
      holder.appendChild(foot);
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
      var cc = $('com-count');
      if (cc) {
        var n = comments.filter(function (c) { return !c.parent_id; }).length;
        cc.textContent = n > 99 ? '99+' : String(n);
        cc.hidden = !n;
      }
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
    var send = el('button', '', 'pri');
    send.type = 'submit';
    send.setAttribute('aria-label', 'Send');
    var ico = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    ico.setAttribute('class', 'i');
    ico.setAttribute('viewBox', '0 0 24 24');
    ico.setAttribute('aria-hidden', 'true');
    var ip = document.createElementNS('http://www.w3.org/2000/svg', 'path');
    ip.setAttribute('d', 'M21 3L3 10.5l7 3 3 7zM21 3L10 13.5');
    ico.appendChild(ip);
    send.appendChild(ico);
    send.appendChild(el('span', 'Send'));
    formEl.appendChild(send);
    formEl.addEventListener('submit', function (e) {
      e.preventDefault();
      // Phones, collapsed composer: the send icon just opens it.
      if (phone.matches && !formEl.classList.contains('open') && !textEl.value) { textEl.focus(); return; }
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
        if (phone.matches) {
          if (formEl.contains(document.activeElement)) document.activeElement.blur();
          setComposing(false);
        }
        return loadComments();
      }).catch(fail);
    });
    // Phones: the composer is one line until tapped (D35); no effect on desktop.
    formEl.addEventListener('focusin', function () { setComposing(true); });
    formEl.addEventListener('focusout', function () {
      setTimeout(function () {
        if (!formEl.contains(document.activeElement) && !textEl.value && !pending && !replyTo) setComposing(false);
      }, 0);
    });
    cBody.appendChild(formEl);
  }

  function setComposing(on) {
    if (!formEl) return;
    formEl.classList.toggle('open', on);
    panel.classList.toggle('composing', on);
    body.classList.toggle('composing', on);
  }

  function openPanel(open) {
    if (!panel) return;
    if (open === undefined) open = panel.hidden;
    var was = !panel.hidden;
    panel.hidden = !open;
    body.classList.toggle('with-panel', open);
    var cb = $('act-comments');
    if (cb) cb.setAttribute('aria-expanded', open ? 'true' : 'false');
    if (!open) setComposing(false);
    clearInterval(poll);
    if (open) {
      closePops();
      if (!formEl) buildPanel();
      loadComments();
      poll = setInterval(loadComments, 10000);
      if (!was && phone.matches) $('comments-close').focus();
    } else if (was && phone.matches && panel.contains(document.activeElement) && cb && cb.offsetParent !== null) {
      cb.focus();
    }
    showSelBar();
  }

  function validAnchor(a) {
    return a && typeof a.path === 'string' && a.quote && typeof a.quote.exact === 'string' &&
      a.quote.exact.length > 0 && a.quote.exact.length <= 2000 &&
      typeof a.quote.prefix === 'string' && typeof a.quote.suffix === 'string';
  }

  function pickAnchor(a) {
    openPanel(true);
    pending = a;
    setReply(null);
    setComposing(true);
    textEl.focus();
  }

  // ---- "Comment on selection" bar (touch, D36) ----
  // On Android, touching the bar can clear the selection in the frame, so a `pa:selection null` may
  // arrive just before the tap lands. The bar therefore acts on pointerdown with the last valid
  // anchor, keeps focus and selection where they are, and ignores a null while (or just after) it
  // is being pressed.
  var selBar = $('selbar');
  var selAnchor = null;
  var selPressUntil = 0; // nulls are ignored until this time (ms)
  function showSelBar() {
    if (!selBar) return;
    selBar.hidden = !selAnchor;
    if (selAnchor) $('selq').textContent = selAnchor.quote.exact.slice(0, 120);
  }
  if (selBar) {
    var selBtn = $('selbtn');
    var selFired = 0;
    var fireSel = function () {
      var a = selAnchor;
      if (!a) return;
      selFired = Date.now();
      selAnchor = null;
      showSelBar();
      pickAnchor(a);
    };
    selBar.addEventListener('pointerdown', function (e) {
      selPressUntil = Date.now() + 1000;
      e.preventDefault(); // do not take focus or selection from the page
      if (e.target.closest('#selbtn')) fireSel();
    });
    selBar.addEventListener('mousedown', function (e) { e.preventDefault(); });
    // keyboard / assistive activation (no pointerdown); skip the click that follows a pointer press
    selBtn.addEventListener('click', function () { if (Date.now() - selFired > 800) fireSel(); });
  }

  // ---- app bridge (D43): the shell does for the page what its locked frame may not ----
  // The page's runtime sends {type:'pa:call', id, method, args, token}; the answer is
  // {type:'pa:result', id, ok, value|error}. Events go out as {type:'pa:event', event, data}.
  function toFrame(msg) {
    try { frame.contentWindow.postMessage(msg, '*'); } catch (e) { /* frame gone */ }
  }
  function appErr(name, code, message) { return { name: name, code: code, message: message }; }
  // The frame can navigate to another site, so a call is only served with a valid page
  // token of this page: the server checks it.
  function fromPage(tok) {
    var no = appErr('NotAllowedError', 'not_allowed', 'not a call from this page');
    if (typeof tok !== 'string' || !tok) return Promise.reject(no);
    return fetch('/_pa/app/' + encodeURIComponent(slug), { headers: { Authorization: 'PA-Page ' + tok }, credentials: 'omit' })
      .then(function (res) { if (!res.ok) throw no; });
  }
  // Device features have no page setting (D48). The browser asks once for the whole
  // server, so the app asks a visitor once per page; the owner is not asked.
  // Once the frame has moved on its own (a link to another site, back/forward) the app
  // cannot tell what is in it: a public page's token is readable by any site. From then
  // on everybody is asked every time, the owner too, and the answer is not remembered.
  function consent(what) {
    var key = 'pa-ok:' + slug + ':' + what;
    if (!strayed) {
      if (owner) return;
      try { if (localStorage.getItem(key) === '1') return; } catch (e) { /* ask every time */ }
    }
    if (!window.confirm('This page wants to use your ' + what + '. Allow?')) {
      throw appErr('NotAllowedError', 'denied', 'the visitor did not allow the ' + what);
    }
    if (strayed) return;
    try { localStorage.setItem(key, '1'); } catch (e) { /* ask again next time */ }
  }

  // Microphone: the shell records, shows the Recording pill and hands the audio to the page.
  var mic = null;
  var recEl = $('rec');
  function micClean(m) {
    clearInterval(m.tick);
    if (m.stream) m.stream.getTracks().forEach(function (t) { t.stop(); });
    if (mic === m) { mic = null; recEl.hidden = true; }
  }
  // Which document is in the frame: docSeq goes up when the frame moves to another document,
  // so a recording never outlives, or reaches, a page that did not ask for it. The runtime
  // says when its document goes away (pa:unload); a load of an already loaded frame is the
  // fallback. The first load after a move is the new document itself, not a move.
  // appMove: the next move is one the app knows (it loads a path of this page itself, or
  // the page announced its own reload). Any other move sets strayed, for good.
  var docSeq = 0, frameLoaded = false, appMove = false, strayed = false;
  function frameMoved() {
    docSeq++;
    frameLoaded = false;
    if (!appMove) strayed = true;
    appMove = false;
    if (mic) micStop(true);
    pull(0, true); // the document that was being pulled is gone
  }
  function micStart(args) {
    if (mic) throw appErr('InvalidStateError', 'busy', 'a recording is already running');
    if (!navigator.mediaDevices || !navigator.mediaDevices.getUserMedia || !window.MediaRecorder) {
      throw appErr('NotSupportedError', 'not_supported', 'this browser cannot record audio');
    }
    var m = mic = { chunks: [] };
    var max = Math.min(Math.max(parseInt(args && args.maxSeconds, 10) || 600, 1), 3600);
    return navigator.mediaDevices.getUserMedia({ audio: true }).then(function (stream) {
      m.stream = stream;
      if (mic !== m) throw appErr('AbortError', 'cancelled', 'the recording was cancelled');
      var rec = m.rec = new MediaRecorder(stream);
      rec.ondataavailable = function (e) { if (e.data && e.data.size) m.chunks.push(e.data); };
      rec.onstop = function () {
        micClean(m);
        toFrame({ type: 'pa:event', event: 'microphone.end', data: m.cancelled ?
          { error: appErr('AbortError', 'cancelled', 'the recording was cancelled') } :
          { blob: new Blob(m.chunks, { type: rec.mimeType || 'audio/webm' }) } });
      };
      rec.start();
      m.started = Date.now();
      $('rec-time').textContent = '0:00';
      m.tick = setInterval(function () {
        var s = Math.floor((Date.now() - m.started) / 1000);
        $('rec-time').textContent = Math.floor(s / 60) + ':' + ('0' + (s % 60)).slice(-2);
        if (s >= max) micStop();
      }, 250);
      recEl.hidden = false;
      return { mimeType: rec.mimeType };
    }).catch(function (err) {
      micClean(m);
      throw err && err.code ? err : appErr((err && err.name) || 'NotAllowedError', 'denied', (err && err.message) || 'the microphone is not available');
    });
  }
  function micStop(cancel) {
    var m = mic;
    if (!m) throw appErr('InvalidStateError', 'not_recording', 'no recording is running');
    if (cancel) m.cancelled = true;
    if (m.rec && m.rec.state !== 'inactive') m.rec.stop();
    else if (!m.rec) mic = null; // still waiting for the permission prompt
  }
  if (recEl) $('rec-stop').addEventListener('click', function () { if (mic) micStop(); });

  var appMethods = {
    'microphone.start': function (args, tok) {
      var seq = docSeq;
      return fromPage(tok).then(function () {
        if (seq !== docSeq) throw appErr('AbortError', 'cancelled', 'the page that asked is gone');
        if (mic) throw appErr('InvalidStateError', 'busy', 'a recording is already running');
        consent('microphone');
        return micStart(args);
      });
    },
    'microphone.stop': function () { micStop(false); },
    'microphone.cancel': function () { micStop(true); }
  };
  function appCall(d) {
    var id = d.id;
    var fn = Object.prototype.hasOwnProperty.call(appMethods, d.method) ? appMethods[d.method] : null;
    new Promise(function (resolve) {
      if (!fn) throw appErr('NotSupportedError', 'unknown_method', 'unknown app call ' + d.method);
      resolve(fn(d.args || {}, d.token));
    }).then(function (v) {
      toFrame({ type: 'pa:result', id: id, ok: true, value: v });
    }, function (err) {
      toFrame({ type: 'pa:result', id: id, ok: false,
        error: appErr((err && err.name) || 'Error', (err && err.code) || 'failed', (err && err.message) || 'app call failed') });
    });
  }

  // ---- pull down to reload (D53) ----
  // The page's runtime sees the finger and sends {type:'pa:pull', y, end}: y is how far it is
  // pulled in px (0 = cancelled). Not while recording or with the comments panel open: a
  // reload would lose the recording or the draft.
  var PULL = 130; // same distance as the overview (app.js)
  var pullEl = $('pull');
  function pull(y, end) {
    if (typeof y !== 'number' || !(y > 0) || mic || body.classList.contains('with-panel')) { y = 0; end = true; }
    y = Math.min(y, PULL * 1.3);
    var armed = y >= PULL;
    pullEl.classList.toggle('armed', armed);
    pullEl.classList.toggle('on', !end || armed);
    if (end && !armed) y = 0;
    pullEl.style.setProperty('--y', y / 2 + 'px');
    pullEl.style.setProperty('--a', y * 2 + 'deg');
    if (end && armed) pullReload();
  }
  // The page can fake a pull, so it must not be able to keep the app reloading: at most one
  // full reload per 30 s. A pull before that reloads only the frame, which a page can always
  // do by itself.
  function pullReload() {
    var key = 'pa-pull', now = Date.now(), full = false;
    try {
      full = !(Math.abs(now - Number(sessionStorage.getItem(key))) < 30000);
      if (full) sessionStorage.setItem(key, String(now));
    } catch (e) { full = false; }
    if (full) { location.reload(); return; }
    appMove = true;
    frame.src = frame.getAttribute('src');
  }

  // ---- frame protocol ----
  window.addEventListener('message', function (e) {
    if (e.source !== frame.contentWindow || !e.data) return;
    var d = e.data;
    if (d.type === 'pa:call') {
      toFrame({ type: 'pa:ack', id: d.id });
      appCall(d);
    } else if (d.type === 'pa:unload') {
      frameMoved();
    } else if (d.type === 'pa:reload') {
      appMove = true;
    } else if (d.type === 'pa:pull') {
      pull(d.y, d.end === true);
    } else if (d.type === 'pa:navigate') {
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
      appMove = true;
      frame.src = u.pathname + u.search;
    } else if (d.type === 'pa:version') {
      // The frame reloaded onto a newer version (reload bar): the label follows.
      var n = d.version;
      if (!onCurrent || typeof n !== 'number' || n % 1 !== 0 || n <= shown) return;
      shown = n;
      Array.prototype.forEach.call(document.querySelectorAll('.ver'), function (v) {
        var t = v.firstChild;
        if (t && t.nodeType === 3) t.nodeValue = 'v' + n;
      });
    } else if (d.type === 'pa:select' && commentsOn && validAnchor(d.anchor)) {
      pickAnchor(d.anchor);
    } else if (d.type === 'pa:selection' && commentsOn) {
      // Touch: the runtime reports the current selection (or null); the bar below offers to comment on it.
      if (validAnchor(d.anchor)) selAnchor = d.anchor;
      else if (Date.now() > selPressUntil) selAnchor = null;
      showSelBar();
    } else if (d.type === 'pa:matches' && d.matches && typeof d.matches === 'object') {
      matches = d.matches;
      renderComments();
    }
  });
  frame.addEventListener('load', function () {
    selAnchor = null; showSelBar(); sendAnchors();
    if (frameLoaded) frameMoved(); // moved without a pa:unload (a document without the runtime)
    frameLoaded = true;
  });

  // ---- wiring ----
  function on(id, fn) {
    var n = $(id);
    if (n) n.addEventListener('click', fn);
  }
  on('act-comments', function () { setMenu(false); openPanel(); });
  on('comments-close', function () { openPanel(false); });
  on('act-reload', function () { location.reload(); });
  on('act-embed', function () { copy(embedURL); });
  on('act-ver', function () { var v = $('act-versions'); if (v) v.click(); });
  // Overflow menu items run the (hidden on phones) bar action of the same name.
  Array.prototype.forEach.call(document.querySelectorAll('[data-do]'), function (n) {
    n.addEventListener('click', function () { var t = $(n.getAttribute('data-do')); if (t) t.click(); });
  });
  on('act-share', function () { togglePop($('share-pop'), fillShare); });
  on('act-versions', function () { togglePop($('versions-pop'), fillVersions); });
  on('act-files', function () { togglePop($('files-pop'), fillFiles); });
  on('act-trash', function () { setMenu(false); trash(); });

  if (commentsOn && body.getAttribute('data-open-comments') === 'true') openPanel(true);
  else loadComments();
})();
