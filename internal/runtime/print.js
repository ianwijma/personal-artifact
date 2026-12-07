/* Personal Artifacts print view: waits for load, fonts, Mermaid, images and a quiet DOM, then prints once. */
(function () {
  'use strict';
  if (window.__paPrinted !== undefined) return;
  window.__paPrinted = false;

  var HARD_CAP = 8000; // print anyway after this long
  var IMG_TIMEOUT = 3000; // per image
  var QUIET = 300; // no DOM changes for this long
  var SETTLE = 500; // fixed pause after the last step

  // A <marquee> prints with its text scrolled out of view: swap each for a static block with the same content.
  function freezeMarquees() {
    Array.prototype.slice.call(document.querySelectorAll('marquee')).forEach(function (m) {
      var d = document.createElement('div');
      Array.prototype.forEach.call(m.attributes, function (a) {
        try { d.setAttribute(a.name, a.value); } catch (e) { /* skip odd attributes */ }
      });
      while (m.firstChild) d.appendChild(m.firstChild);
      m.parentNode.replaceChild(d, m);
    });
  }

  function once() {
    if (window.__paPrinted) return;
    window.__paPrinted = true;
    try { freezeMarquees(); } catch (e) { /* print anyway */ }
    window.print();
  }

  function sleep(ms) {
    return new Promise(function (resolve) { setTimeout(resolve, ms); });
  }

  // Mermaid pages: wait until every diagram is rendered (or give up after 10 s).
  function mermaidDone() {
    return new Promise(function (resolve) {
      var tries = 0;
      (function check() {
        var pending = document.querySelector('.mermaid:not([data-processed])');
        if (!pending || ++tries > 100) return resolve();
        setTimeout(check, 100);
      })();
    });
  }

  // Every <img> loaded and decoded; a broken or slow image only costs its own timeout.
  function imagesDone() {
    var waits = Array.prototype.map.call(document.images, function (img) {
      var done = img.decode ? img.decode().catch(function () {}) : Promise.resolve();
      if (!img.complete && !img.decode) {
        done = new Promise(function (resolve) {
          img.addEventListener('load', resolve);
          img.addEventListener('error', resolve);
        });
      }
      return Promise.race([done, sleep(IMG_TIMEOUT)]);
    });
    return Promise.all(waits);
  }

  // Resolves once the DOM has had no mutations for QUIET ms (scripts filling content, async data).
  function domQuiet() {
    return new Promise(function (resolve) {
      var timer;
      var mo = new MutationObserver(arm);
      function arm() {
        clearTimeout(timer);
        timer = setTimeout(function () { mo.disconnect(); resolve(); }, QUIET);
      }
      mo.observe(document.documentElement, { subtree: true, childList: true, attributes: true, characterData: true });
      arm();
    });
  }

  function frames(n) {
    return new Promise(function (resolve) {
      (function tick() { if (n-- <= 0) return resolve(); requestAnimationFrame(tick); })();
    });
  }

  function settle() {
    var fonts = document.fonts && document.fonts.ready ? document.fonts.ready : Promise.resolve();
    return Promise.all([mermaidDone(), fonts])
      .then(imagesDone)
      .then(domQuiet)
      .then(imagesDone) // images added by scripts while the DOM settled
      .then(function () { return frames(2); })
      .then(function () { return sleep(SETTLE); });
  }

  function ready() {
    setTimeout(once, HARD_CAP);
    settle().then(once, once);
  }

  if (document.readyState === 'complete') ready();
  else window.addEventListener('load', ready);
})();
