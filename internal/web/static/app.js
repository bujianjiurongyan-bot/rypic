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

  load();
})();
