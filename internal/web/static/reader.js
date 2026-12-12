(function () {
  "use strict";

  var $ = function (id) { return document.getElementById(id); };

  var bookId = parseInt(new URLSearchParams(location.search).get("book") || "0", 10);
  var state = {
    page: 1,
    total: 0,
    direction: "rtl",
    // mode: "single" 单页翻页；"scroll" 条漫式竖向连续。
    mode: "single",
    saveTimer: null,
    objectURL: null,
    loading: false,
    pending: null,
    // 这一卷当前是否已读完（阅读器底栏的按钮在「标为已读 / 标为未读」之间切换）。
    read: false,
    // 手动改过已读状态后，别让延迟的进度保存把结果覆盖回去。
    readHandled: false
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
    if (!bookId || !state.total || state.readHandled) return;
    var percent = state.page / state.total;
    fetch("api/books/" + bookId + "/progress", {
      method: "PUT",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ page: state.page, percent: percent })
    }).catch(function () { /* 进度保存失败不打断阅读 */ });
  }

  // ---- 条漫连续模式 ----
  var scroll = { el: null, inner: null, items: [], ratio: 1.5 };
  var scrollTick = false;
  var buildSeq = 0;

  function clampRatio(r) {
    if (!isFinite(r) || r <= 0) return 1.5;
    return Math.min(12, Math.max(0.2, r));
  }

  // probeRatio 先取一页量出宽高比，让占位高度接近真实值，减少滚动中跳动。
  function probeRatio(page) {
    return new Promise(function (resolve) {
      var probe = new Image();
      var done = false;
      var finish = function (ratio) {
        if (done) return;
        done = true;
        resolve(ratio);
      };
      probe.onload = function () {
        finish(clampRatio(probe.naturalHeight / probe.naturalWidth));
      };
      probe.onerror = function () { finish(1.5); };
      probe.src = pageURL(page);
      setTimeout(function () { finish(1.5); }, 5000);
    });
  }

  async function buildScroll() {
    var seq = ++buildSeq;
    scroll.el = $("scroll");
    scroll.inner = $("scroll-inner");
    scroll.inner.textContent = "";
    scroll.items = [];

    // 单页模式刚显示过一页时直接复用它的比例，不必再请求一次。
    var shown = $("page");
    if (shown && shown.src && shown.naturalWidth > 0) {
      scroll.ratio = clampRatio(shown.naturalHeight / shown.naturalWidth);
    } else {
      scroll.ratio = await probeRatio(state.page);
    }
    // 测量期间又切换了模式或重新构建，这一轮就作废。
    if (seq !== buildSeq || state.mode !== "scroll") return;

    var width = scroll.inner.clientWidth || scroll.el.clientWidth;
    for (var i = 1; i <= state.total; i++) {
      var item = document.createElement("div");
      item.className = "strip-item";
      item.style.height = Math.ceil(width * scroll.ratio) + "px";

      var img = document.createElement("img");
      img.alt = "第 " + i + " 页";
      img.decoding = "async";
      item.appendChild(img);

      scroll.inner.appendChild(item);
      scroll.items.push({
        el: item, img: img, ratio: scroll.ratio, loaded: false, loading: false
      });
    }

    loadWindow(state.page);
    scroll.el.scrollTop = stripTop(state.page);
    // 页码与滑杆在这里先刷一次：syncScrollPage 在页码没变时会直接返回。
    $("page-label").textContent = label();
    $("slider").value = String(state.page);
    syncScrollPage();
  }

  function stripTop(page) {
    var item = scroll.items[page - 1];
    if (!item) return 0;
    var base = scroll.el.getBoundingClientRect().top;
    return item.el.getBoundingClientRect().top - base + scroll.el.scrollTop;
  }

  function pageAtScroll() {
    var items = scroll.items;
    if (!items.length) return 1;
    var base = scroll.el.getBoundingClientRect().top;
    var lo = 0;
    var hi = items.length - 1;
    var ans = 0;
    while (lo <= hi) {
      var mid = (lo + hi) >> 1;
      if (items[mid].el.getBoundingClientRect().top - base <= 1) {
        ans = mid;
        lo = mid + 1;
      } else {
        hi = mid - 1;
      }
    }
    return ans + 1;
  }

  function loadStrip(page) {
    var item = scroll.items[page - 1];
    if (!item || item.loaded || item.loading) return;
    item.loading = true;
    item.img.onload = function () {
      item.loading = false;
      item.loaded = true;
      item.ratio = clampRatio(item.img.naturalHeight / item.img.naturalWidth);
      // 交给图片自己撑高，宽高比精确，页与页之间没有缝。
      var before = item.el.offsetHeight;
      item.el.style.height = "";
      var after = item.el.offsetHeight;
      // 这一页完全在视口上方时，高度变化会把当前内容顶走，按差值补回滚动位置。
      if (after !== before) {
        var top = item.el.getBoundingClientRect().top - scroll.el.getBoundingClientRect().top;
        if (top + after <= 0) {
          scroll.el.scrollTop += after - before;
        }
      }
    };
    item.img.onerror = function () {
      item.loading = false;
      item.el.classList.add("broken");
    };
    item.img.src = pageURL(page);
  }

  // loadWindow 预载视口附近若干页；离得远的卸载掉，长条漫才不会吃光内存。
  function loadWindow(page) {
    var from = Math.max(1, page - 3);
    var to = Math.min(state.total, page + 5);
    for (var p = from; p <= to; p++) loadStrip(p);

    for (var i = 0; i < scroll.items.length; i++) {
      var item = scroll.items[i];
      if (!item.loaded) continue;
      if (Math.abs(i + 1 - page) > 24) {
        // 卸载前先用已测得比例固定高度，否则这一页会塌成 0 高。
        var width = scroll.inner.clientWidth;
        item.el.style.height = Math.ceil(width * item.ratio) + "px";
        item.img.removeAttribute("src");
        item.loaded = false;
      }
    }
  }

  function scrollToPage(page, smooth) {
    if (!scroll.items.length) return;
    page = Math.min(Math.max(1, page), scroll.items.length);
    state.page = page;
    $("page-label").textContent = label();
    $("slider").value = String(page);
    loadWindow(page);
    var top = stripTop(page);
    if (smooth) {
      scroll.el.scrollTo({ top: top, behavior: "smooth" });
    } else {
      scroll.el.scrollTop = top;
    }
    scheduleSave();
  }

  // syncScrollPage 把滚动位置换算成页码，滑杆与进度跟着走。
  function syncScrollPage() {
    if (state.mode !== "scroll") return;
    var page = pageAtScroll();
    loadWindow(page);
    if (page === state.page) return;
    state.page = page;
    $("page-label").textContent = label();
    $("slider").value = String(page);
    scheduleSave();
  }

  async function setMode(mode, persist) {
    if (persist === undefined) persist = true;
    var changing = state.mode !== mode;
    state.mode = mode;
    $("mode-toggle").textContent = mode === "scroll" ? "条漫" : "单页";

    if (mode === "scroll") {
      hideTip();
      resetZoom(false);
      $("zoom").hidden = true;
      $("dir-toggle").hidden = true;
      $("scroll").hidden = false;
      $("stage").classList.add("is-scroll");
      setBusy(true);
      try {
        await buildScroll();
      } finally {
        setBusy(false);
      }
    } else {
      $("scroll").hidden = true;
      $("zoom").hidden = false;
      $("dir-toggle").hidden = false;
      $("stage").classList.remove("is-scroll");
      if (changing) showPage(state.page);
    }

    if (persist && changing) {
      fetch("api/books/" + bookId + "/mode", {
        method: "PUT",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ mode: mode })
      }).catch(function () { /* 模式保存失败不打断阅读 */ });
    }
  }

  // autoDetectStrip 处理「用户还没选过模式」的卷：首屏是远超一屏的长图就判定为长条漫。
  // 判定成立时写入设置，下次打开直接进条漫；用户手动切回单页会覆盖这个判断。
  var STRIP_RATIO = 2.2;

  function autoDetectStrip() {
    if (state.mode !== "single" || state.total < 3) return;
    var img = $("page");
    var decide = function () {
      var w = img.naturalWidth, h = img.naturalHeight;
      if (!w || !h || h / w < STRIP_RATIO) return;
      setMode("scroll", true);
    };
    if (img.naturalWidth > 0) {
      decide();
      return;
    }
    // 首屏还在路上：等它解码出尺寸再判断，超时就不管，保持单页。
    var done = false;
    var once = function () {
      if (done) return;
      done = true;
      decide();
    };
    img.addEventListener("load", once);
    img.addEventListener("error", once);
    setTimeout(once, 3000);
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
      // 读过的卷按钮反过来变成「标为未读」，误点了也能撤销。
      state.read = !!book.read;
      $("read-toggle").textContent = state.read ? "标为未读" : "标为已读";

      if (!state.total) {
        showTip("这本书还没有解析出页数，请到设置里重新扫描。");
        return;
      }
      // 不再按 pdf_mode 提前拦截：先试着抽页，失败再显示原因。
      state.page = book.page > 0 ? book.page : 1;
      if (book.mode === "scroll") {
        setMode("scroll", false);
        return;
      }
      showPage(state.page);
      // mode 为空说明这卷从没手动切过，交给比例判断；已选过单页就不再干预。
      if (!book.mode) autoDetectStrip();
    } catch (err) {
      showTip("读取失败：" + err.message);
    }
  }

  $("back").addEventListener("click", function (e) {
    e.preventDefault();
    saveProgress();
    location.href = "./";
  });

  // 底栏按钮在「标为已读 / 标为未读」之间切换：读完了给个确认入口，点错了也能直接撤销。
  $("read-toggle").addEventListener("click", async function () {
    var btn = this;
    if (!bookId || btn.disabled) return;
    btn.disabled = true;
    // 延迟的进度保存可能还在路上，先停掉，别把刚改的结果又写回去。
    if (state.saveTimer) {
      clearTimeout(state.saveTimer);
      state.saveTimer = null;
    }
    state.readHandled = true;
    var next = !state.read;
    try {
      var res = await fetch("api/books/" + bookId + "/read", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ read: next })
      });
      if (!res.ok) throw new Error("HTTP " + res.status);
      state.read = next;
      btn.textContent = next ? "标为未读" : "标为已读";
      showTip(next ? "已标为已读" : "已标为未读");
      // 回书架才能看到它已经移出去 / 移回来。
      setTimeout(function () { location.href = "./"; }, 500);
    } catch (err) {
      state.readHandled = false;
      btn.disabled = false;
      showTip("操作失败：" + err.message);
    }
  });

  $("slider").addEventListener("input", function (e) {
    var page = parseInt(e.target.value, 10) || 1;
    if (state.mode === "scroll") {
      scrollToPage(page, false);
      return;
    }
    showPage(page);
  });

  $("mode-toggle").addEventListener("click", function () {
    setMode(state.mode === "scroll" ? "single" : "scroll");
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
    if (e.key === "Escape") {
      saveProgress();
      location.href = "./";
      return;
    }
    if (state.mode === "scroll") {
      // 条漫模式纵向滚动交给浏览器，方向键只做整页跳转。
      if (e.key === "ArrowLeft") scrollToPage(state.page + 1, true);
      else if (e.key === "ArrowRight") scrollToPage(state.page - 1, true);
      return;
    }
    var rtl = state.direction === "rtl";
    if (e.key === "ArrowLeft") {
      go(rtl ? 1 : -1);
    } else if (e.key === "ArrowRight") {
      go(rtl ? -1 : 1);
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
    if (state.mode === "scroll" || zoom.scale > 1) return;
    var right = x > $("stage").clientWidth / 2;
    var rtl = state.direction === "rtl";
    // RTL（日漫）：右半边是上一页，左半边是下一页。
    go((rtl ? !right : right) ? 1 : -1);
  }

  // 手势优先级：双指缩放 > 放大后拖动 > 单指滑动翻页 > 双击缩放。
  var stage = $("stage");
  stage.addEventListener("touchstart", function (e) {
    if (state.mode === "scroll") return;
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
    if (state.mode === "scroll") return;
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
    if (state.mode === "scroll") return;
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

  // 条漫模式：滚动一帧只换算一次页码，避免频繁布局查询。
  $("scroll").addEventListener("scroll", function () {
    if (scrollTick) return;
    scrollTick = true;
    requestAnimationFrame(function () {
      scrollTick = false;
      syncScrollPage();
    });
  }, { passive: true });

  // 窗口尺寸变化后图片宽度变了，重算占位高度并回到当前页。
  var resizeTimer = null;
  window.addEventListener("resize", function () {
    if (state.mode !== "scroll" || !scroll.items.length) return;
    if (resizeTimer) clearTimeout(resizeTimer);
    resizeTimer = setTimeout(function () {
      var width = scroll.inner.clientWidth;
      for (var i = 0; i < scroll.items.length; i++) {
        var item = scroll.items[i];
        if (item.loaded) continue; // 已加载的高度由图片自己决定
        item.el.style.height = Math.ceil(width * item.ratio) + "px";
      }
      scroll.el.scrollTop = stripTop(state.page);
    }, 200);
  });

  window.addEventListener("pagehide", saveProgress);

  load();
})();
