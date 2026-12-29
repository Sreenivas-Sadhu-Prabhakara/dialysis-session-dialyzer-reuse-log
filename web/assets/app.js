/* Dialysis Session & Dialyzer-Reuse Log: the local interface.
 *
 * Every rule lives in the Go package behind /api. This file sends what was
 * typed, as typed, and draws the answers. It works nothing out for itself, so
 * there is no second copy of the reuse gate, the Kt/V formula or the rates.
 * Text goes into the page through textContent only. */
(function () {
  "use strict";

  function $(id) { return document.getElementById(id); }
  function el(tag, cls, text) {
    var n = document.createElement(tag);
    if (cls) n.className = cls;
    if (text !== undefined && text !== null) n.textContent = String(text);
    return n;
  }
  function clear(n) { while (n.firstChild) n.removeChild(n.firstChild); }
  function flash(msg, level) {
    var b = $("flash");
    b.textContent = msg || "";
    if (level) b.setAttribute("data-level", level); else b.removeAttribute("data-level");
    b.hidden = !msg;
    if (msg) b.scrollIntoView({ block: "nearest" });
  }
  function fail(err) { flash(err && err.message ? err.message : String(err), "bad"); }

  function api(method, path, body) {
    var opt = { method: method, headers: {} };
    if (body !== undefined) { opt.headers["Content-Type"] = "application/json"; opt.body = JSON.stringify(body); }
    return fetch(path, opt).then(function (res) {
      return res.json().then(function (data) {
        if (!res.ok) { var e = new Error((data && data.error) || ("the tool returned " + res.status)); e.data = data; e.status = res.status; throw e; }
        return data;
      });
    });
  }
  function qs(o) {
    return "?" + Object.keys(o).filter(function (k) { return o[k] !== undefined && o[k] !== ""; })
      .map(function (k) { return encodeURIComponent(k) + "=" + encodeURIComponent(o[k]); }).join("&");
  }
  function v(id) { return $(id).value; }

  // Display helpers for the integer units the API returns.
  function fixed(n, places) {
    var neg = n < 0; n = Math.abs(n);
    var s = String(n);
    if (!places) return (neg ? "-" : "") + s;
    while (s.length <= places) s = "0" + s;
    return (neg ? "-" : "") + s.slice(0, s.length - places) + "." + s.slice(s.length - places);
  }
  function rupees(paise) {
    var neg = paise < 0; paise = Math.abs(paise);
    var whole = String(Math.floor(paise / 100)), frac = String(paise % 100);
    if (frac.length < 2) frac = "0" + frac;
    if (whole.length > 3) {
      var head = whole.slice(0, -3), tail = whole.slice(-3), groups = [];
      while (head.length > 2) { groups.unshift(head.slice(-2)); head = head.slice(0, -2); }
      groups.unshift(head);
      whole = groups.join(",") + "," + tail;
    }
    return (neg ? "-" : "") + "₹" + whole + "." + frac;
  }
  function kg(g) { return fixed(g, 3).replace(/0$/, "").replace(/0$/, ""); }

  function option(select, value, label) {
    var o = el("option", null, label); o.value = value; select.appendChild(o); return o;
  }
  function fillSelect(select, placeholder, items, keep) {
    var was = keep ? select.value : "";
    clear(select);
    if (placeholder !== null) option(select, "", placeholder);
    items.forEach(function (it) { option(select, it[0], it[1]); });
    if (was && Array.prototype.some.call(select.options, function (o) { return o.value === was; })) select.value = was;
  }
  function dl(pairs) {
    var d = el("dl");
    pairs.forEach(function (p) {
      if (p[1] === null || p[1] === undefined) return;
      var w = el("div"); w.appendChild(el("dt", null, p[0])); w.appendChild(el("dd", p[2] || null, p[1])); d.appendChild(w);
    });
    return d;
  }
  function chip(text, kind) { return el("span", "chip " + (kind || ""), text); }

  var state = null, correcting = 0, lastSessions = [];

  function patientName(id) {
    var p = (state.patients || []).filter(function (x) { return x.id === id; })[0];
    return p ? p.id + " " + p.name : id;
  }
  function itemName(id) {
    var it = state.stock.filter(function (x) { return x.id === id; })[0];
    return it ? it.name : id;
  }
  function schemeLabel(code) {
    var s = state.schemes.filter(function (x) { return x.code === code; })[0];
    return s ? s.label : code;
  }

  /* ---------- tabs ---------- */
  document.querySelectorAll("[data-tab]").forEach(function (b) {
    b.addEventListener("click", function () {
      document.querySelectorAll("[data-tab]").forEach(function (x) { x.setAttribute("aria-pressed", x === b ? "true" : "false"); });
      document.querySelectorAll(".panel").forEach(function (p) { p.hidden = p.id !== "panel-" + b.getAttribute("data-tab"); });
      flash("");
    });
  });

  /* ---------- loading ---------- */
  function load() {
    return api("GET", "/api/state").then(function (s) {
      state = s;
      $("data-file").textContent = s.dataFile;
      $("no-limit").hidden = s.settings.maxUses > 0;
      drawSelects(); drawDialyzers(); drawPatients(); drawStock(); drawRates(); drawSettings();
      return loadSessions();
    }).catch(fail);
  }
  function loadSessions() {
    return api("GET", "/api/sessions" + qs({ patient: v("log-patient") })).then(function (list) {
      lastSessions = list; drawSessions(list);
    }).catch(fail);
  }

  function drawSelects() {
    var pats = state.patients.map(function (p) { return [p.id, p.id + " " + p.name]; });
    fillSelect($("s-patient"), "Choose a patient", pats, true);
    fillSelect($("d-patient"), "Choose a patient", pats, true);
    fillSelect($("log-patient"), null, [["", "Every patient"]].concat(pats), true);
    var schemes = state.schemes.map(function (s) { return [s.code, s.label]; });
    fillSelect($("p-scheme"), "Choose", schemes, true);
    fillSelect($("r-scheme"), "Choose", schemes, true);
    fillSelect($("c-scheme"), "Choose", schemes, true);
    var items = state.stock.map(function (i) { return [i.id, i.name + " (" + i.unit + ")"]; });
    fillSelect($("m-item"), "Choose an item", items, true);
    fillSelect($("d-item"), "Not from stock", items, true);
    drawDialyzerChoice();
    $("d-tcv-hint").textContent = state.settings.minTcvPercent > 0 ? "needed: reuses are checked at " + state.settings.minTcvPercent + "%" : "before first use (optional)";
    if (!v("c-month")) $("c-month").value = state.today.slice(0, 7);
  }

  function drawDialyzerChoice() {
    var pid = v("s-patient");
    var list = state.dialyzers.filter(function (d) { return d.patientId === pid; }).map(function (d) {
      return [d.id, d.id + " · " + d.model + " · " + d.uses + " of " + d.limit + " uses" + (d.state === "in-use" || d.state === "last-use" ? "" : " · " + d.state.toUpperCase())];
    });
    fillSelect($("s-dialyzer"), pid ? (list.length ? "Choose a dialyzer" : "No dialyzer labelled for this patient") : "Choose the patient first", list, true);
    $("s-verdict").textContent = "";
    var d = state.dialyzers.filter(function (x) { return x.id === v("s-dialyzer"); })[0];
    var need = d && d.uses > 0 && d.limit > 1 && Math.max(d.minTcvPercent, state.settings.minTcvPercent) > 0;
    $("s-tcv-field").hidden = !need;
    if (need) $("s-tcv-hint").textContent = "baseline " + fixed(d.baselineTcv10, 1) + " ml, threshold " + Math.max(d.minTcvPercent, state.settings.minTcvPercent) + "%";
    if (!need) $("s-tcv").value = "";
  }

  /* ---------- session ---------- */
  $("s-patient").addEventListener("change", drawDialyzerChoice);
  $("s-dialyzer").addEventListener("change", function () { drawDialyzerChoice(); if (v("s-dialyzer")) check(); });
  $("s-date").addEventListener("change", function () { $("s-verdict").textContent = ""; });
  $("s-tcv").addEventListener("input", function () { $("s-verdict").textContent = ""; });
  $("s-check").addEventListener("click", check);

  function check() {
    var box = $("s-verdict"); clear(box);
    if (!v("s-patient") || !v("s-dialyzer")) { flash("Choose the patient and the dialyzer first.", "bad"); return; }
    api("GET", "/api/check" + qs({ patient: v("s-patient"), dialyzer: v("s-dialyzer"), date: v("s-date"), tcv: v("s-tcv"), except: correcting || "" })).then(function (c) {
      clear(box);
      var w = el("div", "verdict " + (c.ok ? "ok" : "stop"));
      w.appendChild(el("div", "head", c.ok ? "OK to connect: use " + c.useNumber + " of " + c.limit : "STOP: do not connect this dialyzer"));
      var ul = el("ul");
      (c.ok ? c.notes : c.problems.concat(c.notes)).forEach(function (t) { ul.appendChild(el("li", null, t)); });
      w.appendChild(ul);
      w.appendChild(el("p", "rule", "Rule applied: " + c.rule + ". Checked against the log as it stands now."));
      box.appendChild(w);
    }).catch(function (e) { box.appendChild(el("div", "verdict stop", e.message)); });
  }

  ["s-preu", "s-postu", "s-min", "s-prew", "s-postw"].forEach(function (id) { $(id).addEventListener("input", ktvPreview); });
  function ktvPreview() {
    var out = $("s-ktv");
    if (["s-preu", "s-postu", "s-min", "s-prew", "s-postw"].some(function (id) { return !v(id).trim(); })) {
      out.textContent = "Kt/V is worked out once both urea values, both weights and the session length are in."; return;
    }
    api("GET", "/api/ktv" + qs({ preUrea: v("s-preu"), postUrea: v("s-postu"), minutes: v("s-min"), preWeight: v("s-prew"), postWeight: v("s-postw") }))
      .then(function (k) { out.textContent = "spKt/V " + fixed(k.hundredths, 2) + " · URR " + fixed(k.urrTenths, 1) + "% (" + k.formula + ")"; })
      .catch(function (e) { out.textContent = "Kt/V: " + e.message; });
  }

  function sessionBody(breach) {
    return {
      supersedes: correcting, reason: v("s-reason"), date: v("s-date"), patientId: v("s-patient"), dialyzerId: v("s-dialyzer"),
      tcv: v("s-tcv"), preWeight: v("s-prew"), postWeight: v("s-postw"), ufGoal: v("s-uf"), preBp: v("s-prebp"), postBp: v("s-postbp"),
      heparin: v("s-hep"), minutes: v("s-min"), preUrea: v("s-preu"), postUrea: v("s-postu"), machineKtv: v("s-mktv"), note: v("s-note"),
      breachReason: breach || ""
    };
  }
  function saveSession(breach) {
    $("s-stop").hidden = true;
    api("POST", "/api/session", sessionBody(breach)).then(function (s) {
      flash("Session saved as entry " + s.id + ": " + patientName(s.patientId) + ", dialyzer " + s.dialyzerId + " use " + s.useNumber + " of " + s.useLimit + (s.breaches ? ". RECORDED AS A BREACH." : "."), s.breaches ? "bad" : "ok");
      resetSession();
      return load();
    }).catch(function (e) {
      if (e.data && e.data.stop) {
        var ul = $("s-stop-list"); clear(ul);
        e.data.stop.forEach(function (t) { ul.appendChild(el("li", null, t)); });
        $("s-stop").hidden = false; $("s-breach").value = "";
        $("s-stop").scrollIntoView({ block: "nearest" });
        flash("");
        return;
      }
      fail(e);
    });
  }
  $("s-save").addEventListener("click", function () { saveSession(""); });
  $("s-breach-save").addEventListener("click", function () {
    if (!v("s-breach").trim()) { flash("Say what happened before recording a breach.", "bad"); return; }
    saveSession(v("s-breach"));
  });

  var sessionFields = ["s-date", "s-tcv", "s-prew", "s-postw", "s-uf", "s-prebp", "s-postbp", "s-hep", "s-min", "s-preu", "s-postu", "s-mktv", "s-note", "s-reason"];
  function resetSession() {
    sessionFields.forEach(function (id) { $(id).value = ""; });
    correcting = 0; $("correcting").hidden = true; $("session-title").textContent = "Record a session";
    $("s-verdict").textContent = ""; $("s-ktv").textContent = ""; $("s-stop").hidden = true;
  }
  $("s-cancel").addEventListener("click", function () { resetSession(); flash(""); });

  function bp(s, d) { return s ? s + "/" + d : ""; }
  function startCorrection(s) {
    correcting = s.id;
    $("correcting").hidden = false; $("correcting-id").textContent = "#" + s.id; $("session-title").textContent = "Correct entry #" + s.id;
    $("s-patient").value = s.patientId; drawDialyzerChoice(); $("s-dialyzer").value = s.dialyzerId; drawDialyzerChoice();
    // Every value goes back through the same parser it came from.
    $("s-date").value = s.date; $("s-prew").value = fixed(s.preWeightG, 3); $("s-postw").value = fixed(s.postWeightG, 3);
    $("s-uf").value = fixed(s.ufGoalMl, 0); $("s-prebp").value = bp(s.preSys, s.preDia); $("s-postbp").value = bp(s.postSys, s.postDia);
    $("s-hep").value = s.heparinSet ? fixed(s.heparinIu, 0) : ""; $("s-min").value = fixed(s.minutes, 0);
    $("s-preu").value = s.preUrea10 ? fixed(s.preUrea10, 1) : ""; $("s-postu").value = s.postUrea10 ? fixed(s.postUrea10, 1) : "";
    $("s-mktv").value = s.machineKtv100 ? fixed(s.machineKtv100, 2) : ""; $("s-tcv").value = s.tcv10 ? fixed(s.tcv10, 1) : "";
    $("s-note").value = s.note || ""; $("s-reason").value = "";
    ktvPreview();
    $("panel-session").scrollIntoView({ block: "start" });
  }

  function drawSessions(list) {
    var box = $("sessions"); clear(box);
    if (!list.length) { box.appendChild(el("p", "empty", "No sessions in the log yet.")); return; }
    var wrap = el("div", "recs");
    list.forEach(function (s) {
      var r = el("div", "rec" + (s.counts ? "" : " muted"));
      var top = el("div", "top");
      top.appendChild(el("span", "title", "#" + s.id + " · " + s.date + " · " + (s.patientId + " " + (s.patientName || ""))));
      if (s.void) top.appendChild(chip("VOIDS #" + s.supersedes, "bad"));
      else if (!s.counts) top.appendChild(chip("SUPERSEDED BY #" + s.supersededBy, "warn"));
      else if (s.supersedes) top.appendChild(chip("CORRECTS #" + s.supersedes, "warn"));
      if (s.breaches && s.breaches.length) top.appendChild(chip("BREACH", "bad"));
      r.appendChild(top);
      r.appendChild(el("div", "meta", "Recorded " + s.recordedAt.replace("T", " ").slice(0, 16) + (s.reason ? " · " + s.reason : "")));
      if (!s.void) {
        var ktv = s.ktv100 ? fixed(s.ktv100, 2) + " (calculated)" : "";
        if (s.machineKtv100) ktv += (ktv ? "; " : "") + fixed(s.machineKtv100, 2) + " (machine)";
        r.appendChild(dl([
          ["Dialyzer", s.dialyzerId + " · use " + s.useNumber + " of " + s.useLimit + " when recorded"],
          ["Weight pre → post", kg(s.preWeightG) + " → " + kg(s.postWeightG) + " kg"],
          ["Lost vs UF goal", fixed(s.weightLossG, 0) + " g vs " + fixed(s.ufGoalMl, 0) + " ml (" + (s.ufGapMl >= 0 ? "+" : "") + s.ufGapMl + " ml)"],
          ["BP pre / post", bp(s.preSys, s.preDia) + " / " + bp(s.postSys, s.postDia)],
          ["Heparin", s.heparinSet ? fixed(s.heparinIu, 0) + " IU" : "not recorded"],
          ["Length", s.minutes + " min"],
          ["Kt/V", ktv || "not recorded"],
          ["URR", s.urrTenths ? fixed(s.urrTenths, 1) + "%" : null],
          ["Bundle volume", s.tcv10 ? fixed(s.tcv10, 1) + " ml" : null],
          ["Billed to", schemeLabel(s.scheme) + (s.beneficiaryId ? " · " + s.beneficiaryId : "")],
          ["Note", s.note || null]
        ]));
        var flags = (s.flags || []).concat((s.breaches || []).map(function (b) { return "Broken rule: " + b; }));
        if (flags.length) { var ul = el("ul", "flags"); flags.forEach(function (f) { ul.appendChild(el("li", null, f)); }); r.appendChild(ul); }
      }
      if (s.counts && !s.void) {
        var acts = el("div", "acts");
        var c = el("button", "btn ghost small", "Correct"); c.type = "button";
        c.addEventListener("click", function () { startCorrection(s); });
        var reason = el("input"); reason.type = "text"; reason.placeholder = "why this entry is void"; reason.setAttribute("aria-label", "Reason to void entry " + s.id);
        var vb = el("button", "btn ghost small", "Void"); vb.type = "button";
        vb.addEventListener("click", function () {
          api("POST", "/api/session/void", { id: s.id, reason: reason.value }).then(function () { flash("Entry " + s.id + " is void; it no longer counts toward uses, stock or claims.", "ok"); return load(); }).catch(fail);
        });
        acts.appendChild(c); acts.appendChild(reason); acts.appendChild(vb);
        r.appendChild(acts);
      }
      wrap.appendChild(r);
    });
    box.appendChild(wrap);
  }
  $("log-patient").addEventListener("change", loadSessions);

  /* ---------- dialyzers ---------- */
  $("d-save").addEventListener("click", function () {
    api("POST", "/api/dialyzer", { patientId: v("d-patient"), model: v("d-model"), lot: v("d-lot"), labelledOn: v("d-on"), baselineTcv: v("d-tcv"), drawItemId: v("d-item") })
      .then(function (d) {
        flash("Labelled " + d.id + " for " + d.patientId + " " + d.patientName + ": write " + d.id + " and the patient's name on the dialyzer. Limit " + d.maxUses + " total use(s).", "ok");
        ["d-model", "d-lot", "d-on", "d-tcv"].forEach(function (id) { $(id).value = ""; });
        return load();
      }).catch(fail);
  });
  function drawDialyzers() {
    var box = $("dialyzers"); clear(box);
    if (!state.dialyzers.length) { box.appendChild(el("p", "empty", "No dialyzers labelled yet.")); return; }
    var wrap = el("div", "recs");
    var kinds = { "in-use": "ok", "last-use": "warn", "at-limit": "bad", "over-limit": "bad", retired: "" };
    state.dialyzers.forEach(function (d) {
      var r = el("div", "rec" + (d.retired ? " muted" : ""));
      var top = el("div", "top");
      top.appendChild(el("span", "title", d.id + " · " + d.patientId + " " + d.patientName));
      top.appendChild(chip(d.state.toUpperCase(), kinds[d.state]));
      r.appendChild(top);
      r.appendChild(el("div", null, d.message));
      r.appendChild(dl([["Model / lot", d.model + (d.lot ? " / " + d.lot : "")], ["Labelled", d.labelledOn], ["Uses made", d.uses + " of " + d.limit],
        ["Limit at labelling", d.maxUses], ["Baseline volume", d.baselineTcv10 ? fixed(d.baselineTcv10, 1) + " ml" : "not recorded"],
        ["From stock", d.drawItemId ? itemName(d.drawItemId) : null]]));
      if (!d.retired) {
        var acts = el("div", "acts");
        var reason = el("input"); reason.type = "text"; reason.placeholder = "reason, e.g. limit reached, leak test failed"; reason.setAttribute("aria-label", "Reason to discard " + d.id);
        var b = el("button", "btn ghost small", "Discard"); b.type = "button";
        b.addEventListener("click", function () {
          api("POST", "/api/dialyzer/retire", { id: d.id, on: "", reason: reason.value }).then(function () { flash(d.id + " discarded.", "ok"); return load(); }).catch(fail);
        });
        acts.appendChild(reason); acts.appendChild(b); r.appendChild(acts);
      }
      wrap.appendChild(r);
    });
    box.appendChild(wrap);
  }

  /* ---------- patients ---------- */
  var editingPatient = "";
  $("p-single").addEventListener("change", function () { $("p-single-field").hidden = !$("p-single").checked; });
  ["p-name"].forEach(function (id) { $(id).addEventListener("input", function () { $("p-similar").hidden = true; $("p-confirm").checked = false; }); });
  $("p-save").addEventListener("click", function () {
    api("POST", "/api/patient", { id: editingPatient, name: v("p-name"), scheme: v("p-scheme"), beneficiaryId: v("p-ben"), singleUse: $("p-single").checked,
      singleUseReason: $("p-single").checked ? v("p-single-why") : "", confirmSimilar: $("p-confirm").checked })
      .then(function (p) { flash("Saved " + p.id + " " + p.name + ".", "ok"); resetPatient(); return load(); })
      .catch(function (e) {
        if (e.data && e.data.similar) {
          $("p-similar-text").textContent = "Already on the register: " + e.data.similar.join("; ") + ". Is this the same person?";
          $("p-similar").hidden = false; flash(""); return;
        }
        fail(e);
      });
  });
  function resetPatient() {
    editingPatient = ""; ["p-name", "p-ben", "p-single-why"].forEach(function (id) { $(id).value = ""; });
    $("p-scheme").value = ""; $("p-single").checked = false; $("p-single-field").hidden = true; $("p-similar").hidden = true; $("p-confirm").checked = false;
    $("p-title").textContent = "Add a patient"; $("p-new").hidden = true;
  }
  $("p-new").addEventListener("click", resetPatient);
  function drawPatients() {
    var box = $("patients"); clear(box);
    if (!state.patients.length) { box.appendChild(el("p", "empty", "No patients yet.")); return; }
    var wrap = el("div", "recs");
    state.patients.forEach(function (p) {
      var r = el("div", "rec");
      var top = el("div", "top"); top.appendChild(el("span", "title", p.id + " · " + p.name));
      if (p.singleUse) top.appendChild(chip("SINGLE-USE ONLY", "bad"));
      r.appendChild(top);
      r.appendChild(dl([["Paid by", schemeLabel(p.scheme)], ["Beneficiary number", p.beneficiaryId || "none on file"], ["Single use because", p.singleUse ? p.singleUseReason : null]]));
      var acts = el("div", "acts"); var b = el("button", "btn ghost small", "Change"); b.type = "button";
      b.addEventListener("click", function () {
        editingPatient = p.id; $("p-name").value = p.name; $("p-scheme").value = p.scheme; $("p-ben").value = p.beneficiaryId;
        $("p-single").checked = p.singleUse; $("p-single-field").hidden = !p.singleUse; $("p-single-why").value = p.singleUseReason || "";
        $("p-title").textContent = "Change " + p.id; $("p-new").hidden = false; $("panel-patients").scrollIntoView({ block: "start" });
      });
      acts.appendChild(b); r.appendChild(acts); wrap.appendChild(r);
    });
    box.appendChild(wrap);
  }

  /* ---------- consumables ---------- */
  $("i-name").addEventListener("input", function () { $("i-similar").hidden = true; $("i-confirm").checked = false; });
  $("i-save").addEventListener("click", function () {
    api("POST", "/api/item", { name: v("i-name"), unit: v("i-unit"), confirmSimilar: $("i-confirm").checked })
      .then(function (it) { flash("Added " + it.name + ".", "ok"); $("i-name").value = ""; $("i-unit").value = ""; $("i-similar").hidden = true; $("i-confirm").checked = false; return load(); })
      .catch(function (e) {
        if (e.data && e.data.similar) { $("i-similar-text").textContent = "Similar items already listed: " + e.data.similar.join("; ") + "."; $("i-similar").hidden = false; flash(""); return; }
        fail(e);
      });
  });
  $("m-save").addEventListener("click", function () {
    api("POST", "/api/move", { itemId: v("m-item"), kind: v("m-kind"), qty: v("m-qty"), date: v("m-date"), note: v("m-note") })
      .then(function () { flash("Stock entry saved.", "ok"); ["m-qty", "m-date", "m-note"].forEach(function (id) { $(id).value = ""; }); return load(); }).catch(fail);
  });
  function drawStock() {
    var box = $("stock"); clear(box);
    if (!state.stock.length) { box.appendChild(el("p", "empty", "No consumables listed yet. Add them below.")); }
    else {
      var wrap = el("div", "recs");
      state.stock.forEach(function (l) {
        var r = el("div", "rec");
        var top = el("div", "top"); top.appendChild(el("span", "title", l.name));
        if (l.negative) top.appendChild(chip("BELOW ZERO", "bad"));
        r.appendChild(top);
        r.appendChild(dl([["On hand", l.onHand + " " + l.unit, l.negative ? "neg" : null], ["Received", l.received], ["Session kits", l.sessionDraws],
          ["Dialyzers labelled", l.dialyzerDraws || null], ["Issued", l.issued], ["Count corrections", l.corrections ? (l.corrections > 0 ? "+" : "") + l.corrections : null]]));
        wrap.appendChild(r);
      });
      box.appendChild(wrap);
    }
    var mb = $("moves"); clear(mb);
    if (!state.moves.length) { mb.appendChild(el("p", "empty", "No stock entries yet.")); return; }
    var names = { "receipt": "Received", "issue": "Issued", "correction-add": "Count correction +", "correction-remove": "Count correction −" };
    var list = el("div", "recs");
    state.moves.slice().reverse().forEach(function (m) {
      var r = el("div", "rec");
      r.appendChild(el("div", "title", m.date + " · " + names[m.kind] + " " + m.qty + " × " + itemName(m.itemId)));
      r.appendChild(el("div", "meta", "Recorded " + m.recordedAt.replace("T", " ").slice(0, 16) + (m.note ? " · " + m.note : "")));
      list.appendChild(r);
    });
    mb.appendChild(list);
  }

  /* ---------- billing ---------- */
  function rateBody(confirm) {
    return { scheme: v("r-scheme"), packageCode: v("r-code"), amount: v("r-amount"), effectiveFrom: v("r-from"), source: v("r-source"), sourceVersion: v("r-version"), confirm: confirm };
  }
  ["r-scheme", "r-amount", "r-from"].forEach(function (id) { $(id).addEventListener("input", function () { $("r-reprice").hidden = true; $("r-confirm").checked = false; }); });
  $("r-save").addEventListener("click", function () {
    api("POST", "/api/rate", rateBody($("r-confirm").checked)).then(function (rt) {
      flash("Rate entry " + rt.id + " saved: " + rupees(rt.amountPaise) + " per session from " + rt.effectiveFrom + ".", "ok");
      ["r-code", "r-amount", "r-from", "r-source", "r-version"].forEach(function (id) { $(id).value = ""; });
      $("r-reprice").hidden = true; $("r-confirm").checked = false;
      return load();
    }).catch(function (e) {
      if (e.data && e.data.reprice) {
        $("r-reprice-text").textContent = e.message + ".";
        var ul = $("r-reprice-list"); clear(ul);
        e.data.reprice.forEach(function (x) { ul.appendChild(el("li", null, "Entry " + x.sessionId + " · " + x.date + " · " + x.patientId + ": " + (x.oldPaise ? rupees(x.oldPaise) : "no rate") + " → " + rupees(x.newPaise))); });
        $("r-reprice").hidden = false; flash(""); return;
      }
      fail(e);
    });
  });
  function drawRates() {
    var box = $("rates"); clear(box);
    if (!state.rates.length) { box.appendChild(el("p", "empty", "No rates entered. Every session will show as unpriced until you add one.")); return; }
    var wrap = el("div", "recs");
    state.rates.slice().reverse().forEach(function (rt) {
      var r = el("div", "rec");
      r.appendChild(el("div", "title", "Entry " + rt.id + " · " + schemeLabel(rt.scheme) + " · " + rupees(rt.amountPaise) + " per session from " + rt.effectiveFrom));
      r.appendChild(dl([["Package code", rt.packageCode || "none"], ["Read from", rt.source], ["List dated", rt.sourceVersion], ["Recorded", rt.recordedAt.replace("T", " ").slice(0, 16)]]));
      wrap.appendChild(r);
    });
    box.appendChild(wrap);
  }
  var lastClaim = null;
  $("c-show").addEventListener("click", showClaim);
  function showClaim() {
    var box = $("claim"); clear(box);
    api("GET", "/api/claim" + qs({ month: v("c-month"), scheme: v("c-scheme") })).then(function (c) {
      lastClaim = c;
      var head = el("div", "claim-head");
      head.appendChild(el("h3", "sub", "Working claim summary · " + c.schemeLabel + " · " + c.month + (state.settings.centreName ? " · " + state.settings.centreName : "")));
      head.appendChild(el("p", "layout-note", c.layout));
      head.appendChild(el("div", "claim-status" + (c.complete ? "" : " bad"), c.status));
      box.appendChild(head);
      var tot = el("div", "result-primary");
      tot.appendChild(el("div", "k", "Total of priced sessions"));
      tot.appendChild(el("div", "v", rupees(c.totalPaise)));
      tot.appendChild(el("div", "sub", c.priced + " priced of " + c.sessions + " session(s)" + (c.unpriced ? "; " + c.unpriced + " without a rate are NOT in this total" : "") + (c.breaches ? "; " + c.breaches + " recorded as reuse breaches" : "")));
      box.appendChild(tot);
      if (c.perPatient.length) {
        box.appendChild(el("h3", "sub", "Sessions per patient"));
        var pp = el("div", "recs");
        c.perPatient.forEach(function (p) { var r = el("div", "rec"); r.appendChild(el("div", "title", p.patientId + " " + p.patientName + ": " + p.sessions + " session(s), " + rupees(p.amountPaise))); pp.appendChild(r); });
        box.appendChild(pp);
        box.appendChild(el("h3", "sub", "Each session"));
        var rows = el("div", "recs");
        c.rows.forEach(function (row) {
          var r = el("div", "rec");
          r.appendChild(el("div", "title", "Entry " + row.sessionId + " · " + row.date + " · " + row.patientId + " " + row.patientName));
          r.appendChild(dl([["Beneficiary number", row.beneficiaryId || "none"], ["Dialyzer", row.dialyzerId], ["Package code", row.rateId ? (row.packageCode || "none") : null],
            ["Amount", row.rateId ? rupees(row.amountPaise) + " (rate entry " + row.rateId + ")" : "NOT PRICED", row.rateId ? null : "neg"]]));
          if (row.problems.length) { var ul = el("ul", "flags"); row.problems.forEach(function (t) { ul.appendChild(el("li", null, t)); }); r.appendChild(ul); }
          rows.appendChild(r);
        });
        box.appendChild(rows);
      }
      if (c.ratesUsed.length) {
        box.appendChild(el("h3", "sub", "Rates used"));
        c.ratesUsed.forEach(function (rt) { box.appendChild(el("p", "layout-note", "Entry " + rt.id + ": " + rupees(rt.amountPaise) + " from " + rt.effectiveFrom + ", read from " + rt.source + " (list dated " + rt.sourceVersion + ")")); });
      }
      var btns = el("div", "btnrow");
      var a = el("a", "btn ghost", "Download as CSV"); a.href = "/api/claim.csv" + qs({ month: c.month, scheme: c.scheme });
      var p = el("button", "btn ghost", "Print"); p.type = "button"; p.addEventListener("click", function () { window.print(); });
      btns.appendChild(a); btns.appendChild(p); box.appendChild(btns);
    }).catch(fail);
  }

  /* ---------- settings ---------- */
  var kitRows = [];
  function drawSettings() {
    var s = state.settings;
    $("st-centre").value = s.centreName || "";
    $("st-max").value = s.maxUses ? String(s.maxUses) : ""; $("st-max-src").value = s.maxUsesSource || "";
    $("st-tcv").value = s.minTcvPercent ? String(s.minTcvPercent) : ""; $("st-tcv-src").value = s.tcvSource || "";
    $("st-ktv").value = s.ktvMin100 ? fixed(s.ktvMin100, 2) : ""; $("st-ktv-src").value = s.ktvSource || "";
    $("st-max-sugg").textContent = "Published figure: " + state.suggestions.maxUses.value + ", " + state.suggestions.maxUses.source + ".";
    $("st-tcv-sugg").textContent = "Published figure: " + state.suggestions.tcv.value + "%, " + state.suggestions.tcv.source + ".";
    $("st-ktv-sugg").textContent = "Published figure: " + state.suggestions.ktv.value + ", " + state.suggestions.ktv.source + ". Confirm against the guideline itself.";
    kitRows = s.kit.map(function (k) { return { itemId: k.itemId, qty: String(k.qty) }; });
    drawKit();
    var ch = $("changes"); clear(ch);
    if (!state.changes.length) ch.appendChild(el("p", null, "No changes yet."));
    state.changes.forEach(function (c) { var p = el("p"); p.appendChild(el("span", "when", c.at.replace("T", " ").slice(0, 16) + " ")); p.appendChild(document.createTextNode(c.what)); ch.appendChild(p); });
  }
  function drawKit() {
    var box = $("kit"); clear(box);
    if (!state.stock.length) { box.appendChild(el("p", "empty", "Add consumables first; the kit is chosen from them.")); return; }
    if (!kitRows.length) box.appendChild(el("p", "empty", "No kit: sessions draw nothing from stock."));
    kitRows.forEach(function (row, i) {
      var line = el("div", "kitline");
      var f1 = el("div", "field"); var l1 = el("label", null, "Item"); var sel = el("select"); sel.id = "kit-item-" + i; l1.htmlFor = sel.id;
      fillSelect(sel, "Choose an item", state.stock.map(function (it) { return [it.id, it.name]; }), false); sel.value = row.itemId;
      sel.addEventListener("change", function () { row.itemId = sel.value; });
      f1.appendChild(l1); f1.appendChild(sel);
      var f2 = el("div", "field"); var l2 = el("label", null, "Per session"); var q = el("input"); q.type = "text"; q.inputMode = "numeric"; q.id = "kit-qty-" + i; l2.htmlFor = q.id; q.value = row.qty;
      q.addEventListener("input", function () { row.qty = q.value; });
      f2.appendChild(l2); f2.appendChild(q);
      var rm = el("button", "btn ghost small", "Remove"); rm.type = "button";
      rm.addEventListener("click", function () { kitRows.splice(i, 1); drawKit(); });
      var f3 = el("div", "field"); f3.appendChild(rm);
      line.appendChild(f1); line.appendChild(f2); line.appendChild(f3); box.appendChild(line);
    });
  }
  $("kit-add").addEventListener("click", function () { kitRows.push({ itemId: "", qty: "1" }); drawKit(); });
  document.querySelectorAll("[data-suggest]").forEach(function (b) {
    b.addEventListener("click", function () {
      var k = b.getAttribute("data-suggest"), sg = state.suggestions[k];
      var ids = { maxUses: ["st-max", "st-max-src"], tcv: ["st-tcv", "st-tcv-src"], ktv: ["st-ktv", "st-ktv-src"] }[k];
      $(ids[0]).value = sg.value; $(ids[1]).value = sg.source;
      flash("Filled in, not saved. Check it against the policy you follow, then save.", "ok");
    });
  });
  $("st-save").addEventListener("click", function () {
    api("PUT", "/api/settings", { centreName: v("st-centre"), maxUses: v("st-max"), maxUsesSource: v("st-max-src"), minTcvPercent: v("st-tcv"), tcvSource: v("st-tcv-src"),
      ktvMin: v("st-ktv"), ktvSource: v("st-ktv-src"), kit: kitRows })
      .then(function () { flash("Settings saved. Dialyzers labelled from now on take the new limit; ones already labelled keep the lower of the two.", "ok"); return load(); }).catch(fail);
  });

  load();
})();
