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
    pending: null,
    book: null,
    // render: "image" 走服务端整页直出；"pdf" 走 pdf.js 前端渲染。
    render: "image",
    fallbackTried: false
  };

  var pdf = { doc: null, opening: null, task: null };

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

  function loadScript(src) {
    return new Promise(function (resolve, reject) {
      var s = document.createElement("script");
      s.src = src;
      s.async = true;
      s.onload = resolve;
      s.onerror = function () { reject(new Error("脚本加载失败：" + src)); };
      document.head.appendChild(s);
    });
  }

  function assetURL(path) {
    return new URL(path, location.href).href;
  }

  // usePDF 打开 pdf.js 文档（首次调用时才加载脚本），并切到前端渲染。
  function usePDF() {
    if (pdf.doc) return Promise.resolve(pdf.doc);
    if (pdf.opening) return pdf.opening;
    pdf.opening = (async function () {
      if (!window.pdfjsLib) {
        await loadScript(assetURL("vendor/pdfjs/pdf.min.js"));
      }
      if (!window.pdfjsLib) throw new Error("pdf.js 未能加载");
      window.pdfjsLib.GlobalWorkerOptions.workerSrc =
        assetURL("vendor/pdfjs/pdf.worker.min.js");
      var doc = await window.pdfjsLib.getDocument({
        url: assetURL("api/books/" + bookId + "/pdf"),
        cMapUrl: assetURL("vendor/pdfjs/cmaps/"),
        cMapPacked: true,
        standardFontDataUrl: assetURL("vendor/pdfjs/standard_fonts/")
      }).promise;

      pdf.doc = doc;
      state.render = "pdf";
      state.total = doc.numPages;
      $("slider").max = String(state.total || 1);
      $("page-label").textContent = label();
      $("page").hidden = true;
      $("page-canvas").hidden = false;
      return doc;
    })().catch(function (err) {
      pdf.opening = null;
      throw err;
    });
    return pdf.opening;
  }

  // fitScale 计算「适应舞台」的显示比例，并给出画布像素比例。
  function fitScale(pageObj) {
    var stage = $("stage");
    var base = pageObj.getViewport({ scale: 1 });
    var availW = Math.max(1, stage.clientWidth);
    var availH = Math.max(1, stage.clientHeight);
    var css = Math.min(availW / base.width, availH / base.height);
    var dpr = Math.min(window.devicePixelRatio || 1, 2);
    var pixel = css * dpr;
    // 限制单页画布总像素，老 WebView 上过大的画布会直接渲染失败。
    var total = base.width * base.height * pixel * pixel;
    var limit = 6e6;
    if (total > limit) pixel *= Math.sqrt(limit / total);
    return { css: css, pixel: pixel, base: base };
  }

  async function renderPDFPage(page) {
    var doc = await usePDF();
    if (page > doc.numPages) throw new Error("第 " + page + " 页超出总页数");
    var pageObj = await doc.getPage(page);
    var fit = fitScale(pageObj);
    var viewport = pageObj.getViewport({ scale: fit.pixel });

    var canvas = $("page-canvas");
    canvas.width = Math.max(1, Math.floor(viewport.width));
    canvas.height = Math.max(1, Math.floor(viewport.height));
    canvas.style.width = Math.floor(fit.base.width * fit.css) + "px";
    canvas.style.height = Math.floor(fit.base.height * fit.css) + "px";

    await pageObj.render({
      canvasContext: canvas.getContext("2d"),
      viewport: viewport
    }).promise;
  }

  // showImagePage 取服务端直出的整页图像。
  async function showImagePage(page) {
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
    img.hidden = false;
    $("page-canvas").hidden = true;
    img.src = state.objectURL;
    img.alt = "第 " + page + " 页";
  }

  function renderPage(page) {
    return state.render === "pdf" ? renderPDFPage(page) : showImagePage(page);
  }

  // showPage 先准备好内容再显示：失败时能拿到具体原因。
  // 加载期间再次点击不丢弃，记下来在完成后立刻跟随。
  async function showPage(page) {
    if (state.loading) {
      state.pending = page;
      return;
    }
    state.loading = true;
    setBusy(true);
    try {
      try {
        await renderPage(page);
      } catch (err) {
        // PDF 有两种渲染方式：直出失败（文字版/拼版页）或 pdf.js 不可用时互换一次。
        var isPDF = state.book && state.book.format === "pdf";
        if (!isPDF || state.fallbackTried) throw err;
        state.fallbackTried = true;
        state.render = state.render === "pdf" ? "image" : "pdf";
        await renderPage(page);
      }
      hideTip();
      // 翻页后回到原始比例，避免下一页还停在放大状态。
      resetZoom(false);

      state.page = page;
      $("page-label").textContent = label();
      $("slider").value = String(page);
      if (state.total && $("slider").max !== String(state.total)) {
        $("slider").max = String(state.total);
      }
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
      state.book = book;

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
      // 扫描时已判定为文字/矢量版，直接交给 pdf.js；图像型仍走服务端直出。
      // 判定不准时 showPage 会自动互换一次渲染方式。
      if (book.pdf_mode === "vector") {
        state.render = "pdf";
      }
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
