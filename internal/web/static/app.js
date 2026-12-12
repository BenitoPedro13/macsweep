// macsweep UI. Every string coming from the API (file names, paths, command
// output) is inserted with textContent, never as HTML.

const token = document.querySelector('meta[name="macsweep-token"]').content;
const $ = (sel) => document.querySelector(sel);

const nf = new Intl.NumberFormat("pt-BR", { maximumFractionDigits: 1 });
function bytes(n) {
  if (!n || n < 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"]; // decimal, like Finder
  let i = 0;
  while (n >= 1000 && i < units.length - 1) { n /= 1000; i++; }
  return `${nf.format(n)} ${units[i]}`;
}

function h(tag, attrs = {}, ...children) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (v === false || v == null) continue;
    if (k === "class") el.className = v;
    else if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k in el && typeof v !== "string") el[k] = v;
    else el.setAttribute(k, v === true ? "" : v);
  }
  for (const c of children.flat()) {
    if (c == null || c === false) continue;
    el.append(c instanceof Node ? c : document.createTextNode(String(c)));
  }
  return el;
}

// Turns `code` spans in descriptions into <code> elements.
function richText(text) {
  return text.split("`").map((part, i) => (i % 2 ? h("code", {}, part) : part));
}

function announce(msg) {
  const s = $("#status");
  s.textContent = "";
  setTimeout(() => (s.textContent = msg), 50);
}

async function api(path, opts = {}) {
  const res = await fetch(path, opts);
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
  return data;
}

function post(path, body) {
  return api(path, {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-Macsweep-Token": token },
    body: JSON.stringify(body ?? {}),
  });
}

const RISK = { safe: "Seguro", review: "Revisar", info: "Info" };
const ACTION_VERB = { delete: "Apagar", trash: "Mover para o Lixo", command: "Executar" };

// ── Disk meter ─────────────────────────────────────────────────────────
async function loadDisk() {
  const d = await api("/api/disk");
  const pct = (d.used / d.total) * 100;
  const bar = $("#disk-bar");
  bar.style.width = `${pct}%`;
  bar.classList.toggle("critical", d.free < 15e9);
  $("#disk-text").textContent =
    `${bytes(d.used)} usados de ${bytes(d.total)} · ${bytes(d.free)} livres (${nf.format(pct)}% cheio)`;
}

// ── Rules ──────────────────────────────────────────────────────────────
const state = new Map(); // id -> { rule, result, el }

async function loadRules() {
  const list = await api("/api/rules");
  const groups = new Map();
  for (const r of list) {
    if (!groups.has(r.group)) groups.set(r.group, []);
    groups.get(r.group).push(r);
  }
  const root = $("#groups");
  root.replaceChildren();
  for (const [name, rules] of groups) {
    const sec = h("section", { "aria-label": name }, h("h3", {}, name));
    for (const r of rules) {
      const el = renderRuleShell(r);
      state.set(r.id, { rule: r, result: null, el });
      sec.append(el);
    }
    root.append(sec);
  }
}

function renderRuleShell(r) {
  const headingId = `rule-${r.id}`;
  const scanBtn = h("button", { type: "button", class: "scan", onclick: () => scanRule(r.id) }, "Escanear");
  return h("article", { class: "rule", "aria-labelledby": headingId, "data-id": r.id },
    h("div", { class: "rule-head" },
      h("div", {},
        h("h4", { id: headingId },
          r.name,
          h("span", { class: `badge ${r.risk}` }, RISK[r.risk]),
          r.auto ? h("span", { class: "badge auto", title: "Roda na limpeza agendada" }, "auto") : null),
        h("p", { class: "desc" }, richText(r.description))),
      h("div", { class: "size" }, h("strong", { class: "total" }, "—"), h("small", { class: "recl" }, ""), h("div", {}, scanBtn))),
    h("div", { class: "rule-body", "aria-live": "polite" }));
}

async function scanRule(id) {
  const s = state.get(id);
  const body = s.el.querySelector(".rule-body");
  const btn = s.el.querySelector("button.scan");
  btn.disabled = true;
  btn.textContent = "Escaneando…";
  body.replaceChildren(h("p", { class: "hint" }, "Medindo…"));
  try {
    s.result = await api(`/api/scan/${id}`);
    renderResult(s);
  } catch (e) {
    body.replaceChildren(h("p", { class: "notice error" }, `Erro: ${e.message}`));
  } finally {
    btn.disabled = false;
    btn.textContent = "Escanear de novo";
    updateCleanSafe();
  }
}

function renderResult(s) {
  const { rule, result: res, el } = s;
  el.querySelector(".total").textContent = bytes(res.bytes);
  el.querySelector(".recl").textContent =
    rule.risk === "info" ? "só informação"
      : res.reclaimableUnknown ? (res.reclaimable ? `${bytes(res.reclaimable)} + ? recuperáveis` : "recuperável: só se sabe depois")
      : `${bytes(res.reclaimable)} recuperáveis`;
  const body = el.querySelector(".rule-body");
  body.replaceChildren();

  if (res.unavailable) body.append(h("p", { class: "notice" }, res.unavailable));
  if (res.notice) body.append(h("p", { class: "notice" }, res.notice));
  if ((res.unavailable || res.notice) && rule.id.startsWith("docker-")) {
    body.append(h("button", { type: "button", class: "primary", onclick: startDocker }, "Abrir Docker Desktop"));
  }
  if (res.error) body.append(h("p", { class: "notice error" }, `Erro: ${res.error}`));
  if (!res.targets.length) {
    if (!res.unavailable && !res.error) body.append(h("p", { class: "hint" }, `Nada encontrado (${res.took}).`));
    return;
  }

  const selectable = ["delete", "trash", "each"].includes(rule.action);
  const preselect = rule.risk === "safe";
  const boxes = [];
  const rows = res.targets.map((t, i) => {
    const id = `${rule.id}-t${i}`;
    let box = null;
    if (selectable && t.path) {
      box = h("input", { type: "checkbox", id, checked: preselect, onchange: refreshFoot });
      box.dataset.path = t.path;
      box.dataset.recl = t.reclaimable;
      boxes.push(box);
    }
    return h("tr", {},
      selectable ? h("td", {}, box) : null,
      h("td", { class: "item" },
        box ? h("label", { for: id }, t.label) : t.label,
        t.detail ? h("small", {}, t.detail) : null,
        t.errors ? h("small", {}, `${t.errors} itens sem permissão de leitura`) : null),
      h("td", { class: "num" }, t.bytes ? bytes(t.bytes) : "—"),
      rule.risk === "info" ? null : h("td", { class: "num" }, t.reclaimable < 0 ? "?" : bytes(t.reclaimable)));
  });

  let all = null;
  if (selectable) {
    all = h("input", { type: "checkbox", "aria-label": "Selecionar todos", checked: preselect, onchange: () => {
      boxes.forEach((b) => (b.checked = all.checked));
      refreshFoot();
    } });
  }
  body.append(h("div", { class: "table-wrap" },
    h("table", {},
      h("caption", { class: "sr-only" }, `Itens encontrados: ${rule.name}`),
      h("thead", {}, h("tr", {},
        selectable ? h("th", { scope: "col" }, all) : null,
        h("th", { scope: "col" }, "Item"),
        h("th", { scope: "col", class: "num" }, "Tamanho"),
        rule.risk === "info" ? null : h("th", { scope: "col", class: "num" }, "Recuperável"))),
      h("tbody", {}, rows))));

  const foot = h("div", { class: "rule-foot" });
  body.append(foot);

  function refreshFoot() {
    foot.replaceChildren();
    if (rule.action === "none") return;
    if (rule.action === "command") {
      foot.append(
        h("span", {}, "Roda: ", h("code", {}, rule.command.join(" "))),
        h("button", { type: "button", class: "danger", disabled: !!res.unavailable,
          onclick: () => runClean(rule.id, null) }, "Executar limpeza"));
      return;
    }
    const sel = boxes.filter((b) => b.checked);
    const total = sel.reduce((a, b) => a + Number(b.dataset.recl), 0);
    if (all) all.checked = sel.length === boxes.length;
    foot.append(
      h("span", {}, `${sel.length} de ${boxes.length} selecionados · ~${bytes(total)}`),
      h("button", { type: "button", class: "danger", disabled: !sel.length,
        onclick: () => runClean(rule.id, sel.map((b) => b.dataset.path)) },
        { trash: "Mover selecionados para o Lixo", each: "Remover selecionados" }[rule.action] ?? "Apagar selecionados"));
  }
  refreshFoot();
}

// ── Confirmation dialog ────────────────────────────────────────────────
function confirmDialog(title, bodyNodes, okLabel) {
  const dlg = $("#confirm");
  $("#confirm-h").textContent = title;
  $("#confirm-body").replaceChildren(...bodyNodes);
  $("#confirm-ok").textContent = okLabel;
  dlg.returnValue = "";
  dlg.showModal();
  return new Promise((resolve) => dlg.addEventListener("close", () => resolve(dlg.returnValue === "ok"), { once: true }));
}

function describeClean(rule, paths) {
  const s = state.get(rule.id);
  if (rule.action === "command") {
    return [h("p", {}, "Vai executar ", h("code", {}, rule.command.join(" ")), ".")];
  }
  const items = s.result.targets.filter((t) => paths.includes(t.path));
  const total = items.reduce((a, t) => a + t.reclaimable, 0);
  const what = rule.action === "each"
    ? `${items.length} itens serão removidos com ${rule.command.join(" ")} (~${bytes(total)}). Não há como desfazer.`
    : rule.action === "trash"
    ? `${items.length} itens vão para o Lixo (~${bytes(total)}). Só liberam espaço quando você esvaziar o Lixo.`
    : `${items.length} itens serão apagados permanentemente (~${bytes(total)}).`;
  return [h("p", {}, what), h("ul", {}, items.slice(0, 50).map((t) => h("li", {}, t.label))),
    items.length > 50 ? h("p", { class: "hint" }, `…e mais ${items.length - 50}.`) : null];
}

async function runClean(id, paths, { skipConfirm = false } = {}) {
  const s = state.get(id);
  const rule = s.rule;
  if (!skipConfirm) {
    const ok = await confirmDialog(rule.name, describeClean(rule, paths ?? []),
      rule.action === "command" ? "Executar" : rule.action === "each" ? "Remover" : ACTION_VERB[rule.action]);
    if (!ok) return null;
  }
  const body = s.el.querySelector(".rule-body");
  body.replaceChildren(h("p", { class: "hint" }, "Limpando…"));
  try {
    const rep = await api(`/api/clean/${id}`, {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-Macsweep-Token": token },
      body: JSON.stringify({ paths }),
    });
    const refused = rep.outcomes.filter((o) => o.refused);
    const failed = rep.outcomes.filter((o) => o.error);
    const moved = rep.outcomes.filter((o) => o.done).length;
    const msg = rule.action === "trash"
      ? `${rule.name}: ${moved} itens foram para o Lixo (~${bytes(rep.estimated)}). O espaço volta quando você esvaziar o Lixo (regra "Lixo", em Seus arquivos).`
      : `${rule.name}: ${bytes(Math.max(rep.freedDisk, 0))} liberados no disco.`;
    announce(msg);
    await scanRule(id);
    body.prepend(h("div", {},
      h("p", { class: "notice ok" }, msg),
      refused.length ? h("div", { class: "notice" }, "Recusados pela proteção:",
        h("ul", {}, refused.map((o) => h("li", {}, `${o.label}: ${o.refused}`)))) : null,
      failed.length ? h("div", { class: "notice error" }, "Falharam:",
        h("ul", {}, failed.map((o) => h("li", {}, `${o.label}: ${o.error}`)))) : null,
      rep.outcomes.some((o) => o.output) ? h("details", {}, h("summary", {}, "Saída do comando"),
        h("pre", {}, rep.outcomes.map((o) => o.output).join("\n"))) : null));
    loadDisk();
    return rep;
  } catch (e) {
    body.replaceChildren(h("p", { class: "notice error" }, `Erro: ${e.message}`));
    return null;
  }
}

// ── Docker ─────────────────────────────────────────────────────────────
// Docker rules need the daemon. Open Docker Desktop, wait until it answers,
// then rescan every Docker rule.
async function startDocker() {
  const ids = [...state.keys()].filter((id) => id.startsWith("docker-"));
  try {
    await post("/api/docker/start");
  } catch (e) {
    announce(`Erro: ${e.message}`);
    return;
  }
  for (const id of ids) {
    state.get(id).el.querySelector(".rule-body").replaceChildren(
      h("p", { class: "hint" }, "Abrindo o Docker Desktop… costuma levar de 20 segundos a 1 minuto."));
  }
  for (let i = 0; i < 36; i++) {
    await new Promise((r) => setTimeout(r, 5000));
    const res = await api("/api/scan/docker-build-cache").catch(() => null);
    if (res && !res.unavailable) break;
  }
  for (const id of ids) await scanRule(id);
  announce("Docker pronto: regras de Docker escaneadas.");
}

// ── Full Disk Access ───────────────────────────────────────────────────
async function loadPermissions() {
  const p = await api("/api/permissions");
  const box = $("#fda");
  if (p.fullDiskAccess) {
    box.hidden = true;
    return;
  }
  box.hidden = false;
  box.replaceChildren(
    h("h2", {}, "Falta Acesso Total ao Disco"),
    h("p", {}, "Sem ele, o macOS esconde algumas pastas (Lixo, Mail, Safari, parte de Containers) e elas aparecem com tamanho incompleto. " +
      "Nenhum app pode se dar essa permissão sozinho: é uma proteção do macOS. Você liga em três passos:"),
    h("ol", {},
      h("li", {}, "Clique em ", h("strong", {}, "Abrir Ajustes"), "."),
      h("li", {}, "Ative ", h("strong", {}, p.terminal), " na lista (é de onde o macsweep foi aberto). Se não aparecer, clique em +, vá em Aplicativos e escolha o app."),
      h("li", {}, "Feche e abra ", h("strong", {}, p.terminal), " de novo e rode ", h("code", {}, "macsweep serve"), ".")),
    h("div", { class: "actions" },
      h("button", { type: "button", class: "primary", onclick: () => post("/api/open-settings").catch((e) => announce(e.message)) }, "Abrir Ajustes"),
      h("button", { type: "button", onclick: loadPermissions }, "Verificar de novo"),
      h("button", { type: "button", onclick: () => (box.hidden = true) }, "Agora não")));
}

// ── Bulk actions ───────────────────────────────────────────────────────
async function scanAll() {
  const btn = $("#scan-all");
  btn.disabled = true;
  const ids = [...state.keys()];
  let done = 0;
  btn.textContent = `Escaneando… 0/${ids.length}`;
  const worker = async () => {
    while (ids.length) {
      await scanRule(ids.shift());
      btn.textContent = `Escaneando… ${++done}/${state.size}`;
    }
  };
  await Promise.all([worker(), worker(), worker()]);
  btn.textContent = "Escanear tudo";
  btn.disabled = false;
  announce("Varredura concluída.");
}

function safeCandidates() {
  return [...state.values()].filter(({ rule, result }) =>
    rule.risk === "safe" && result && !result.unavailable && (result.reclaimable > 0 || result.reclaimableUnknown) && result.targets.length);
}

function updateCleanSafe() {
  $("#clean-safe").disabled = safeCandidates().length === 0;
}

async function cleanSafe() {
  const list = safeCandidates();
  const total = list.reduce((a, s) => a + s.result.reclaimable, 0);
  const ok = await confirmDialog("Limpar tudo que é seguro",
    [h("p", {}, `${list.length} regras, cerca de ${bytes(total)} (mais o que o pnpm liberar). Feche Chrome, Discord, Cursor e outros apps antes, porque os caches deles estão incluídos.`),
      h("ul", {}, list.map((s) => h("li", {}, `${s.rule.name}: ${s.result.reclaimableUnknown && !s.result.reclaimable ? "?" : bytes(s.result.reclaimable)}`)))],
    "Limpar tudo");
  if (!ok) return;
  for (const s of list) await runClean(s.rule.id, null, { skipConfirm: true });
  announce("Limpeza segura concluída.");
}

// ── Disk explorer ──────────────────────────────────────────────────────
// The folder list arrives at once; each item's size is then measured
// separately (a few at a time) and filled in as it arrives, so a big folder
// like ~/Library no longer looks frozen.
let home = "";
let treePath = "";
let treeGen = 0;

async function openTree(path, refresh = false) {
  const gen = ++treeGen;
  treePath = path;
  const tree = $("#tree");
  $("#tree-refresh").disabled = false;
  renderCrumbs(path);
  tree.replaceChildren(h("p", { class: "tree-msg" }, "Abrindo…"));
  let d;
  try {
    d = await api(`/api/list?${new URLSearchParams({ path })}`);
  } catch (e) {
    tree.replaceChildren(h("p", { class: "tree-msg" }, `Erro: ${e.message}`));
    return;
  }
  if (gen !== treeGen) return;

  const rows = d.children.map((c) => ({ ...c, bytes: null, errors: 0 }));
  const progress = h("p", { class: "tree-msg", "aria-live": "polite" });
  const list = h("div", { role: "list" });
  tree.replaceChildren(d.note ? h("p", { class: "tree-note" }, d.note) : "", list, progress);

  const render = () => {
    const done = rows.filter((r) => r.bytes !== null);
    const max = Math.max(1, ...done.map((r) => r.bytes));
    const sorted = done.length === rows.length ? [...rows].sort((a, b) => b.bytes - a.bytes) : rows;
    list.replaceChildren(...sorted.filter((r) => r.bytes !== 0).map((r) => treeRow(r, max)));
    const total = done.reduce((a, r) => a + r.bytes, 0);
    const errs = done.reduce((a, r) => a + r.errors, 0);
    progress.textContent = done.length < rows.length
      ? `Medindo ${done.length} de ${rows.length}… (${bytes(total)} até agora)`
      : `Total: ${bytes(total)}${errs ? ` · ${errs} itens sem permissão de leitura: veja o aviso de Acesso Total ao Disco no topo` : ""}`;
  };
  render();

  const queue = [...rows];
  const worker = async () => {
    while (queue.length && gen === treeGen) {
      const r = queue.shift();
      try {
        const q = new URLSearchParams({ path: r.path });
        if (refresh) q.set("refresh", "1");
        const u = await api(`/api/size?${q}`);
        r.bytes = u.bytes;
        r.errors = u.errors;
      } catch {
        r.bytes = 0;
      }
      if (gen === treeGen) render();
    }
  };
  await Promise.all([worker(), worker(), worker(), worker()]);
  if (gen === treeGen) announce(`${path}: medição concluída.`);
}

function treeRow(r, max) {
  const ruleName = ruleForPath(r.path);
  const name = r.isDir
    ? h("button", { type: "button", class: "link", onclick: () => openTree(r.path) }, `${r.name}/`)
    : h("span", {}, r.name);
  const actions = h("div", { class: "row-actions" },
    h("button", { type: "button", class: "small", onclick: () => reveal(r.path), "aria-label": `Mostrar ${r.name} no Finder` }, "Finder"),
    r.canTrash
      ? h("button", { type: "button", class: "small danger-outline", onclick: () => trashFromTree(r), "aria-label": `Mover ${r.name} para o Lixo` }, "Lixo")
      : h("span", { class: "badge info", title: r.blocked || "" }, "protegido"));
  return h("div", { class: "tree-row", role: "listitem" },
    h("div", { class: "name" }, name,
      r.note ? h("small", {}, r.note) : null,
      ruleName ? h("small", { class: "rule-link" }, `Limpável pela regra "${ruleName}"`) : null,
      !r.canTrash && r.blocked ? h("small", { class: "sr-only" }, `Protegido: ${r.blocked}`) : null),
    h("div", { class: "bar", "aria-hidden": "true" }, r.bytes === null ? null : barFill(r.bytes / max)),
    h("div", { class: "num" }, r.bytes === null ? "…" : bytes(r.bytes)),
    actions);
}

// Links explorer rows to the rule whose last scan listed the same path.
function ruleForPath(path) {
  for (const { rule, result } of state.values()) {
    if (result?.targets.some((t) => t.path === path)) return rule.name;
  }
  return "";
}

async function reveal(path) {
  try {
    await post("/api/reveal", { path });
  } catch (e) {
    announce(`Erro: ${e.message}`);
  }
}

async function trashFromTree(r) {
  let secret = "";
  try {
    secret = (await api(`/api/inspect?${new URLSearchParams({ path: r.path })}`)).secret;
  } catch { /* the dialog still works without the warning */ }
  const ok = await confirmDialog(`Mover "${r.name}" para o Lixo?`, [
    h("p", {}, `${r.bytes === null ? "" : `${bytes(r.bytes)}. `}Dá para recuperar pelo Finder até o Lixo ser esvaziado. ` +
      `O espaço só é liberado quando você esvaziar o Lixo (regra "Lixo" na Limpeza).`),
    secret ? h("p", { class: "notice error" }, `Atenção: contém ${secret.replace(home, "~")}, que parece um segredo ou repositório git. Tem certeza?`) : null,
  ], "Mover para o Lixo");
  if (!ok) return;
  try {
    await post("/api/trash", { path: r.path });
    announce(`${r.name} foi para o Lixo.`);
    loadDisk();
    openTree(treePath);
  } catch (e) {
    announce(`Erro: ${e.message}`);
    await confirmDialog("Não foi possível mover", [h("p", {}, e.message)], "OK");
  }
}

// Set through CSSOM: the CSP forbids inline style attributes.
function barFill(ratio) {
  const s = h("span");
  s.style.width = `${ratio * 100}%`;
  return s;
}

function renderCrumbs(path) {
  const parts = path.split("/").filter(Boolean);
  const nodes = [h("button", { type: "button", class: "link", onclick: () => openTree("/") }, "/")];
  parts.forEach((p, i) => {
    const full = "/" + parts.slice(0, i + 1).join("/");
    if (i) nodes.push(h("span", {}, "/"));
    nodes.push(i === parts.length - 1
      ? h("strong", { "aria-current": "location" }, p)
      : h("button", { type: "button", class: "link", onclick: () => openTree(full) }, p));
  });
  $("#crumbs").replaceChildren(...nodes);
}

// ── Boot ───────────────────────────────────────────────────────────────
document.addEventListener("DOMContentLoaded", async () => {
  $("#scan-all").addEventListener("click", scanAll);
  $("#clean-safe").addEventListener("click", cleanSafe);
  $("#tree-refresh").addEventListener("click", () => openTree(treePath, true));
  document.querySelectorAll("[data-root]").forEach((b) =>
    b.addEventListener("click", () => openTree(b.dataset.root === "home" ? home : b.dataset.root)));
  try {
    const d = await api("/api/disk");
    home = d.home;
    await Promise.all([loadDisk(), loadRules(), loadPermissions()]);
  } catch (e) {
    $("#disk-text").textContent = `Erro ao falar com o macsweep: ${e.message}`;
  }
});
