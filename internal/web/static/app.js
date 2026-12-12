(function () {
  "use strict";

  var $ = function (id) { return document.getElementById(id); };

  function setText(id, value) {
    var el = $(id);
    if (el) el.textContent = value === "" || value === undefined || value === null ? "—" : String(value);
  }

  function fmtUptime(sec) {
    if (typeof sec !== "number") return "—";
    if (sec < 60) return sec + " 秒";
    var m = Math.floor(sec / 60);
    if (m < 60) return m + " 分钟";
    return Math.floor(m / 60) + " 小时 " + (m % 60) + " 分";
  }

  async function load() {
    var status = $("status");
    try {
      var res = await fetch("api/health", { cache: "no-store" });
      if (!res.ok) throw new Error("HTTP " + res.status);
      var h = await res.json();

      status.textContent = "运行中";
      status.className = "pill pill-ok";
      setText("ver", "v" + h.version);
      setText("k-version", h.version);
      setText("k-arch", h.os + "/" + h.arch + " · " + h.go);
      setText("k-uptime", fmtUptime(h.uptime));
      setText("k-pid", h.pid);
      setText("k-data", h.data_dir);

      var db = h.db;
      if (db && !db.error) {
        setText("k-schema", "v" + db.schema_version);
        setText("k-books", db.books);
        setText("k-dbpath", db.path);
        $("db-hint").textContent = "已就绪";
      } else if (db && db.error) {
        setText("k-dbpath", db.path);
        $("db-hint").textContent = "异常：" + db.error;
      } else {
        $("db-hint").textContent = "未启用";
      }
    } catch (err) {
      status.textContent = "不可用";
      status.className = "pill pill-bad";
      return;
    }

    try {
      var er = await fetch("api/env", { cache: "no-store" });
      var e = await er.json();
      setText("k-socket", e.socket);
      setText("k-path", e.request && (e.request.original_path || e.request.path));
      var gw = e.gateway || {};
      if (gw.username) {
        setText("k-user", gw.username + (gw.user_id ? " (" + gw.user_id + ")" : ""));
        setText("k-admin", gw.is_admin === "true" ? "是" : "否");
        $("gateway-hint").textContent = "统一网关";
      } else {
        setText("k-user", "本机调试");
        setText("k-admin", "—");
        $("gateway-hint").textContent = "未经过网关";
      }
    } catch (err) {
      $("gateway-hint").textContent = "读取失败";
    }
  }

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  }

  function renderAuthorized(listEl, authorized, libraries) {
    listEl.textContent = "";
    if (!authorized.length) {
      listEl.appendChild(el("li", "empty",
        "未检测到授权目录。请到飞牛应用中心 → 容颜漫库 → 设置 → 授权目录 授权漫画文件夹，再重启应用。"));
      return;
    }
    var used = {};
    libraries.forEach(function (lib) { used[lib.root_path] = true; });
    authorized.forEach(function (path) {
      var li = el("li", "lib-item");
      li.appendChild(el("span", "path", path));
      var btn = el("button", "btn", used[path] ? "已添加" : "设为库");
      btn.type = "button";
      btn.disabled = !!used[path];
      btn.addEventListener("click", function () { addLibrary(path, btn); });
      li.appendChild(btn);
      listEl.appendChild(li);
    });
  }

  function renderLibraries(listEl, libraries) {
    listEl.textContent = "";
    if (!libraries.length) {
      listEl.appendChild(el("li", "empty", "还没有库，从上面的授权目录里选一个。"));
      return;
    }
    libraries.forEach(function (lib) {
      var li = el("li", "lib-item");
      var label = el("span", "path", lib.name + " · " + lib.root_path);
      li.appendChild(label);

      var renameBtn = el("button", "btn", "重命名");
      renameBtn.type = "button";
      renameBtn.addEventListener("click", function () { startRename(lib, li, label); });
      li.appendChild(renameBtn);

      var scanBtn = el("button", "btn", "扫描");
      scanBtn.type = "button";
      scanBtn.addEventListener("click", function () {
        if (scanBtn.dataset.mode === "cancel") {
          cancelScan(lib.id, scanBtn);
        } else {
          scanLibrary(lib.id, scanBtn);
        }
      });
      li.appendChild(scanBtn);

      var delBtn = el("button", "btn btn-danger", "移除");
      delBtn.type = "button";
      delBtn.addEventListener("click", function () { removeLibrary(lib.id, delBtn); });
      li.appendChild(delBtn);

      listEl.appendChild(li);
    });
  }

  // startRename 把库名切换成行内输入框，保存后重新拉列表。
  function startRename(lib, li, label) {
    if (li.dataset.editing === "1") return;
    li.dataset.editing = "1";
    var box = el("div", "lib-rename");
    var input = el("input", "search");
    input.type = "text";
    input.maxLength = 40;
    input.value = lib.name;
    input.autocomplete = "off";
    var save = el("button", "btn", "保存");
    save.type = "button";
    var cancel = el("button", "btn", "取消");
    cancel.type = "button";
    box.appendChild(input);
    box.appendChild(save);
    box.appendChild(cancel);
    li.replaceChild(box, label);
    input.focus();
    input.select();

    cancel.addEventListener("click", function () { loadLibraries(); });
    var submit = async function () {
      var name = input.value.trim();
      if (!name) {
        $("lib-hint").textContent = "库名称不能为空";
        return;
      }
      save.disabled = true;
      try {
        var res = await fetch("api/libraries/" + lib.id, {
          method: "PATCH",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ name: name })
        });
        if (!res.ok && res.status !== 204) throw new Error(await responseError(res));
        await loadLibraries();
      } catch (err) {
        save.disabled = false;
        $("lib-hint").textContent = "重命名失败：" + err.message;
      }
    };
    save.addEventListener("click", submit);
    input.addEventListener("keydown", function (e) {
      if (e.key === "Enter") {
        e.preventDefault();
        submit();
      } else if (e.key === "Escape") {
        loadLibraries();
      }
    });
  }

  // responseError 读服务端返回的错误文案，读不到就给个兜底。
  async function responseError(res) {
    try {
      var data = await res.json();
      if (data && data.error) return data.error;
    } catch (e) { /* 非 JSON 时用状态码 */ }
    return "HTTP " + res.status;
  }

  async function loadLibraries() {
    var hint = $("lib-hint");
    try {
      var res = await fetch("api/libraries", { cache: "no-store" });
      if (!res.ok) throw new Error("HTTP " + res.status);
      var data = await res.json();
      var libs = data.libraries || [];
      renderAuthorized($("authorized-list"), data.authorized || [], libs);
      renderLibraries($("library-list"), libs);
      hint.textContent = "已添加 " + libs.length + " 个";
    } catch (err) {
      hint.textContent = "读取失败";
    }
  }

  async function addLibrary(path, btn) {
    btn.disabled = true;
    btn.textContent = "添加中…";
    var nameInput = $("lib-name");
    var name = nameInput ? nameInput.value.trim() : "";
    try {
      var res = await fetch("api/libraries", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ path: path, name: name })
      });
      if (!res.ok) {
        throw new Error(await responseError(res));
      }
      if (nameInput) nameInput.value = "";
      await loadLibraries();
    } catch (err) {
      btn.disabled = false;
      btn.textContent = "设为库";
      $("lib-hint").textContent = err.message;
    }
  }

  async function removeLibrary(id, btn) {
    btn.disabled = true;
    try {
      var res = await fetch("api/libraries/" + id, { method: "DELETE" });
      if (!res.ok && res.status !== 204) throw new Error("移除失败");
      await loadLibraries();
    } catch (err) {
      btn.disabled = false;
      $("lib-hint").textContent = err.message;
    }
  }

  function sleep(ms) {
    return new Promise(function (resolve) { setTimeout(resolve, ms); });
  }

  async function scanLibrary(id, btn) {
    var hint = $("lib-hint");
    btn.disabled = true;
    try {
      var res = await fetch("api/libraries/" + id + "/scan", { method: "POST" });
      if (!res.ok) {
        var msg = "启动扫描失败";
        try {
          var j = await res.json();
          if (j && j.error) msg = j.error;
        } catch (e) { /* 忽略 */ }
        throw new Error(msg);
      }
      hint.textContent = "扫描中…";
      // 扫描期间按钮变成「取消」。
      btn.disabled = false;
      btn.dataset.mode = "cancel";
      btn.textContent = "取消";

      for (var i = 0; i < 1800; i++) {
        await sleep(1000);
        var r = await fetch("api/libraries/" + id + "/scan", { cache: "no-store" });
        if (r.status === 204) break;
        if (!r.ok) throw new Error("读取扫描状态失败");
        var job = await r.json();
        if (job.status === "running") {
          hint.textContent = "扫描中 " + job.done + "/" + job.total +
            (job.current ? " · " + job.current : "");
          continue;
        }
        if (job.status === "done") {
          hint.textContent = "扫描完成：共 " + job.total + " 项" + (job.error ? "（" + job.error + "）" : "");
        } else if (job.status === "canceled") {
          hint.textContent = "扫描已取消（已完成 " + job.done + "/" + job.total + "）";
        } else {
          hint.textContent = "扫描结束：" + job.status + (job.error ? " · " + job.error : "");
        }
        break;
      }
    } catch (err) {
      hint.textContent = err.message;
    } finally {
      btn.disabled = false;
      btn.dataset.mode = "";
      btn.textContent = "扫描";
      load();
      loadLibraries();
      loadFailures();
    }
  }

  async function cancelScan(id, btn) {
    btn.disabled = true;
    try {
      var res = await fetch("api/libraries/" + id + "/scan/cancel", { method: "POST" });
      if (!res.ok && res.status !== 202) throw new Error("取消失败");
      $("lib-hint").textContent = "正在取消…";
    } catch (err) {
      $("lib-hint").textContent = err.message;
      btn.disabled = false;
    }
  }

  // 视口诊断：用于排查 WebView 里的留白/缩放问题。
  function reportViewport() {
    var box = $("k-viewport");
    if (!box) return;
    var d = document.documentElement;
    box.textContent = window.innerWidth + "×" + window.innerHeight +
      " · 文档 " + d.scrollWidth + "×" + d.scrollHeight +
      " · dpr " + (window.devicePixelRatio || 1) +
      " · 窗口 " + window.outerWidth + "×" + window.outerHeight;
  }
  window.addEventListener("resize", reportViewport);
  reportViewport();

  async function loadHidden() {
    var hint = $("hidden-hint");
    var list = $("hidden-list");
    if (!hint || !list) return;
    try {
      var res = await fetch("api/series/hidden", { cache: "no-store" });
      if (!res.ok) throw new Error("HTTP " + res.status);
      var data = await res.json();
      var items = data.series || [];
      list.textContent = "";
      if (!items.length) {
        list.appendChild(el("li", "empty", "没有被隐藏的系列。"));
        hint.textContent = "";
        return;
      }
      items.forEach(function (item) {
        var li = el("li", "lib-item");
        li.appendChild(el("span", "path", item.title + (item.writer ? " · " + item.writer : "")));
        var btn = el("button", "btn", "恢复");
        btn.type = "button";
        btn.addEventListener("click", function () { restoreHidden(item.id, btn); });
        li.appendChild(btn);
        list.appendChild(li);
      });
      hint.textContent = "共 " + items.length + " 个";
    } catch (err) {
      hint.textContent = "读取失败";
    }
  }

  async function restoreHidden(id, btn) {
    btn.disabled = true;
    try {
      var res = await fetch("api/series/" + id + "/hidden", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ hidden: false })
      });
      if (!res.ok) throw new Error("HTTP " + res.status);
      await loadHidden();
    } catch (err) {
      btn.disabled = false;
      $("hidden-hint").textContent = "恢复失败：" + err.message;
    }
  }

  // loadFailures 汇总各库最近一次扫描中处理失败的文件（FR-25）。
  async function loadFailures() {
    var hint = $("failure-hint");
    var list = $("failure-list");
    if (!hint || !list) return;
    try {
      var res = await fetch("api/libraries", { cache: "no-store" });
      if (!res.ok) throw new Error("HTTP " + res.status);
      var data = await res.json();
      var libs = data.libraries || [];

      var rows = [];
      for (var i = 0; i < libs.length; i++) {
        var libName = libs[i].name;
        var r = await fetch("api/libraries/" + libs[i].id + "/failures?limit=50", { cache: "no-store" });
        if (!r.ok) continue;
        var payload = await r.json();
        (payload.failures || []).forEach(function (it) {
          rows.push({ lib: libName, path: it.path, reason: it.reason });
        });
      }

      list.textContent = "";
      if (!rows.length) {
        list.appendChild(el("li", "empty", "最近一次扫描没有失败项。"));
        hint.textContent = "";
        return;
      }
      hint.textContent = rows.length + " 项";
      rows.slice(0, 100).forEach(function (row) {
        var li = el("li", "failure-item");
        li.appendChild(el("span", "path", row.path));
        li.appendChild(el("span", "meta", row.lib + " · " + row.reason));
        list.appendChild(li);
      });
      if (rows.length > 100) {
        list.appendChild(el("li", "empty", "还有 " + (rows.length - 100) + " 项未显示"));
      }
    } catch (err) {
      hint.textContent = "读取失败：" + err.message;
    }
  }

  function fmtBytes(n) {
    if (!n) return "0 B";
    if (n < 1024) return n + " B";
    if (n < 1048576) return (n / 1024).toFixed(1) + " KB";
    if (n < 1073741824) return (n / 1048576).toFixed(1) + " MB";
    return (n / 1073741824).toFixed(2) + " GB";
  }

  async function loadCache() {
    var size = $("cache-size");
    if (!size) return;
    try {
      var res = await fetch("api/cache", { cache: "no-store" });
      if (!res.ok) throw new Error("HTTP " + res.status);
      var data = await res.json();
      size.textContent = fmtBytes(data.bytes) + " · " + data.files + " 个文件（上限 " +
        fmtBytes(data.limit_bytes) + "）";
    } catch (err) {
      $("cache-hint").textContent = "读取失败";
    }
  }

  $("cache-clear").addEventListener("click", async function () {
    if (!window.confirm("清空封面与页图缓存？\n\n缓存会自动重建，不影响书架和阅读进度。")) return;
    try {
      var res = await fetch("api/cache/clear", { method: "POST" });
      if (!res.ok) throw new Error("HTTP " + res.status);
      await loadCache();
      $("cache-hint").textContent = "已清理";
      setTimeout(function () { $("cache-hint").textContent = ""; }, 1500);
    } catch (err) {
      $("cache-hint").textContent = "清理失败：" + err.message;
    }
  });

  var scrollBox = $("wrap");
  if (scrollBox) scrollBox.scrollTop = 0;
  load();
  loadLibraries();
  loadHidden();
  loadCache();
  loadFailures();
})();
