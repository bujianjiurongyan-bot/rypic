(function () {
  "use strict";

  var $ = function (id) { return document.getElementById(id); };

  var bookId = parseInt(new URLSearchParams(location.search).get("book") || "0", 10);
  var state = {
    page: 1,
    total: 0,
    direction: "rtl",
    saveTimer: null,
    prefetched: {}
  };

  function showTip(text) {
    var tip = $("tip");
    tip.textContent = text;
    tip.hidden = false;
  }

  function hideTip() {
    $("tip").hidden = true;
  }

  function pageURL(page) {
    return "api/books/" + bookId + "/pages/" + page;
  }

  function label() {
    if (!state.total) return "—";
    return state.page + " / " + state.total;
  }

  function applyDirection() {
    // RTL（日漫）：左侧为「下一页」，右侧为「上一页」。
    var rtl = state.direction === "rtl";
    $("tap-prev").className = "tap " + (rtl ? "tap-right" : "tap-left");
    $("tap-next").className = "tap " + (rtl ? "tap-left" : "tap-right");
    $("dir-toggle").textContent = rtl ? "从右到左" : "从左到右";
  }

  function prefetch(page) {
    if (page < 1 || (state.total && page > state.total) || state.prefetched[page]) return;
    state.prefetched[page] = true;
    var img = new Image();
    img.src = pageURL(page);
  }

  function render(page) {
    if (page < 1) page = 1;
    if (state.total && page > state.total) page = state.total;
    state.page = page;

    var img = $("page");
    hideTip();
    img.onerror = function () {
      showTip("这一页暂时无法显示（第 " + state.page + " 页）");
    };
    img.src = pageURL(page);
    img.alt = "第 " + page + " 页";

    $("page-label").textContent = label();
    $("slider").value = String(page);

    // 预取后两页，翻页不白屏（需求 FR-46）。
    prefetch(page + 1);
    prefetch(page + 2);
    scheduleSave();
  }

  function go(delta) {
    var next = state.page + delta;
    if (state.total && (next < 1 || next > state.total)) return;
    render(next);
  }

  function scheduleSave() {
    if (state.saveTimer) clearTimeout(state.saveTimer);
    state.saveTimer = setTimeout(saveProgress, 600);
  }

  function saveProgress() {
    if (!bookId || !state.total) return;
    var percent = state.page / state.total;
    fetch("api/books/" + bookId + "/progress", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ page: state.page, percent: percent })
    }).catch(function () { /* 进度保存失败不打断阅读 */ });
  }

  async function load() {
    if (!bookId) {
      showTip("缺少书籍参数");
      return;
    }
    try {
      var res = await fetch("api/books/" + bookId, { cache: "no-store" });
      if (!res.ok) throw new Error("HTTP " + res.status);
      var book = await res.json();

      document.title = (book.title || "阅读") + " · 容颜漫库";
      $("title").textContent = book.volume ? book.volume + " · " + book.title : book.title;
      state.total = book.page_count || 0;
      state.direction = book.direction || "rtl";
      applyDirection();

      if (book.format === "pdf" && book.pdf_mode === "vector") {
        showTip("这是文字版 PDF（非整页图像），按页直出暂不支持。");
        return;
      }
      if (!state.total) {
        showTip("这本书还没有解析出页数，请到设置里重新扫描。");
        return;
      }

      $("slider").max = String(state.total);
      render(book.page > 0 ? book.page : 1);
    } catch (err) {
      showTip("读取失败：" + err.message);
    }
  }

  $("tap-prev").addEventListener("click", function () { go(-1); });
  $("tap-next").addEventListener("click", function () { go(1); });
  $("back").addEventListener("click", function (e) {
    e.preventDefault();
    saveProgress();
    location.href = "./";
  });

  $("slider").addEventListener("input", function (e) {
    render(parseInt(e.target.value, 10) || 1);
  });

  $("dir-toggle").addEventListener("click", function () {
    state.direction = state.direction === "rtl" ? "ltr" : "rtl";
    applyDirection();
    fetch("api/books/" + bookId + "/direction", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ direction: state.direction })
    }).catch(function () { /* 忽略 */ });
  });

  document.addEventListener("keydown", function (e) {
    var rtl = state.direction === "rtl";
    if (e.key === "ArrowLeft") {
      go(rtl ? 1 : -1);
    } else if (e.key === "ArrowRight") {
      go(rtl ? -1 : 1);
    } else if (e.key === "Escape") {
      location.href = "./";
    }
  });

  // 滑动翻页：只在水平位移明显时触发，避免与竖向滚动冲突。
  var touchStart = null;
  var stage = $("stage");
  stage.addEventListener("touchstart", function (e) {
    if (e.touches.length === 1) {
      touchStart = { x: e.touches[0].clientX, y: e.touches[0].clientY };
    }
  }, { passive: true });

  stage.addEventListener("touchend", function (e) {
    if (!touchStart || !e.changedTouches.length) return;
    var dx = e.changedTouches[0].clientX - touchStart.x;
    var dy = e.changedTouches[0].clientY - touchStart.y;
    touchStart = null;
    if (Math.abs(dx) < 40 || Math.abs(dx) < Math.abs(dy)) return;
    var rtl = state.direction === "rtl";
    // 向左滑动 = 看下一页（LTR）；RTL 时反向。
    var forward = dx < 0;
    if (rtl) forward = !forward;
    go(forward ? 1 : -1);
  }, { passive: true });

  window.addEventListener("pagehide", saveProgress);

  load();
})();
