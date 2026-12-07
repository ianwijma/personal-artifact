/* Personal Artifacts compare view: fixed top bar (shadow DOM) over the marked page. */
(function () {
  'use strict';
  var el = document.currentScript;
  if (!el) return;
  var a = el.getAttribute('data-pa-a'), b = el.getAttribute('data-pa-b');
  var added = el.getAttribute('data-pa-added') || '0', removed = el.getAttribute('data-pa-removed') || '0';
  var note = el.getAttribute('data-pa-note') || '';
  var files = [];
  try { files = JSON.parse(el.getAttribute('data-pa-files') || '[]'); } catch (e) { /* no list */ }
  var base = location.pathname.replace(/^(\/page\/[^\/]+)\/.*$/, '$1/');

  function start() {
    var host = document.createElement('div');
    host.setAttribute('data-pa-host', '');
    var root = host.attachShadow({ mode: 'closed' });
    var style = document.createElement('style');
    style.textContent =
      ':host{all:initial;position:fixed;top:0;left:0;right:0;z-index:2147483646}' +
      '*{font:13px/1.4 system-ui,sans-serif;box-sizing:border-box}' +
      '.bar{display:flex;flex-wrap:wrap;gap:10px;align-items:center;padding:6px 12px;background:#111827;color:#fff}' +
      '.add{color:#86efac}.del{color:#fca5a5}.note{color:#fde68a}' +
      'button{cursor:pointer;border:1px solid #fff;border-radius:4px;background:transparent;color:#fff;padding:2px 8px}' +
      '.files{display:none;position:absolute;top:100%;left:0;right:0;max-height:50vh;overflow:auto;' +
      'background:#fff;color:#111;padding:8px 12px;border-bottom:1px solid #888}' +
      '.files a{color:#1d4ed8}.files div{padding:1px 0}';
    var bar = document.createElement('div');
    bar.className = 'bar';
    function span(cls, t) { var s = document.createElement('span'); if (cls) s.className = cls; s.textContent = t; bar.appendChild(s); return s; }
    span('', 'Compare v' + a + ' to v' + b);
    span('add', '+' + added + ' words');
    span('del', '-' + removed + ' words');
    if (note) span('note', note);

    var marks = document.querySelectorAll('ins.pa-add, del.pa-del');
    var at = -1;
    function go(d) {
      if (!marks.length) return;
      at = (at + d + marks.length) % marks.length;
      marks[at].scrollIntoView({ block: 'center' });
    }
    var prev = document.createElement('button'), next = document.createElement('button');
    prev.textContent = 'Previous change'; next.textContent = 'Next change';
    prev.onclick = function () { go(-1); };
    next.onclick = function () { go(1); };
    bar.appendChild(prev); bar.appendChild(next);

    var list = document.createElement('div');
    list.className = 'files';
    files.forEach(function (f) {
      var row = document.createElement('div');
      var label = f.status + (f.status === 'changed' && (f.added_words || f.removed_words)
        ? ' (+' + f.added_words + ' -' + f.removed_words + ')' : '') +
        (f.layout_changed ? ' (layout changed)' : '') + (f.too_large ? ' (too large to compare)' : '') + ': ';
      row.appendChild(document.createTextNode(label));
      if (f.status !== 'removed' && /\.html?$/i.test(f.path)) {
        var link = document.createElement('a');
        link.href = base + f.path.split('/').map(encodeURIComponent).join('/');
        link.textContent = f.path;
        row.appendChild(link);
      } else {
        row.appendChild(document.createTextNode(f.path));
      }
      list.appendChild(row);
    });
    var tog = document.createElement('button');
    tog.textContent = 'Files (' + files.length + ')';
    tog.onclick = function () { list.style.display = list.style.display === 'block' ? 'none' : 'block'; };
    bar.appendChild(tog);

    root.appendChild(style); root.appendChild(bar); root.appendChild(list);
    (document.body || document.documentElement).appendChild(host);
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', start);
  else start();
})();
