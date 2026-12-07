// Review view: the page in an iframe plus a comment panel. The page runtime
// (review mode) posts the selected text to us; we send back the anchors and it
// reports which ones it could place. All comment text goes in via textContent.
(function () {
  'use strict';
  var root = document.getElementById('review');
  if (!root) return;
  var slug = root.getAttribute('data-slug');
  var shown = parseInt(root.getAttribute('data-version'), 10);
  var frame = document.getElementById('frame');
  var listEl = document.getElementById('list');
  var form = document.getElementById('new-form');
  var bodyEl = document.getElementById('new-body');
  var targetEl = document.getElementById('target');
  var clearBtn = document.getElementById('clear-target');
  var replyEl = document.getElementById('reply-to');
  var base = '/api/v1/pages/' + encodeURIComponent(slug) + '/comments';

  var comments = [];
  var matches = {}; // comment id -> 'ok' | 'orphan' | 'other' (from the runtime)
  var pending = null; // anchor of the selection
  var replyTo = null; // root comment being answered

  function msg(text, ok) {
    var m = document.getElementById('msg');
    m.textContent = text;
    m.className = ok ? 'ok' : 'err';
  }

  function api(method, url, body) {
    var opts = { method: method, credentials: 'same-origin', headers: {} };
    if (body !== undefined) {
      opts.headers['Content-Type'] = 'application/json';
      opts.body = JSON.stringify(body);
    }
    return fetch(url, opts).then(function (res) {
      if (res.status === 204) return {};
      return res.json().catch(function () { return {}; }).then(function (data) {
        if (!res.ok) throw new Error((data.error && data.error.message) || 'Request failed');
        return data;
      });
    });
  }

  function el(tag, text, cls) {
    var e = document.createElement(tag);
    if (text) e.textContent = text;
    if (cls) e.className = cls;
    return e;
  }

  function button(label, fn) {
    var b = el('button', label);
    b.type = 'button';
    b.onclick = function () {
      Promise.resolve(fn()).then(load).catch(function (err) { msg(err.message, false); });
    };
    return b;
  }

  function item(c, replies) {
    var li = el('li', '', 'c ' + c.state);
    var head = el('div', '', 'head');
    head.appendChild(el('strong', c.author_label));
    head.appendChild(el('span', ' (' + c.author_kind + ') v' + c.version + ' ' + c.created_at.slice(0, 16).replace('T', ' ')));
    if (c.state === 'resolved') head.appendChild(el('span', ' resolved', 'tag'));
    if (c.anchor && matches[c.id] === 'orphan') head.appendChild(el('span', ' orphaned', 'tag orphan'));
    li.appendChild(head);
    if (c.quote) li.appendChild(el('blockquote', c.quote));
    li.appendChild(el('p', c.body, 'body'));
    var acts = el('div', '', 'acts');
    if (!c.parent_id) {
      acts.appendChild(button('Reply', function () { setReply(c); }));
      acts.appendChild(button(c.state === 'open' ? 'Resolve' : 'Reopen', function () {
        return api('PATCH', '/api/v1/comments/' + c.id, { state: c.state === 'open' ? 'resolved' : 'open' });
      }));
    }
    var del = button('Delete', function () {
      if (!window.confirm('Delete this comment' + (c.parent_id ? '?' : ' and its replies?'))) return null;
      return api('DELETE', '/api/v1/comments/' + c.id);
    });
    acts.appendChild(del);
    li.appendChild(acts);
    if (replies && replies.length) {
      var ul = el('ul', '', 'replies');
      replies.forEach(function (r) { ul.appendChild(item(r, null)); });
      li.appendChild(ul);
    }
    return li;
  }

  function render() {
    listEl.textContent = '';
    var roots = comments.filter(function (c) { return !c.parent_id; });
    roots.forEach(function (c) {
      var replies = comments.filter(function (r) { return r.parent_id === c.id; });
      listEl.appendChild(item(c, replies));
    });
    if (!roots.length) listEl.appendChild(el('li', 'No comments yet.'));
  }

  function setReply(c) {
    replyTo = c;
    replyEl.textContent = '';
    replyEl.hidden = !c;
    if (c) {
      replyEl.appendChild(el('span', 'Replying to ' + c.author_label + ' '));
      var x = el('button', 'Cancel');
      x.type = 'button';
      x.onclick = function () { setReply(null); };
      replyEl.appendChild(x);
      bodyEl.focus();
    }
    updateTarget();
  }

  function updateTarget() {
    var show = pending && !replyTo;
    targetEl.hidden = !show;
    clearBtn.hidden = !show;
    targetEl.textContent = show ? 'On: "' + pending.quote.exact + '"' : '';
  }

  clearBtn.onclick = function () { pending = null; updateTarget(); };

  function sendAnchors() {
    var anchors = comments.filter(function (c) { return !c.parent_id && c.anchor; })
      .map(function (c) { return { id: c.id, state: c.state, anchor: c.anchor }; });
    try { frame.contentWindow.postMessage({ type: 'pa:anchors', anchors: anchors }, '*'); } catch (e) { /* frame gone */ }
  }

  function load() {
    return api('GET', base).then(function (data) {
      comments = data.comments || [];
      render();
      sendAnchors();
    }).catch(function (err) { msg(err.message, false); });
  }

  function validAnchor(a) {
    return a && typeof a.path === 'string' && a.quote && typeof a.quote.exact === 'string' &&
      a.quote.exact.length > 0 && a.quote.exact.length <= 2000 &&
      typeof a.quote.prefix === 'string' && typeof a.quote.suffix === 'string';
  }

  // Only the runtime inside our own iframe may talk to us.
  window.addEventListener('message', function (e) {
    if (e.source !== frame.contentWindow || !e.data) return;
    if (e.data.type === 'pa:navigate') {
      var u;
      try { u = new URL(String(e.data.href), location.origin); } catch (err) { return; }
      var pre = '/page/' + encodeURIComponent(slug);
      var p = u.pathname;
      var under = p.indexOf(pre + '/') === 0 || (p.indexOf(pre + '@') === 0 && /^@\d+\//.test(p.slice(pre.length)));
      if (u.origin !== location.origin || !under) return;
      u.searchParams.set('_pa', 'review');
      u.hash = '';
      frame.src = u.pathname + u.search;
    } else if (e.data.type === 'pa:select' && validAnchor(e.data.anchor)) {
      pending = e.data.anchor;
      setReply(null);
      bodyEl.focus();
    } else if (e.data.type === 'pa:matches' && e.data.matches && typeof e.data.matches === 'object') {
      matches = e.data.matches;
      render();
    }
  });

  frame.addEventListener('load', sendAnchors);

  form.addEventListener('submit', function (e) {
    e.preventDefault();
    var body = { body: bodyEl.value, version: shown };
    if (replyTo) { body.parent_id = replyTo.id; delete body.version; }
    else if (pending) body.anchor = pending;
    api('POST', base, body).then(function () {
      bodyEl.value = '';
      pending = null;
      setReply(null);
      msg('', true);
      return load();
    }).catch(function (err) { msg(err.message, false); });
  });

  load();
  setInterval(load, 10000);
})();
