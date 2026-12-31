// Selecting pictures on the saved page the way a file manager does it: drag a
// box over them, then one button copies them out and takes them off the page.
// It is for pictures whose text was saved by accident, which the "without
// text" download cannot recognise -- only the person looking at them can.
package main

const selectUI = `<style>
.row { position: relative; }
.row.sel { border-color: #8ab4f8; box-shadow: 0 0 0 2px #8ab4f8; }
.row.sel .thumb { opacity: 0.75; }
.pick { position: absolute; top: 0.45rem; left: 0.45rem; z-index: 2; width: 1.9rem; height: 1.9rem; padding: 0; cursor: pointer; border-radius: 50%; border: 2px solid #ddd; background: rgba(0,0,0,.55); color: transparent; font-size: 1rem; }
.pick:hover { border-color: #8ab4f8; }
.row.sel .pick { background: #2f6fc4; border-color: #fff; color: #fff; }
.selhint { color: #888; font-size: 0.8rem; margin: 0 0 0.8rem; }
#selbox { display: none; position: absolute; z-index: 900; border: 1px solid #8ab4f8; background: rgba(138,180,248,.2); pointer-events: none; }
body.selecting { user-select: none; -webkit-user-select: none; }
#selbar { position: fixed; left: 50%; bottom: 1rem; transform: translateX(-50%); z-index: 1000; display: flex; flex-wrap: wrap; gap: 0.6rem; align-items: center; justify-content: center; width: max-content; max-width: 94vw; box-sizing: border-box; padding: 0.6rem 0.9rem; background: #1b2530; color: #eee; border: 1px solid #4f86c6; border-radius: 10px; font-size: 0.9rem; box-shadow: 0 4px 20px rgba(0,0,0,.6); }
#selbar[hidden], #selbar [hidden] { display: none; }
#selbar button { cursor: pointer; padding: 0.45rem 0.9rem; border-radius: 6px; border: 1px solid #555; background: #2a3440; color: #eee; font-size: 0.88rem; }
#selbar #sel-go { background: #2f6fc4; border-color: #6fa3e8; color: #fff; }
#selbar button:disabled { opacity: 0.5; }
</style>
<div id="selbox"></div>
<div id="selbar" role="status" hidden>
  <span id="sel-text"></span>
  <button type="button" id="sel-go">Copy and take off this page</button>
  <button type="button" id="sel-clear">Cancel (Esc)</button>
  <button type="button" id="sel-undo" hidden>Undo</button>
</div>
<script>
(function () {
  var grid = document.querySelector('.grid');
  if (!grid) return;
  var bar = document.getElementById('selbar'), box = document.getElementById('selbox');
  var text = document.getElementById('sel-text'), go = document.getElementById('sel-go');
  var clear = document.getElementById('sel-clear'), undo = document.getElementById('sel-undo');
  var last = null, kept = [], busy = false;

  function rows() {
    return Array.prototype.filter.call(grid.querySelectorAll('.row:not(.hidden)'), function (r) {
      return r.querySelector('a.thumb[data-lightbox]');
    });
  }
  function chosen() { return rows().filter(function (r) { return r.classList.contains('sel'); }); }
  function viewerOpen() { return document.getElementById('lightbox').classList.contains('open'); }

  function render() {
    var n = chosen().length;
    rows().forEach(function (r) {
      r.querySelector('.pick').setAttribute('aria-pressed', r.classList.contains('sel'));
    });
    if (busy) return;
    if (n) {
      var noted = chosen().filter(function (r) { return r.querySelector('.note'); }).length;
      text.textContent = n + ' selected' + (noted ? '. Text of ' + noted + ' will not be copied' : '');
      kept = [];
    }
    go.hidden = clear.hidden = !n;
    undo.hidden = !kept.length;
    bar.hidden = !n && !kept.length;
  }
  function clearAll() {
    rows().forEach(function (r) { r.classList.remove('sel'); });
    last = null; kept = [];
    render();
  }
  function toggle(row, range) {
    var list = rows(), a = list.indexOf(last), b = list.indexOf(row);
    if (range && a >= 0) {
      list.slice(Math.min(a, b), Math.max(a, b) + 1).forEach(function (r) { r.classList.add('sel'); });
    } else {
      row.classList.toggle('sel');
    }
    last = row;
    render();
  }

  rows().forEach(function (r) {
    var b = document.createElement('button');
    b.type = 'button'; b.className = 'pick'; b.title = 'select'; b.textContent = '✓';
    b.setAttribute('aria-label', 'Select');
    r.appendChild(b);
  });
  var hint = document.createElement('p');
  hint.className = 'selhint';
  hint.textContent = 'To select: drag a box over the pictures, or click the circle on one.';
  grid.parentNode.insertBefore(hint, grid);
  render();

  // --- the box ---
  // Page coordinates, so it keeps its start while the page scrolls under it.
  var start = null, dragging = false, before = [], mouse = null, timer = 0, swallow = false;

  function draw() {
    var x = mouse.x + scrollX, y = mouse.y + scrollY;
    var l = Math.min(x, start.x), t = Math.min(y, start.y), r = Math.max(x, start.x), b = Math.max(y, start.y);
    box.style.left = l + 'px'; box.style.top = t + 'px';
    box.style.width = (r - l) + 'px'; box.style.height = (b - t) + 'px';
    rows().forEach(function (row) {
      var q = row.getBoundingClientRect();
      var hit = q.left + scrollX < r && q.right + scrollX > l && q.top + scrollY < b && q.bottom + scrollY > t;
      row.classList.toggle('sel', hit || before.indexOf(row) >= 0);
    });
    render();
  }
  // Near the top or bottom edge the page scrolls by itself, faster the closer.
  function edge() {
    var zone = 70, d = 0;
    if (mouse.y < zone) d = mouse.y - zone;
    else if (mouse.y > innerHeight - zone) d = mouse.y - (innerHeight - zone);
    if (d) { scrollBy(0, Math.max(-20, Math.min(20, d / 3.5))); draw(); }
  }
  function stop() {
    clearInterval(timer);
    start = null; dragging = false;
    box.style.display = 'none';
    document.body.classList.remove('selecting');
  }
  document.addEventListener('mousedown', function (e) {
    swallow = false;
    if (e.button !== 0 || busy || viewerOpen()) return;
    if (e.target.closest('button, input, textarea, select, label, summary, details, #selbar')) return;
    if (e.target.closest('a') && !e.target.closest('a.thumb')) return;
    if (e.clientX >= document.documentElement.clientWidth) return; // the scrollbar
    start = { x: e.clientX + scrollX, y: e.clientY + scrollY };
  });
  document.addEventListener('mousemove', function (e) {
    if (!start) return;
    if (!(e.buttons & 1)) { stop(); return; } // released outside the window
    mouse = { x: e.clientX, y: e.clientY };
    if (!dragging) {
      if (Math.abs(mouse.x + scrollX - start.x) + Math.abs(mouse.y + scrollY - start.y) < 8) return;
      dragging = true;
      before = chosen(); // a second box adds to the first
      getSelection().removeAllRanges();
      document.body.classList.add('selecting');
      box.style.display = 'block';
      timer = setInterval(edge, 16);
    }
    draw();
  });
  document.addEventListener('mouseup', function () {
    swallow = dragging; // the click that follows must not open a picture
    setTimeout(function () { swallow = false; }, 0); // that one only, if it comes at all
    if (start) stop();
  });
  // Without this the browser drags a copy of the picture instead.
  grid.addEventListener('dragstart', function (e) { e.preventDefault(); });

  // Before the page's own click handler: once something is selected, a click on
  // a picture selects or unselects it. With nothing selected it opens it.
  document.addEventListener('click', function (e) {
    if (swallow) { swallow = false; e.preventDefault(); e.stopPropagation(); return; }
    var hit = e.target.closest('.pick, a.thumb[data-lightbox]');
    if (!hit || viewerOpen()) return;
    var wants = hit.classList.contains('pick') || e.ctrlKey || e.metaKey || e.shiftKey || chosen().length;
    if (!wants) return;
    e.preventDefault(); e.stopPropagation();
    if (!busy) toggle(hit.closest('.row'), e.shiftKey);
  }, true);

  document.addEventListener('keydown', function (e) {
    if (viewerOpen() || busy || e.target.closest('input, textarea, select')) return;
    if (e.key === 'Escape') {
      if (dragging) stop();
      clearAll();
    } else if (e.key === ' ' && e.target.closest('a.thumb[data-lightbox]')) {
      e.preventDefault();
      toggle(e.target.closest('.row'), false);
    } else if ((e.key === 'a' || e.key === 'A') && (e.ctrlKey || e.metaKey) && chosen().length) {
      e.preventDefault();
      rows().forEach(function (r) { r.classList.add('sel'); });
      render();
    }
  }, true); // first, while an open picture still counts as open: its Esc is not ours
  document.addEventListener('savedchange', render);

  // --- the button ---
  function send(set, ids) {
    var body = new URLSearchParams();
    body.set('set', set); body.set('ajax', '1');
    ids.forEach(function (id) { body.append('item', id); });
    return fetch('/download', {
      method: 'POST',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded' },
      body: body.toString()
    }).then(function (resp) {
      if (!resp.ok) return resp.text().then(function (t) { throw new Error(t.trim() || ('http ' + resp.status)); });
      return resp;
    });
  }
  function working(on) { busy = on; go.disabled = clear.disabled = undo.disabled = on; }

  go.addEventListener('click', function () {
    var ids = chosen().map(function (r) { return r.querySelector('input[name="item"]').value; });
    if (!ids.length) return;
    working(true);
    text.textContent = 'Copying ' + ids.length + '…';
    send('selected', ids).then(function (resp) { return resp.json(); }).then(function (r) {
      savedGone(r);
      working(false);
      kept = r.kept || [];
      render();
      text.textContent = 'Taken off this page: ' + (r.gone || []).length + '. The copies are in ' + r.folder + '.' +
        (r.failed ? ' Still here because of an error: ' + r.failed + ' (' + r.error + ')' : '');
    }).catch(function (err) {
      working(false);
      text.textContent = 'Stopped: ' + ((err && err.message) || err);
    });
  });
  clear.addEventListener('click', clearAll);
  undo.addEventListener('click', function () {
    working(true);
    text.textContent = 'Putting them back…';
    send('putback', kept).then(function () { location.reload(); }).catch(function (err) {
      working(false);
      text.textContent = 'Not put back: ' + ((err && err.message) || err);
    });
  });
})();
</script>
`
