(function () {
  "use strict";

  var $ = function (id) { return document.getElementById(id); };

  function el(tag, className, text) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (text !== undefined) node.textContent = text;
    return node;
  }

  function pct(v) {
    if (!v || v <= 0) return "";
    return Math.round(v * 100) + "%";
  }

  // coverBox 生成封面容器；无封面时显示占位文字。
  function coverBox(src) {
    var box = el("div", "cover");
    var img = document.createElement("img");
    img.loading = "lazy";
    img.alt = "";
    img.addEventListener("error", function () {
      img.remove();
      box.classList.add("cover-empty");
      box.textContent = "无封面";
    });
    img.src = src;
    box.appendChild(img);
    return box;
  }

  function progressBar(percent) {
    var bar = el("div", "bar");
    var fill = el("div", "bar-fill");
    fill.style.width = Math.max(0, Math.min(100, Math.round((percent || 0) * 100))) + "%";
    bar.appendChild(fill);
    return bar;
  }

  function renderContinue(items) {
    var section = $("continue-section");
    var list = $("continue-list");
    list.textContent = "";
    if (!items.length) {
      section.hidden = true;
      return;
    }
    section.hidden = false;
    items.forEach(function (item) {
      var card = el("button", "continue-card");
      card.type = "button";
      card.appendChild(coverBox(item.cover));
      var info = el("div", "continue-info");
      info.appendChild(el("p", "continue-title", item.book_title || item.series_title));
      info.appendChild(el("p", "continue-sub", item.series_title + " · 第 " + item.page + " 页"));
      info.appendChild(progressBar(item.percent));
      card.appendChild(info);
      card.addEventListener("click", function () {
        location.href = "./reader.html?book=" + item.book_id;
      });
      list.appendChild(card);
    });
  }

  function renderSeries(items, append) {
    var grid = $("series-grid");
    if (!append) grid.textContent = "";
    items.forEach(function (item) {
      var card = el("button", "series-card");
      card.type = "button";
      card.appendChild(coverBox(item.cover));

      // 卡片右上角两个操作：收藏与移出书架，点击都不会进入系列。
      var remove = el("span", "card-act remove", "✕");
      remove.setAttribute("role", "button");
      remove.setAttribute("aria-label", "移出书架");
      remove.addEventListener("click", function (e) {
        e.preventDefault();
        e.stopPropagation();
        removeFromShelf(item, card);
      });
      card.appendChild(remove);

      var star = el("span", "card-act star" + (item.favorite ? " is-on" : ""), item.favorite ? "★" : "☆");
      star.setAttribute("role", "button");
      star.setAttribute("aria-label", item.favorite ? "取消收藏" : "收藏");
      star.addEventListener("click", function (e) {
        e.preventDefault();
        e.stopPropagation();
        toggleFavorite(item, star, card);
      });
      card.appendChild(star);

      card.appendChild(el("p", "series-title", item.title));
      var meta = item.book_count + " 卷";
      if (item.read_count) meta += " · 已读 " + item.read_count;
      card.appendChild(el("p", "series-meta", meta));
      // 多库且未筛选时标出库名，避免同名系列分不清。
      if (shelf.library === 0 && shelf.libs.length > 1 && item.library_name) {
        card.appendChild(el("p", "series-lib", item.library_name));
      }
      card.addEventListener("click", function () { openSeries(item.id); });
      grid.appendChild(card);
    });
  }

  // paintFavorite 只负责把星星画成目标状态。
  function paintFavorite(star, on) {
    star.textContent = on ? "★" : "☆";
    star.classList.toggle("is-on", on);
    star.setAttribute("aria-label", on ? "取消收藏" : "收藏");
  }

  // toggleFavorite 先改界面再发请求：NAS 往返慢，不能让用户等进度条似的等它。
  // 请求失败或用户连点时，用序号只接受最后一次的结果。
  function toggleFavorite(item, star, card) {
    var next = !item.favorite;
    item.favorite = next;
    paintFavorite(star, next);
    // 在「只看收藏」里取消收藏，卡片应当立刻消失。
    if (shelf.favorite && !next) card.remove();

    var seq = (item.favSeq || 0) + 1;
    item.favSeq = seq;
    fetch("api/series/" + item.id + "/favorite", {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify({ favorite: next })
    }).then(function (res) {
      if (!res.ok) throw new Error("HTTP " + res.status);
    }).catch(function (err) {
      if (item.favSeq !== seq) return;
      item.favorite = !next;
      paintFavorite(star, !next);
      $("shelf-hint").textContent = "收藏失败：" + err.message;
      // 刚才从筛选结果里移掉的卡片要补回来。
      if (shelf.favorite && !next) loadShelf(false);
    });
  }

  // removeFromShelf 把系列从书架移除（只隐藏记录，文件不动，可在设置里恢复）。
  async function removeFromShelf(item, card) {
    try {
      var res = await fetch("api/series/" + item.id + "/hidden", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ hidden: true })
      });
      if (!res.ok) throw new Error("HTTP " + res.status);
      card.remove();
      shelf.total = Math.max(0, shelf.total - 1);
      shelf.offset = Math.max(0, shelf.offset - 1);
      var count = shelf.q ? "找到 " + shelf.total + " 个" : "共 " + shelf.total + " 个系列";
      $("shelf-hint").textContent = "已移出《" + item.title + "》 · " + count;
    } catch (err) {
      $("shelf-hint").textContent = "移除失败：" + err.message;
    }
  }

  // volumeMeta 生成卷行副标题：格式、页数、读过或已读。
  function volumeMeta(book) {
    var meta = book.format ? book.format.toUpperCase() : "";
    if (book.page_count) meta += (meta ? " · " : "") + book.page_count + " 页";
    if (book.read) meta += " · 已读";
    else if (book.page) meta += " · 读到第 " + book.page + " 页";
    return meta;
  }

  // toggleBookRead 先改这一行的显示，再后台保存；失败时回滚。
  async function toggleBookRead(book, act, metaEl, bar) {
    var next = !book.read;
    var prev = { read: book.read, page: book.page, percent: book.percent };

    var paint = function () {
      act.textContent = book.read ? "标为未读" : "标为已读";
      act.classList.toggle("is-read", book.read);
      metaEl.textContent = volumeMeta(book);
      if (bar) bar.firstChild.style.width = Math.round(book.percent * 100) + "%";
    };

    book.read = next;
    book.page = next ? book.page_count : 0;
    book.percent = next ? 1 : 0;
    paint();
    // 书架上的「已读 N」统计跟着变，回到书架时刷新一次。
    shelf.stale = true;

    try {
      var res = await fetch("api/books/" + book.id + "/read", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ read: next })
      });
      if (!res.ok) throw new Error("HTTP " + res.status);
    } catch (err) {
      book.read = prev.read;
      book.page = prev.page;
      book.percent = prev.percent;
      paint();
      $("shelf-hint").textContent = "标记失败：" + err.message;
    }
  }

  async function openSeries(id) {
    var section = $("detail-section");
    var list = $("volume-list");
    shelf.detailId = id;

    try {
      var res = await fetch("api/series/" + id, { cache: "no-store" });
      if (!res.ok) throw new Error("HTTP " + res.status);
      var data = await res.json();
      var books = data.books || [];

      // 单卷系列：点击封面直接进阅读器，不再多一层列表。
      if (books.length === 1) {
        location.href = "./reader.html?book=" + books[0].id;
        return;
      }

      section.hidden = false;
      section.scrollTop = 0;
      list.textContent = "";
      $("detail-title").textContent = data.series.title +
        (data.series.writer ? " · " + data.series.writer : "");

      books.forEach(function (book) {
        var row = el("button", "volume-row");
        row.type = "button";

        var main = el("div", "volume-main");
        var name = book.volume ? book.volume + " · " + book.title : book.title;
        main.appendChild(el("p", "volume-title", name));

        var metaEl = el("p", "volume-meta", volumeMeta(book));
        main.appendChild(metaEl);
        row.appendChild(main);

        var bar = null;
        if (book.percent > 0) {
          bar = progressBar(book.percent);
          row.appendChild(bar);
        }

        // 已读标记也是行内的独立按钮，点了不会进阅读器。
        var act = el("span", "volume-action" + (book.read ? " is-read" : ""), book.read ? "标为未读" : "标为已读");
        act.setAttribute("role", "button");
        act.addEventListener("click", function (e) {
          e.preventDefault();
          e.stopPropagation();
          toggleBookRead(book, act, metaEl, bar);
        });
        row.appendChild(act);

        row.addEventListener("click", function () {
          location.href = "./reader.html?book=" + book.id;
        });
        list.appendChild(row);
      });

      if (!books.length) {
        list.appendChild(el("p", "empty", "这个系列下还没有可读的文件。"));
      }
    } catch (err) {
      section.hidden = false;
      section.scrollTop = 0;
      list.textContent = "";
      $("detail-title").textContent = "读取失败";
      list.appendChild(el("p", "empty", err.message));
    }
  }

  // 详情是浮层，关闭后书架仍停在原来的位置。
  $("detail-back").addEventListener("click", function (e) {
    e.preventDefault();
    $("detail-section").hidden = true;
    // 详情里改过已读状态时，书架上的统计需要刷新。
    if (shelf.stale) loadShelf(false);
  });

  var PAGE_SIZE = 60;
  var shelf = {
    q: "", sort: "recent", offset: 0, total: 0, loading: false, detailId: 0,
    library: 0, libs: [], favorite: false, stale: false
  };

  // 顶部筛选条：库筛选（两个库以上才显示）与收藏筛选。
  function renderChips() {
    var box = $("chips");
    box.textContent = "";
    if (shelf.libs.length >= 2) {
      box.appendChild(chipButton("全部库", 0));
      shelf.libs.forEach(function (lib) {
        box.appendChild(chipButton(lib.name, lib.id));
      });
    }
    var fav = el("button", "chip" + (shelf.favorite ? " is-on" : ""),
      shelf.favorite ? "★ 收藏" : "☆ 收藏");
    fav.type = "button";
    fav.addEventListener("click", function () {
      shelf.favorite = !shelf.favorite;
      renderChips();
      loadShelf(false);
    });
    box.appendChild(fav);
    box.hidden = false;
  }

  function chipButton(text, libraryID) {
    var btn = el("button", "chip" + (shelf.library === libraryID ? " is-on" : ""), text);
    btn.type = "button";
    btn.addEventListener("click", function () {
      if (shelf.library === libraryID) return;
      shelf.library = libraryID;
      renderChips();
      loadShelf(false);
    });
    return btn;
  }

  async function loadLibraryChips() {
    try {
      var res = await fetch("api/libraries", { cache: "no-store" });
      if (!res.ok) return;
      var data = await res.json();
      shelf.libs = data.libraries || [];
      var alive = shelf.libs.some(function (lib) { return lib.id === shelf.library; });
      if (shelf.library !== 0 && !alive) shelf.library = 0;
      renderChips();
    } catch (err) {
      // 拿不到库列表时保持「全部库」，不影响书架本身。
    }
  }

  async function loadShelf(append) {
    if (shelf.loading) return;
    shelf.loading = true;
    var hint = $("shelf-hint");
    var more = $("more");
    if (more) more.disabled = true;

    var params = new URLSearchParams({
      q: shelf.q,
      sort: shelf.sort,
      limit: String(PAGE_SIZE),
      offset: String(append ? shelf.offset : 0)
    });
    if (shelf.library) params.set("library", String(shelf.library));
    if (shelf.favorite) params.set("favorite", "1");

    try {
      var res = await fetch("api/shelf?" + params.toString(), { cache: "no-store" });
      if (!res.ok) throw new Error("HTTP " + res.status);
      var data = await res.json();
      var items = data.series || [];

      if (!append) {
        shelf.offset = 0;
        shelf.stale = false;
        // 继续阅读是跨库的，筛选时先不展示，免得混进不该出现的内容。
        renderContinue(shelf.library || shelf.favorite ? [] : (data.continue || []));
        renderSeries(items, false);
      } else {
        renderSeries(items, true);
      }

      shelf.offset += items.length;
      shelf.total = data.total || 0;

      if (!items.length && !append) {
        hint.textContent = shelf.q ? "没有匹配的系列" : "书架是空的：去「设置」里扫描库目录";
      } else if (shelf.q) {
        hint.textContent = "找到 " + shelf.total + " 个";
      } else {
        hint.textContent = "共 " + shelf.total + " 个系列";
      }

      if (more) {
        more.hidden = shelf.offset >= shelf.total;
        more.disabled = false;
        more.textContent = "加载更多（" + shelf.offset + "/" + shelf.total + "）";
      }
    } catch (err) {
      hint.textContent = "读取失败：" + err.message;
    } finally {
      shelf.loading = false;
    }
  }

  var searchTimer = null;
  $("search").addEventListener("input", function (e) {
    var value = e.target.value.trim();
    if (searchTimer) clearTimeout(searchTimer);
    // 输入停顿后再查，避免每敲一个字都打一次请求。
    searchTimer = setTimeout(function () {
      shelf.q = value;
      loadShelf(false);
    }, 300);
  });

  $("sort").addEventListener("change", function (e) {
    shelf.sort = e.target.value;
    loadShelf(false);
  });

  // 从书架移除：只隐藏记录，绝不改动原始文件。
  $("detail-hide").addEventListener("click", async function () {
    if (!shelf.detailId) return;
    if (!window.confirm("从书架移除这个系列？\n\n原始文件不会被删除，之后可在「设置 → 已隐藏的系列」里恢复。")) return;
    try {
      var res = await fetch("api/series/" + shelf.detailId + "/hidden", {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ hidden: true })
      });
      if (!res.ok) throw new Error("HTTP " + res.status);
      $("detail-section").hidden = true;
      var wrap = $("wrap");
      if (wrap) wrap.scrollTo({ top: 0, behavior: "smooth" });
      loadShelf(false);
    } catch (err) {
      $("shelf-hint").textContent = "移除失败：" + err.message;
    }
  });

  $("more").addEventListener("click", function () {
    loadShelf(true);
  });

  // 部分 WebView 会保留上次的滚动位置，复位我们自己的滚动容器即可。
  var wrap = $("wrap");
  if (wrap) wrap.scrollTop = 0;
  loadLibraryChips();
  loadShelf(false);
})();
