/* Personal Artifacts print view: waits for load, fonts and Mermaid, then prints once. */
(function () {
  'use strict';
  if (window.__paPrinted !== undefined) return;
  window.__paPrinted = false;

  function once() {
    if (window.__paPrinted) return;
    window.__paPrinted = true;
    window.print();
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

  function ready() {
    var waits = [mermaidDone()];
    if (document.fonts && document.fonts.ready) waits.push(document.fonts.ready);
    Promise.all(waits).then(function () { setTimeout(once, 100); }, once);
  }

  if (document.readyState === 'complete') ready();
  else window.addEventListener('load', ready);
})();
