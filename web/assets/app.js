/* Part-Load Booking & To-Pay Freight Register: the local interface.
 *
 * Every rule and every total lives in the Go package behind /api. This file
 * sends what was typed, as typed, and draws the answers. Amounts are parsed by
 * the server, so there is one parser and it is the tested one.
 *
 * Everything is built with createElement and textContent: a party's name is
 * whatever was typed and goes into the page as text, never as markup. */
(function () {
  "use strict";

  function byId(id) { return document.getElementById(id); }
  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }
  function clear(n) { while (n.firstChild) n.removeChild(n.firstChild); }
  function flash(msg, level) {
    var b = byId("flash");
    b.textContent = msg || "";
    if (level) b.setAttribute("data-level", level); else b.removeAttribute("data-level");
    b.hidden = !msg;
    if (msg) b.scrollIntoView({ block: "nearest" });
  }
  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }
  function api(method, path, body) {
    var opt = { method: method, headers: {} };
    if (body !== undefined) { opt.headers["Content-Type"] = "application/json"; opt.body = JSON.stringify(body); }
    return fetch(path, opt).then(function (r) {
      return r.json().then(function (p) {
        if (!r.ok) throw new Error((p && p.error) || ("the tool answered " + r.status));
        return p;
      });
    });
  }
  function qs(o) {
    return "?" + Object.keys(o).map(function (k) { return encodeURIComponent(k) + "=" + encodeURIComponent(o[k] || ""); }).join("&");
  }

  /* ---------- formatting (display only; the server holds the numbers) ---------- */

  function group(d) {
    if (d.length <= 3) return d;
    var head = d.slice(0, -3), tail = d.slice(-3), parts = [];
    while (head.length > 2) { parts.unshift(head.slice(-2)); head = head.slice(0, -2); }
    if (head) parts.unshift(head);
    return parts.join(",") + "," + tail;
  }
  function rupees(p) {
    var neg = p < 0; if (neg) p = -p;
    var s = "₹" + group(String(Math.floor(p / 100))) + "." + String(p % 100).padStart(2, "0");
    return neg ? "-" + s : s;
  }
  function kg(g) {
    var f = String(g % 1000).padStart(3, "0").replace(/0+$/, "");
    return group(String(Math.floor(g / 1000))) + (f ? "." + f : "") + " kg";
  }
  function plainKg(g) { var f = String(g % 1000).padStart(3, "0").replace(/0+$/, ""); return Math.floor(g / 1000) + (f ? "." + f : ""); }
  function plainRupees(p) { return Math.floor(p / 100) + "." + String(p % 100).padStart(2, "0"); }

  var STATUS = {
    "booked": ["In booking godown", ""], "loaded": ["Loaded, not left", ""], "in-transit": ["In transit", "amber"],
    "arrived": ["At destination", "amber"], "delivered": ["Delivered", "green"], "cancelled": ["Cancelled", ""]
  };
  function chip(status) { var s = STATUS[status] || [status, ""]; return el("span", "chip " + s[1], s[0]); }
  function modeText(m) { return m === "topay" ? "To pay" : "Paid"; }

  function td(tr, label, content, cls) {
    var c = el("td", cls || "");
    c.setAttribute("data-label", label);
    if (content instanceof Node) c.appendChild(content); else c.textContent = content === undefined ? "" : String(content);
    tr.appendChild(c);
    return c;
  }
  function stack(lines) {
    var f = document.createDocumentFragment();
    lines.forEach(function (l, i) { if (l) f.appendChild(i === 0 ? el("span", "", l) : el("span", "sub2", l)); });
    return f;
  }
  function flagList(flags) {
    var ul = el("ul", "flags");
    (flags || []).forEach(function (f) { ul.appendChild(el("li", "", f)); });
    return ul;
  }
  function counts(items) {
    var box = el("div", "counts");
    items.forEach(function (it) {
      var c = el("div", "c " + (it[2] || ""));
      c.appendChild(el("div", "n", it[1]));
      c.appendChild(el("div", "l", it[0]));
      box.appendChild(c);
    });
    return box;
  }
  function table(headers, rows) {
    var wrap = el("div", "tablewrap"); wrap.tabIndex = 0;
    var t = el("table", "breakdown stack"), head = el("thead"), hr = el("tr");
    headers.forEach(function (h) { hr.appendChild(el("th", /^(Articles|Weight|Freight|Due|Collected|Outstanding|Days|To pay|Paid|Counted in|Amount)/.test(h) ? "num" : "", h)); });
    head.appendChild(hr); t.appendChild(head);
    var body = el("tbody"); rows.forEach(function (r) { body.appendChild(r); }); t.appendChild(body);
    wrap.appendChild(t);
    return wrap;
  }

  /* ---------- state ---------- */

  var state = null, today = "", openCN = "";

  function branchName(code) {
    var b = (state.branches || []).filter(function (x) { return x.code === code; })[0];
    return b ? b.name : code;
  }
  function fillSelect(sel, withAll, allLabel) {
    var was = sel.value;
    clear(sel);
    if (withAll) { var o = el("option", "", allLabel); o.value = ""; sel.appendChild(o); }
    state.branches.forEach(function (b) { var o = el("option", "", b.code + " · " + b.name); o.value = b.code; sel.appendChild(o); });
    if (was && Array.prototype.some.call(sel.options, function (o) { return o.value === was; })) sel.value = was;
  }

  // "Today" is taken from the server at every refresh. A date field still
  // holding the old today (a page left open overnight) moves to the new one.
  function setToday(next) {
    var old = today;
    today = next;
    Array.prototype.forEach.call(document.querySelectorAll("input[type=date]"), function (i) {
      i.max = next;
      if (i.id === "r-from" || i.id === "r-to") return;
      if (!i.value || i.value === old) i.value = next;
    });
    if (!byId("r-from").value) byId("r-from").value = next.slice(0, 8) + "01";
    if (!byId("r-to").value || byId("r-to").value === old) byId("r-to").value = next;
  }

  function load() {
    return api("GET", "api/state").then(function (s) {
      state = s;
      setToday(s.today);
      renderHealth(s.health);
      ["b-origin", "b-dest", "t-from", "t-to", "cor-dest", "r-branch"].forEach(function (id) { fillSelect(byId(id), false); });
      fillSelect(byId("c-branch"), true, "Every branch");
      fillSelect(byId("o-branch"), true, "Every branch");
      if (byId("b-dest").value === byId("b-origin").value && state.branches.length > 1) byId("b-dest").selectedIndex = byId("b-origin").selectedIndex === 0 ? 1 : 0;
      if (byId("t-to").value === byId("t-from").value && state.branches.length > 1) byId("t-to").selectedIndex = byId("t-from").selectedIndex === 0 ? 1 : 0;
      byId("book-nobranch").hidden = state.branches.length >= 2;
      byId("data-file").textContent = s.dataFile;
      renderCons();
      renderTripPick();
      renderBranches();
      return s;
    }).catch(fail);
  }

  function renderHealth(h) {
    var box = byId("health");
    clear(box);
    var bad = [];
    if (!h.chain.ok) bad.push("The book fails its integrity check: " + h.chain.reason + ". Something changed the data file outside this tool.");
    if (h.replayError) bad.push("The book does not replay cleanly: " + h.replayError + ".");
    if (!bad.length) { box.hidden = true; return; }
    box.appendChild(el("strong", "", "Do not rely on any figure on this page. "));
    box.appendChild(document.createTextNode(bad.join(" ") + " Nothing more can be recorded and nothing can be exported until the file is restored from your backup copy."));
    box.hidden = false;
  }

  /* ---------- book ---------- */

  function bookingFrom(prefix) {
    var v = function (id) { return byId(prefix + id).value; };
    return {
      origin: prefix === "b-" ? v("origin") : "", destination: v("dest"),
      lrNo: v("lr"), consignor: v("consignor"), consignee: v("consignee"), goods: v("goods"),
      packing: prefix === "b-" ? v("packing") : "", articles: parseInt(v("articles"), 10) || 0,
      weight: v("weight"), mode: v("mode"), freight: v("freight"), declared: prefix === "b-" ? v("declared") : ""
    };
  }

  byId("book-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    api("POST", "api/entry", { kind: "book", on: byId("b-on").value, booking: bookingFrom("b-") }).then(function (e) {
      var b = e.booking;
      flash("Booked " + e.cn + ": " + b.articles + " articles, " + kg(b.weightG) + ", " + rupees(b.freightP) + " " + (b.mode === "topay" ? "to collect at " + branchName(b.destination) : "paid at booking") + ".", "ok");
      ["lr", "consignor", "consignee", "goods", "packing", "articles", "weight", "freight", "declared"].forEach(function (k) { byId("b-" + k).value = ""; });
      byId("b-mode").value = "";
      return load();
    }).catch(fail);
  });

  byId("book-form").addEventListener("reset", function () { setTimeout(function () { byId("b-on").value = today; }, 0); });

  /* ---------- consignments ---------- */

  function renderCons() {
    var branch = byId("c-branch").value, status = byId("c-status").value, find = byId("c-find").value.trim().toLowerCase();
    var rows = state.consignments.filter(function (c) {
      var b = c.booking;
      if (branch && b.origin !== branch && b.destination !== branch) return false;
      if (status && c.status !== status) return false;
      if (find && [c.cn, b.lrNo, b.consignor, b.consignee, b.goods].join(" ").toLowerCase().indexOf(find) < 0) return false;
      return true;
    }).reverse();
    var body = byId("c-table").tBodies[0];
    clear(body);
    rows.forEach(function (c) {
      var b = c.booking, tr = el("tr", c.cn === openCN ? "sel" : "");
      td(tr, "Booking", stack([c.cn, b.lrNo ? "LR " + b.lrNo : "", c.bookedOn, c.corrections.length ? "corrected" : ""]), "mono");
      td(tr, "Route", b.origin + " → " + b.destination);
      td(tr, "Parties", stack([b.consignor, "to " + b.consignee]));
      td(tr, "Articles", stack([String(b.articles), kg(b.weightG)]), "num");
      var st = td(tr, "Status", chip(c.status));
      if (c.trip) st.appendChild(el("span", "sub2", c.trip));
      td(tr, "Freight", stack([rupees(b.freightP), modeText(b.mode)]), "num");
      td(tr, "To collect", c.dueP ? rupees(c.outstandingP) : "–", "num");
      var btn = el("button", "small", "Open"); btn.type = "button";
      btn.setAttribute("aria-label", "Open " + c.cn);
      btn.addEventListener("click", function () { showDetail(c.cn); });
      td(tr, "", btn);
      body.appendChild(tr);
    });
    var empty = byId("c-empty");
    empty.hidden = rows.length > 0;
    empty.textContent = state.consignments.length ? "No consignment matches these filters (" + state.consignments.length + " in the book)." : "Nothing booked yet.";
    if (openCN) showDetail(openCN, true);
  }
  ["c-branch", "c-status"].forEach(function (id) { byId(id).addEventListener("change", renderCons); });
  byId("c-find").addEventListener("input", renderCons);

  function fact(dl, k, v) { var d = el("div"); d.appendChild(el("dt", "", k)); d.appendChild(el("dd", "", v)); dl.appendChild(d); }

  var KIND = { book: "Booked", correct: "Corrected", cancel: "Cancelled", trip: "Trip opened", load: "Loaded", unload: "Taken off the truck",
    dispatch: "Dispatched", arrive: "Arrived", deliver: "Delivered", collect: "Collected", branch: "Branch added" };

  function showDetail(cn, quiet) {
    var c = state.consignments.filter(function (x) { return x.cn === cn; })[0];
    if (!c) return;
    openCN = cn;
    var b = c.booking, box = byId("detail");
    box.hidden = false;
    byId("d-title").textContent = c.cn + " · " + b.origin + " → " + b.destination + " · " + (STATUS[c.status] || [c.status])[0];
    var facts = byId("d-facts"); clear(facts);
    var dl = el("dl", "facts");
    fact(dl, "Consignor", b.consignor); fact(dl, "Consignee", b.consignee);
    fact(dl, "Goods", (b.goods || "–") + (b.packing ? " · " + b.packing : ""));
    fact(dl, "Articles · weight", b.articles + " · " + kg(b.weightG));
    fact(dl, "Freight", rupees(b.freightP) + " " + modeText(b.mode).toLowerCase());
    fact(dl, "Declared value", b.declaredP ? rupees(b.declaredP) : "not declared");
    if (c.dueP) { fact(dl, "Collected at " + b.destination, rupees(c.collectedP)); fact(dl, "Still to collect", rupees(c.outstandingP)); }
    if (c.arrivedOn) fact(dl, "Counted in", c.received + " of " + b.articles);
    if (c.deliveredOn) fact(dl, "Delivered", c.delivered + " to " + c.receiver + " on " + c.deliveredOn);
    fact(dl, "Recorded by this tool", c.recordedAt.replace("T", " ").slice(0, 16));
    facts.appendChild(dl);
    if (c.releasedUnpaid) facts.appendChild(el("p", "badline", "Delivered with freight still owed: " + c.releaseNote));
    if (c.short > 0) facts.appendChild(el("p", "badline", c.short + " article(s) did not come off the truck."));
    if (c.outstandingP < 0) facts.appendChild(el("p", "badline", "Collected " + rupees(-c.outstandingP) + " more than is now due. Refund it, or correct the freight."));
    if (c.corrections.length) facts.appendChild(el("p", "warnline", "Corrected " + c.corrections.length + " time(s). As first booked: " + rupees(c.original.freightP) + " " + modeText(c.original.mode).toLowerCase() + ", " + c.original.articles + " articles, " + kg(c.original.weightG) + "."));

    api("GET", "api/log").then(function (lg) {
      var hist = byId("d-history"); clear(hist);
      var ul = el("ul", "history");
      lg.entries.filter(function (e) { return e.cn === cn || (e.trip && e.trip === c.trip && (e.kind === "dispatch" || e.kind === "arrive")); }).forEach(function (e) {
        var t = "#" + e.seq + " · " + e.on + " · " + (KIND[e.kind] || e.kind);
        if (e.kind === "collect") t += " " + rupees(e.amountP);
        if (e.kind === "correct" && e.booking) t += ": now " + rupees(e.booking.freightP) + ", " + e.booking.articles + " articles";
        if (e.trip && e.kind !== "book") t += " · " + e.trip;
        if (e.note) t += " · " + e.note;
        t += " (recorded " + e.recordedAt.slice(0, 10) + ")";
        ul.appendChild(el("li", "", t));
      });
      hist.appendChild(el("h4", "", "History"));
      hist.appendChild(ul);
    }).catch(fail);

    var canCollect = b.mode === "topay" && (c.status === "arrived" || c.status === "delivered") && c.outstandingP > 0;
    byId("f-collect").hidden = !canCollect;
    if (canCollect && !quiet) byId("col-amount").value = plainRupees(c.outstandingP);
    var canDeliver = c.status === "arrived" && c.received > 0;
    byId("f-deliver").hidden = !canDeliver;
    if (canDeliver) {
      byId("del-articles").max = c.received;
      if (!quiet) byId("del-articles").value = c.received;
      byId("del-credit").hidden = !(c.outstandingP > 0);
      byId("del-owed").textContent = rupees(c.outstandingP) + " of to-pay freight is still owed. Collect it above first, or release on credit with a reason. A release stays on the outstanding register until the money is collected.";
    }
    byId("f-correct").hidden = c.status === "cancelled";
    if (!quiet) {
      byId("cor-dest").value = b.destination; byId("cor-mode").value = b.mode;
      byId("cor-consignor").value = b.consignor; byId("cor-consignee").value = b.consignee;
      byId("cor-goods").value = b.goods; byId("cor-lr").value = b.lrNo;
      byId("cor-articles").value = b.articles; byId("cor-weight").value = plainKg(b.weightG);
      byId("cor-freight").value = plainRupees(b.freightP); byId("cor-note").value = "";
    }
    var fixed = c.status !== "booked";
    byId("cor-dest").disabled = fixed; byId("cor-mode").disabled = fixed;
    byId("f-cancel").hidden = c.status !== "booked";
    if (!quiet) box.scrollIntoView({ block: "start" });
  }

  function post(body, okMsg) {
    return api("POST", "api/entry", body).then(function (e) { flash(okMsg(e), "ok"); return load(); }).catch(fail);
  }

  byId("f-collect").addEventListener("submit", function (ev) {
    ev.preventDefault();
    post({ kind: "collect", cn: openCN, on: byId("col-on").value, amount: byId("col-amount").value, note: byId("col-note").value },
      function (e) { byId("col-note").value = ""; return "Collected " + rupees(e.amountP) + " on " + e.cn + "."; });
  });
  byId("f-deliver").addEventListener("submit", function (ev) {
    ev.preventDefault();
    post({ kind: "deliver", cn: openCN, on: byId("del-on").value, articles: parseInt(byId("del-articles").value, 10) || 0,
      receiver: byId("del-receiver").value, releaseUnpaid: byId("del-release").checked, note: byId("del-note").value },
      function (e) {
        byId("del-receiver").value = ""; byId("del-note").value = ""; byId("del-release").checked = false;
        return "Delivered " + e.cn + (e.releaseUnpaid ? " ON CREDIT: the freight stays on the outstanding register." : ".");
      });
  });
  byId("f-correct").addEventListener("submit", function (ev) {
    ev.preventDefault();
    var c = state.consignments.filter(function (x) { return x.cn === openCN; })[0];
    var bk = bookingFrom("cor-");
    bk.origin = c.booking.origin; bk.packing = c.booking.packing; bk.declared = c.booking.declaredP ? plainRupees(c.booking.declaredP) : "";
    post({ kind: "correct", cn: openCN, on: byId("cor-on").value, booking: bk, note: byId("cor-note").value },
      function (e) { return "Correction recorded on " + e.cn + ". The original stays in the book."; });
  });
  byId("f-cancel").addEventListener("submit", function (ev) {
    ev.preventDefault();
    post({ kind: "cancel", cn: openCN, on: byId("can-on").value, note: byId("can-note").value },
      function (e) { byId("can-note").value = ""; return e.cn + " cancelled."; });
  });

  /* ---------- trips ---------- */

  function renderTripPick() {
    var sel = byId("t-pick"), was = sel.value;
    clear(sel);
    var none = el("option", "", state.trips.length ? "Choose a trip…" : "No trips yet"); none.value = ""; sel.appendChild(none);
    state.trips.slice().reverse().forEach(function (t) {
      var st = t.arrivedOn ? "arrived" : t.dispatchedOn ? "in transit" : "open";
      var o = el("option", "", t.no + " · " + t.info.from + " → " + t.info.to + " · " + t.info.vehicle + " · " + st); o.value = t.no; sel.appendChild(o);
    });
    if (was) sel.value = was;
    if (!sel.value && state.trips.length) sel.selectedIndex = 1;
    renderSheet();
  }
  byId("t-pick").addEventListener("change", renderSheet);

  byId("trip-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    api("POST", "api/entry", { kind: "trip", on: byId("t-on").value, tripInfo: { from: byId("t-from").value, to: byId("t-to").value, vehicle: byId("t-vehicle").value, driver: byId("t-driver").value } })
      .then(function (e) {
        flash("Trip " + e.trip + " opened. Load consignments onto it below.", "ok");
        byId("t-vehicle").value = ""; byId("t-driver").value = "";
        return load().then(function () { byId("t-pick").value = e.trip; renderSheet(); });
      }).catch(fail);
  });

  function renderSheet() {
    var no = byId("t-pick").value, box = byId("sheet"), acts = byId("sheet-actions");
    clear(box); clear(acts);
    if (!no) { box.appendChild(el("p", "empty", state.trips.length ? "Choose a trip to see its loading sheet." : "Open a trip above to build a loading sheet.")); return; }
    api("GET", "api/sheet" + qs({ trip: no })).then(function (res) {
      var s = res.sheet, t = s.trip, arrived = s.status === "arrived";
      var head = el("div", "sheet-head");
      head.appendChild(el("h3", "", "Loading sheet · trip challan " + t.no));
      head.appendChild(el("p", "", t.info.from + " " + s.fromName + " → " + t.info.to + " " + s.toName + " · vehicle " + t.info.vehicle + (t.info.driver ? " · driver " + t.info.driver : "")));
      head.appendChild(el("p", "", "Opened " + t.openedOn + (t.dispatchedOn ? " · dispatched " + t.dispatchedOn : " · not yet dispatched") + (t.arrivedOn ? " · arrived " + t.arrivedOn : "")));
      head.appendChild(el("p", "layout-note", "This tool's own working layout. It is not the goods receipt or goods forwarding note prescribed under the Carriage by Road Act, 2007 and its rules."));
      box.appendChild(head);
      var items = [["Consignments", String(s.rows.length)], ["Articles", String(s.articles)], ["Weight", kg(s.weightG)],
        ["To collect at " + t.info.to, rupees(s.toPayP), "amber"], ["Paid at booking", rupees(s.paidP)]];
      if (arrived) items.push(["Counted in", s.received + " of " + s.articles, s.shortRows ? "red" : "green"]);
      box.appendChild(counts(items));
      if (s.correctedRows) box.appendChild(el("p", "warnline", s.correctedRows + " consignment(s) on this sheet were corrected after the truck left. The sheet shows the corrected particulars; the paper challan shows what is written under \"At dispatch\"."));
      var rows = s.rows.map(function (r) {
        var tr = el("tr");
        var was = r.atDispatch ? "Corrected after dispatch. At dispatch: " + r.atDispatch.articles + " articles, " + kg(r.atDispatch.weightG) + ", " + rupees(r.atDispatch.freightP) + (r.atDispatch.consignee !== r.consignee ? ", to " + r.atDispatch.consignee : "") : "";
        td(tr, "Booking", stack([r.cn, r.lrNo ? "LR " + r.lrNo : "", was]), "mono");
        td(tr, "Parties", stack([r.consignor, "to " + r.consignee]));
        td(tr, "Goods", stack([r.goods || "–", r.packing]));
        td(tr, "Articles", String(r.articles), "num");
        td(tr, "Weight", kg(r.weightG), "num");
        td(tr, "To pay", r.toPayP ? rupees(r.toPayP) : "–", "num");
        td(tr, "Paid", r.paidP ? rupees(r.paidP) : "–", "num");
        if (arrived) td(tr, "Counted in", r.received + (r.short ? " (" + r.short + " short)" : ""), "num");
        if (s.status === "open") {
          var u = el("button", "small", "Take off"); u.type = "button"; u.setAttribute("aria-label", "Take " + r.cn + " off the truck");
          u.addEventListener("click", function () { post({ kind: "unload", trip: no, cn: r.cn, on: today }, function () { return r.cn + " taken off " + no + "."; }); });
          td(tr, "", u);
        }
        if (s.status === "in-transit") {
          var inp = el("input", "count-in"); inp.type = "number"; inp.min = 0; inp.max = r.articles; inp.placeholder = "of " + r.articles; // empty: a count is typed, never assumed
          inp.setAttribute("data-cn", r.cn); inp.setAttribute("aria-label", "Articles of " + r.cn + " counted in");
          td(tr, "Counted in", inp);
        }
        return tr;
      });
      var hdr = ["Booking", "Parties", "Goods", "Articles", "Weight", "To pay", "Paid"];
      if (arrived || s.status === "in-transit") hdr.push("Counted in");
      if (s.status === "open") hdr.push("");
      if (rows.length) box.appendChild(table(hdr, rows)); else box.appendChild(el("p", "empty", "Nothing loaded yet."));
      var print = el("button", "btn ghost", "Print the loading sheet"); print.type = "button";
      print.addEventListener("click", function () { window.print(); });
      if (s.status === "open") tripOpenActions(acts, t);
      if (s.status === "in-transit") tripArriveActions(acts, t);
      var pr = el("div", "btnrow"); pr.appendChild(print); acts.appendChild(pr);
    }).catch(fail);
  }

  function dateField(parent, id, label) {
    var f = el("div", "field"), l = el("label", "", label), w = el("div", "inp"), i = el("input");
    l.htmlFor = id; i.type = "date"; i.id = id; i.value = today; i.max = today; i.required = true;
    w.appendChild(i); f.appendChild(l); f.appendChild(w); parent.appendChild(f);
    return i;
  }

  function tripOpenActions(acts, t) {
    var waiting = state.consignments.filter(function (c) { return c.status === "booked" && c.booking.origin === t.info.from && c.booking.destination === t.info.to; });
    acts.appendChild(el("h3", "sub", "In the " + t.info.from + " godown for " + t.info.to + " (" + waiting.length + ")"));
    if (!waiting.length) acts.appendChild(el("p", "empty", "Nothing booked " + t.info.from + " → " + t.info.to + " is waiting to be loaded."));
    else {
      var loadOn = dateField(acts, "load-on", "Loading date");
      acts.appendChild(table(["Booking", "Parties", "Articles", "Freight", ""], waiting.map(function (c) {
        var tr = el("tr"), b = c.booking;
        td(tr, "Booking", stack([c.cn, c.bookedOn]), "mono");
        td(tr, "Parties", stack([b.consignor, "to " + b.consignee]));
        td(tr, "Articles", stack([String(b.articles), kg(b.weightG)]), "num");
        td(tr, "Freight", stack([rupees(b.freightP), modeText(b.mode)]), "num");
        var btn = el("button", "small", "Load"); btn.type = "button"; btn.setAttribute("aria-label", "Load " + c.cn);
        btn.addEventListener("click", function () { post({ kind: "load", trip: t.no, cn: c.cn, on: loadOn.value }, function () { return c.cn + " loaded on " + t.no + "."; }); });
        td(tr, "", btn);
        return tr;
      })));
    }
    if (t.cns.length) {
      acts.appendChild(el("h3", "sub", "Dispatch"));
      var on = dateField(acts, "dispatch-on", "Truck left on");
      var row = el("div", "btnrow"), go = el("button", "btn primary", "Dispatch: fix this loading sheet"); go.type = "button";
      go.addEventListener("click", function () { post({ kind: "dispatch", trip: t.no, on: on.value }, function () { return t.no + " dispatched. Nothing can now be loaded onto it or taken off it."; }); });
      row.appendChild(go); acts.appendChild(row);
    }
  }

  function tripArriveActions(acts, t) {
    acts.appendChild(el("h3", "sub", "Arrival at " + t.info.to));
    acts.appendChild(el("p", "hint", "Count the articles of each consignment as they come off the truck and type each count in the table above. A shortfall is named on the sheet and in the registers."));
    var on = dateField(acts, "arrive-on", "Arrived on");
    var row = el("div", "btnrow"), go = el("button", "btn primary", "Record the arrival"); go.type = "button";
    go.addEventListener("click", function () {
      var inputs = document.querySelectorAll("#sheet input.count-in");
      if (Array.prototype.some.call(inputs, function (i) { return i.value === ""; })) { fail(new Error("Type the number of articles counted in for every consignment, 0 if none came off the truck.")); return; }
      var received = Array.prototype.map.call(inputs, function (i) {
        return { cn: i.getAttribute("data-cn"), articles: parseInt(i.value, 10) };
      });
      post({ kind: "arrive", trip: t.no, on: on.value, received: received }, function () { return t.no + " arrived. Its consignments are now in the " + t.info.to + " godown."; });
    });
    row.appendChild(go); acts.appendChild(row);
  }

  /* ---------- outstanding ---------- */

  var WHERE = {
    "released-unpaid": "Delivered, freight still owed",
    "at-destination": "In the destination godown: collect before delivery",
    "not-yet-arrived": "Not yet arrived: booked, loaded or on the road"
  };

  function outRows(list) {
    return list.map(function (r) {
      var tr = el("tr");
      td(tr, "Booking", stack([r.cn, r.lrNo ? "LR " + r.lrNo : "", r.trip]), "mono");
      td(tr, "Route", r.origin + " → " + r.destination);
      var p = td(tr, "Consignee", stack([r.consignee, "from " + r.consignor]));
      if (r.flags.length) p.appendChild(flagList(r.flags));
      td(tr, "Days", String(r.daysWaiting), "num");
      td(tr, "Due", rupees(r.dueP), "num");
      td(tr, "Collected", rupees(r.collectedP), "num");
      td(tr, "Outstanding", rupees(r.outstandingP), "num");
      return tr;
    });
  }

  function renderOut() {
    var branch = byId("o-branch").value;
    byId("o-csv").href = "api/outstanding.csv" + qs({ branch: branch });
    api("GET", "api/outstanding" + qs({ branch: branch })).then(function (res) {
      var o = res.report, box = byId("o-body");
      clear(box);
      var rel = 0, god = 0, road = 0;
      o.branches.forEach(function (b) { rel += b.releasedP; god += b.godownP; road += b.onTheRoadP; });
      box.appendChild(counts([["Outstanding as of " + o.asOf, rupees(o.outstandingP), o.outstandingP ? "amber" : "green"],
        ["Delivered, still owed", rupees(rel), rel ? "red" : ""], ["In destination godown", rupees(god)], ["Not yet arrived", rupees(road)]]));
      box.appendChild(el("p", "hint", "Checked " + o.checked + " live to-pay consignment(s)" + (branch ? " for " + branch : "") + ": " + o.paidInFull + " collected in full, " + o.rows.length + " with freight outstanding" + (o.over.length ? ", " + o.over.length + " collected more than due" : "") + ". Paid bookings and cancelled bookings are not in this register."));
      if (!o.rows.length && !o.over.length) {
        box.appendChild(el("p", "empty", o.checked ? "Every to-pay consignment in this book" + (branch ? " for " + branch : "") + " has been collected in full." : "No to-pay consignment is in this book" + (branch ? " for " + branch : "") + " yet, so there is nothing to collect. This is not a finding that nothing is owed elsewhere."));
      }
      var hdr = ["Booking", "Route", "Consignee", "Days", "Due", "Collected", "Outstanding"];
      var groups = el("div", "groups");
      ["released-unpaid", "at-destination", "not-yet-arrived"].forEach(function (w) {
        var list = o.rows.filter(function (r) { return r.where === w; });
        if (!list.length) return;
        groups.appendChild(el("h3", "", WHERE[w] + " (" + list.length + ")"));
        groups.appendChild(table(hdr, outRows(list)));
      });
      if (o.over.length) {
        groups.appendChild(el("h3", "", "Collected more than is now due (" + o.over.length + ")"));
        groups.appendChild(table(hdr, outRows(o.over)));
      }
      box.appendChild(groups);
      if (!branch && o.branches.length) {
        box.appendChild(el("h3", "sub", "By destination branch"));
        box.appendChild(table(["Branch", "Consignments", "Outstanding", "Delivered, still owed", "In godown", "Not yet arrived"], o.branches.map(function (b) {
          var tr = el("tr");
          td(tr, "Branch", b.branch + " · " + b.name);
          td(tr, "Consignments", String(b.count), "num");
          td(tr, "Outstanding", rupees(b.outstandingP), "num");
          td(tr, "Delivered, still owed", rupees(b.releasedP), "num");
          td(tr, "In godown", rupees(b.godownP), "num");
          td(tr, "Not yet arrived", rupees(b.onTheRoadP), "num");
          return tr;
        })));
      }
    }).catch(fail);
  }
  byId("o-branch").addEventListener("change", renderOut);
  byId("o-print").addEventListener("click", function () { window.print(); });

  /* ---------- branch register ---------- */

  function renderReg() {
    var p = { branch: byId("r-branch").value, from: byId("r-from").value, to: byId("r-to").value };
    byId("r-csv").href = "api/register.csv" + qs(p);
    var box = byId("r-body");
    clear(box);
    if (!p.branch) { box.appendChild(el("p", "empty", "Add a branch first.")); return; }
    api("GET", "api/register" + qs(p)).then(function (res) {
      var r = res.report;
      box.appendChild(el("h3", "sub", r.branch + " · " + r.name + " · booked " + r.from + " to " + r.to));
      box.appendChild(counts([["Bookings", String(r.bookings)], ["Articles", String(r.articles)], ["Weight", kg(r.weightG)],
        ["Paid freight taken here", rupees(r.paidP)], ["To-pay freight raised", rupees(r.toPayP)],
        ["To-pay collected here", rupees(r.collectedP)], ["To-pay due here today", rupees(r.outstandingP), r.outstandingP ? "amber" : ""]]));
      if (r.cancelled) box.appendChild(el("p", "hint", r.cancelled + " cancelled booking(s), " + rupees(r.cancelledP) + " of freight, are listed but not counted in the totals."));
      box.appendChild(el("p", "hint", "Each booking is shown as last corrected; a corrected one is marked. 'To-pay collected here' is freight this branch took in as a destination, dated in the period. 'Due here today' is everything still to collect at this branch, whatever its booking date."));
      if (!r.rows.length) box.appendChild(el("p", "empty", "No booking at " + r.branch + " is dated in this period."));
      else box.appendChild(table(["Booking", "To", "Parties", "Articles", "Weight", "Freight", "Status"], r.rows.map(function (x) {
        var tr = el("tr");
        td(tr, "Booking", stack([x.cn, x.bookedOn, x.lrNo ? "LR " + x.lrNo : "", x.corrected ? "corrected" : ""]), "mono");
        td(tr, "To", x.destination);
        var pc = td(tr, "Parties", stack([x.consignor, "to " + x.consignee, x.goods]));
        if (x.flags.length) pc.appendChild(flagList(x.flags));
        td(tr, "Articles", String(x.articles), "num");
        td(tr, "Weight", kg(x.weightG), "num");
        td(tr, "Freight", stack([rupees(x.freightP), modeText(x.mode)]), "num");
        td(tr, "Status", chip(x.status));
        return tr;
      })));
      if (r.collected.length) {
        box.appendChild(el("h3", "sub", "To-pay collected at " + r.branch + " in the period"));
        box.appendChild(table(["Booking", "On", "Consignee", "Amount"], r.collected.map(function (c) {
          var tr = el("tr");
          td(tr, "Booking", stack([c.cn, "from " + c.origin]), "mono");
          td(tr, "On", c.on);
          td(tr, "Consignee", stack([c.consignee, c.note]));
          td(tr, "Amount", rupees(c.amountP), "num");
          return tr;
        })));
      }
    }).catch(fail);
  }
  byId("r-run").addEventListener("click", renderReg);
  byId("r-print").addEventListener("click", function () { window.print(); });

  /* ---------- branches & book ---------- */

  byId("br-form").addEventListener("submit", function (ev) {
    ev.preventDefault();
    post({ kind: "branch", on: byId("br-on").value, branch: { code: byId("br-code").value, name: byId("br-name").value } },
      function (e) { byId("br-code").value = ""; byId("br-name").value = ""; return "Branch " + e.branch.code + " " + e.branch.name + " added."; });
  });

  function renderBranches() {
    var box = byId("br-list"); clear(box);
    if (!state.branches.length) box.appendChild(el("p", "empty", "No branches yet."));
    else {
      var ul = el("ul", "history");
      state.branches.forEach(function (b) { ul.appendChild(el("li", "", b.code + " · " + b.name)); });
      box.appendChild(ul);
    }
    var ch = byId("chain"); clear(ch);
    var h = state.health;
    ch.appendChild(el("p", h.chain.ok && !h.replayError ? "warnline ok" : "badline",
      h.chain.ok ? (h.replayError ? "The chain of " + h.chain.entries + " entries is intact, but the book does not replay: " + h.replayError
        : "The chain of " + h.chain.entries + " entries is intact, checked just now.") : "Broken at entry " + (h.chain.breakAt + 1) + ": " + h.chain.reason));
    api("GET", "api/log").then(function (lg) {
      var body = byId("log-table").tBodies[0]; clear(body);
      lg.entries.slice().reverse().forEach(function (e) {
        var tr = el("tr");
        td(tr, "#", String(e.seq), "num");
        td(tr, "What", KIND[e.kind] || e.kind);
        td(tr, "Event date", e.on);
        td(tr, "Recorded", e.recordedAt.replace("T", " ").slice(0, 16));
        td(tr, "Booking / trip", [e.cn, e.trip].filter(Boolean).join(" · "), "mono");
        var d = "";
        if (e.branch) d = e.branch.code + " " + e.branch.name;
        if (e.booking) d = e.booking.origin + "→" + e.booking.destination + " · " + e.booking.articles + " art · " + kg(e.booking.weightG) + " · " + rupees(e.booking.freightP) + " " + modeText(e.booking.mode).toLowerCase();
        if (e.tripInfo) d = e.tripInfo.from + "→" + e.tripInfo.to + " · " + e.tripInfo.vehicle;
        if (e.received) d = e.received.map(function (r) { return r.cn + ": " + r.articles; }).join(", ");
        if (e.kind === "deliver") d = e.articles + " to " + e.receiver + (e.releaseUnpaid ? " · ON CREDIT" : "");
        if (e.kind === "collect") d = rupees(e.amountP);
        if (e.note) d += (d ? " · " : "") + e.note;
        td(tr, "Detail", d);
        body.appendChild(tr);
      });
    }).catch(fail);
  }

  /* ---------- tabs ---------- */

  var tabs = document.querySelectorAll("[data-tab]");
  Array.prototype.forEach.call(tabs, function (btn) {
    btn.addEventListener("click", function () {
      var name = btn.getAttribute("data-tab");
      Array.prototype.forEach.call(tabs, function (b) {
        var on = b === btn;
        b.setAttribute("aria-pressed", on ? "true" : "false");
        byId("panel-" + b.getAttribute("data-tab")).hidden = !on;
      });
      flash("");
      load().then(function () {
        if (name === "out") renderOut();
        if (name === "reg") renderReg();
      });
    });
  });
  document.addEventListener("visibilitychange", function () { if (!document.hidden) load(); });

  load();
})();
