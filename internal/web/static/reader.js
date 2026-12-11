(function () {
  "use strict";

  var $ = function (id) { return document.getElementById(id); };

  var bookId = parseInt(new URLSearchParams(location.search).get("book") || "0", 10);
  var state = {
    page: 1,
    total: 0,
    direction: "rtl",
    saveTimer: null,
    objectURL: null,
    loading: false,
    pending: null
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
    $("dir-toggle").textContent = state.direction === "rtl" ? "从右到左" : "从左到右";
  }

  function setBusy(busy) {
    $("stage").classList.toggle("busy", busy);
  }

  // showPage 先取字节再显示：失败时能读到服务端给的具体原因。
  // 加载期间再次点击不丢弃，记下来在完成后立刻跟随。
  async function showPage(page) {
    if (state.loading) {
      state.pending = page;
      return;
    }
    state.loading = true;
    setBusy(true);
    try {
      var res = await fetch(pageURL(page));
      if (!res.ok) {
        var msg = "第 " + page + " 页暂时无法显示";
        try {
          var payload = await res.json();
          if (payload && payload.error) msg = payload.error;
        } catch (e) { /* 非 JSON 时用默认文案 */ }
        throw new Error(msg);
      }
      var blob = await res.blob();
      if (state.objectURL) URL.revokeObjectURL(state.objectURL);
      state.objectURL = URL.createObjectURL(blob);

      var img = $("page");
      img.src = state.objectURL;
      img.alt = "第 " + page + " 页";
      hideTip();
      // 翻页后回到原始比例，避免下一页还停在放大状态。
      resetZoom(false);

      state.page = page;
      $("page-label").textContent = label();
      $("slider").value = String(page);
      scheduleSave();
    } catch (err) {
      showTip(err.message);
    } finally {
      state.loading = false;
      setBusy(false);
      if (state.pending !== null && state.pending !== state.page) {
        var next = state.pending;
        state.pending = null;
        showPage(next);
      } else {
        state.pending = null;
      }
    }
  }

  function go(delta) {
    var next = state.page + delta;
    if (next < 1) return;
    if (state.total && next > state.total) return;
    showPage(next);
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
      $("slider").max = String(state.total || 1);

      if (!state.total) {
        showTip("这本书还没有解析出页数，请到设置里重新扫描。");
        return;
      }
      // 不再按 pdf_mode 提前拦截：先试着抽页，失败再显示原因。
      showPage(book.page > 0 ? book.page : 1);
    } catch (err) {
      showTip("读取失败：" + err.message);
    }
  }

  $("back").addEventListener("click", function (e) {
    e.preventDefault();
    saveProgress();
    location.href = "./";
  });

  $("slider").addEventListener("input", function (e) {
    showPage(parseInt(e.target.value, 10) || 1);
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

  // ---- 缩放与平移 ----
  var zoom = { scale: 1, tx: 0, ty: 0 };
  var gesture = { mode: "", x0: 0, y0: 0, tx0: 0, ty0: 0, dist0: 0, scale0: 1 };
  var lastTap = 0;

  function applyZoom(animate) {
    var el = $("zoom");
    el.style.transition = animate ? "transform 0.16s ease-out" : "none";
    el.style.transform = "translate(" + zoom.tx + "px," + zoom.ty + "px) scale(" + zoom.scale + ")";
  }

  function clampPan() {
    var stage = $("stage");
    var maxX = Math.max(0, stage.clientWidth * (zoom.scale - 1) / 2);
    var maxY = Math.max(0, stage.clientHeight * (zoom.scale - 1) / 2);
    zoom.tx = Math.min(maxX, Math.max(-maxX, zoom.tx));
    zoom.ty = Math.min(maxY, Math.max(-maxY, zoom.ty));
  }

  function resetZoom(animate) {
    zoom.scale = 1;
    zoom.tx = 0;
    zoom.ty = 0;
    applyZoom(animate);
  }

  function setZoom(scale, animate) {
    zoom.scale = Math.min(4, Math.max(1, scale));
    if (zoom.scale === 1) {
      zoom.tx = 0;
      zoom.ty = 0;
    }
    clampPan();
    applyZoom(animate);
  }

  function distance(a, b) {
    var dx = a.clientX - b.clientX;
    var dy = a.clientY - b.clientY;
    return Math.sqrt(dx * dx + dy * dy);
  }

  // 单击翻页：延迟 260ms 执行，给双击缩放留出判定窗口。
  var pendingTap = null;
  function tapTurn(x) {
    if (zoom.scale > 1) return;
    var right = x > $("stage").clientWidth / 2;
    var rtl = state.direction === "rtl";
    // RTL（日漫）：右半边是上一页，左半边是下一页。
    go((rtl ? !right : right) ? 1 : -1);
  }

  // 手势优先级：双指缩放 > 放大后拖动 > 单指滑动翻页 > 双击缩放。
  var stage = $("stage");
  stage.addEventListener("touchstart", function (e) {
    if (e.touches.length === 2) {
      gesture.mode = "pinch";
      gesture.dist0 = distance(e.touches[0], e.touches[1]);
      gesture.scale0 = zoom.scale;
      return;
    }
    if (e.touches.length !== 1) return;
    gesture.mode = zoom.scale > 1 ? "pan" : "swipe";
    gesture.x0 = e.touches[0].clientX;
    gesture.y0 = e.touches[0].clientY;
    gesture.tx0 = zoom.tx;
    gesture.ty0 = zoom.ty;
  }, { passive: true });

  stage.addEventListener("touchmove", function (e) {
    if (gesture.mode === "pinch" && e.touches.length === 2) {
      var d = distance(e.touches[0], e.touches[1]);
      if (gesture.dist0 > 0) {
        setZoom(gesture.scale0 * (d / gesture.dist0), false);
      }
      return;
    }
    if (gesture.mode === "pan" && e.touches.length === 1) {
      zoom.tx = gesture.tx0 + (e.touches[0].clientX - gesture.x0);
      zoom.ty = gesture.ty0 + (e.touches[0].clientY - gesture.y0);
      clampPan();
      applyZoom(false);
    }
  }, { passive: true });

  stage.addEventListener("touchend", function (e) {
    var mode = gesture.mode;
    gesture.mode = "";
    if (!e.changedTouches.length) return;

    var t = e.changedTouches[0];
    var dx = t.clientX - gesture.x0;
    var dy = t.clientY - gesture.y0;
    var moved = Math.abs(dx) > 12 || Math.abs(dy) > 12;

    if (mode === "pinch") {
      if (zoom.scale < 1.05) resetZoom(true);
      return;
    }
    // 放大状态下的「拖动」只做平移；但没有移动的轻点要继续走双击判定，
    // 否则放大后无法再双击复原。
    if (mode === "pan" && moved) return;

    if (!moved) {
      var now = Date.now();
      if (now - lastTap < 300) {
        lastTap = 0;
        if (pendingTap) {
          clearTimeout(pendingTap);
          pendingTap = null;
        }
        setZoom(zoom.scale > 1 ? 1 : 2.5, true);
        return;
      }
      lastTap = now;
      var tapX = t.clientX;
      if (pendingTap) clearTimeout(pendingTap);
      pendingTap = setTimeout(function () {
        pendingTap = null;
        tapTurn(tapX);
      }, 260);
      return;
    }

    if (Math.abs(dx) < 40 || Math.abs(dx) < Math.abs(dy)) return;
    var rtl = state.direction === "rtl";
    var forward = dx < 0;
    if (rtl) forward = !forward;
    go(forward ? 1 : -1);
  }, { passive: true });

  // 桌面浏览器没有触摸事件，用点击翻页兜底。
  if (!("ontouchstart" in window)) {
    stage.addEventListener("click", function (e) { tapTurn(e.clientX); });
  }

  window.addEventListener("pagehide", saveProgress);

  load();
})();
