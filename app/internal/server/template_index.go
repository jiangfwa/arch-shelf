package server

import "html/template"

// indexTmpl is the index page template. The page list data is embedded as JSON
// in a <script> block; all rendering is done client-side by the same JS as the
// mockup.
var indexTmpl = template.Must(template.New("index").Parse(indexHTML))

const indexHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.SiteName}}</title>
<style>
:root{
  --bg:#f6f7f9; --surface:#fff; --surface-2:#f1f3f6; --line:#e3e6eb; --line-strong:#cfd5dd;
  --fg:#141a22; --fg-2:#3a4552; --muted:#6b7684; --accent:#4f46e5; --accent-soft:#eef0ff;
  --warn:#9a6700; --warn-soft:#fff6db; --shadow:0 1px 2px rgba(16,24,40,.04),0 1px 3px rgba(16,24,40,.06);
  --shadow-hover:0 4px 10px rgba(16,24,40,.06),0 12px 28px rgba(16,24,40,.08);
  --sans:-apple-system,BlinkMacSystemFont,"Segoe UI","PingFang SC","Hiragino Sans GB","Microsoft YaHei",sans-serif;
  --mono:ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;
  --r:12px;
}
@media (prefers-color-scheme: dark){
  :root{ --bg:#0d1117; --surface:#151b23; --surface-2:#1b232d; --line:#262f3a; --line-strong:#334050;
    --fg:#e8edf3; --fg-2:#c2cbd6; --muted:#8a96a5; --accent:#8b85ff; --accent-soft:#22224a;
    --warn:#e3b341; --warn-soft:#2d2410; --shadow:none; --shadow-hover:0 8px 24px rgba(0,0,0,.35); }
}
*{box-sizing:border-box}
html{-webkit-text-size-adjust:100%}
body{margin:0;overflow-x:hidden;background:var(--bg);color:var(--fg);font:14.5px/1.6 var(--sans)}
a{color:inherit}
button{font:inherit;color:inherit}
.sr{position:absolute;width:1px;height:1px;overflow:hidden;clip:rect(0 0 0 0)}
.bar{position:sticky;top:0;z-index:10;background:color-mix(in srgb,var(--bg) 82%,transparent);
  backdrop-filter:saturate(1.4) blur(10px);-webkit-backdrop-filter:saturate(1.4) blur(10px);border-bottom:1px solid var(--line)}
.bar-in{max-width:1200px;margin:0 auto;padding:10px 20px;display:flex;align-items:center;gap:14px}
.brand{display:flex;align-items:center;gap:9px;font-weight:650;letter-spacing:-.01em;text-decoration:none;white-space:nowrap}
.logo{width:26px;height:26px;border-radius:7px;background:linear-gradient(135deg,var(--accent),#06b6d4);display:grid;place-items:center}
.logo svg{width:15px;height:15px}
.search{flex:1;max-width:520px;position:relative}
.search input{width:100%;font:14px var(--sans);padding:8px 36px 8px 34px;border-radius:9px;border:1px solid var(--line);
  background:var(--surface);color:var(--fg);outline:none;transition:border-color .15s,box-shadow .15s}
.search input:focus{border-color:var(--accent);box-shadow:0 0 0 3px var(--accent-soft)}
.search .ico{position:absolute;left:11px;top:50%;transform:translateY(-50%);width:15px;height:15px;color:var(--muted)}
.search kbd{position:absolute;right:9px;top:50%;transform:translateY(-50%);font:11px var(--mono);color:var(--muted);
  border:1px solid var(--line-strong);border-radius:5px;padding:0 5px;background:var(--surface-2)}
.spacer{flex:1}
.seg{display:inline-flex;border:1px solid var(--line);border-radius:8px;background:var(--surface);padding:2px}
.seg button{border:0;background:none;padding:4px 10px;border-radius:6px;font-size:12.5px;color:var(--muted);cursor:pointer;white-space:nowrap}
.seg button[aria-pressed=true]{background:var(--accent-soft);color:var(--accent);font-weight:600}
.btn{display:inline-flex;align-items:center;gap:6px;border:1px solid var(--line);background:var(--surface);border-radius:8px;
  padding:5px 11px;font-size:12.5px;text-decoration:none;white-space:nowrap;cursor:pointer}
.btn:hover{border-color:var(--line-strong)}
.wrap{max-width:1200px;margin:0 auto;padding:22px 20px 64px}
.head{display:flex;flex-wrap:wrap;align-items:flex-end;justify-content:space-between;gap:10px 20px;margin-bottom:16px}
.crumb{font-size:12.5px;color:var(--muted);margin-bottom:2px}
.crumb a{color:var(--accent);text-decoration:none;cursor:pointer}
h1{font-size:26px;line-height:1.25;margin:0;letter-spacing:-.02em;display:flex;align-items:center;gap:10px}
.stats{font-size:13px;color:var(--muted)}
.stats b{color:var(--fg-2);font-weight:600}
.filters{display:flex;flex-direction:column;gap:10px;padding:12px 14px;background:var(--surface);border:1px solid var(--line);
  border-radius:var(--r);margin-bottom:18px;box-shadow:var(--shadow)}
.frow{display:flex;align-items:flex-start;gap:10px}
.flabel{flex:0 0 64px;font-size:12px;font-weight:600;color:var(--muted);padding-top:5px;text-transform:uppercase;letter-spacing:.04em}
.chips{display:flex;flex-wrap:wrap;gap:6px;flex:1;min-width:0}
.chip{display:inline-flex;align-items:center;gap:6px;border:1px solid var(--line);background:var(--surface);color:var(--fg-2);
  border-radius:999px;padding:3px 10px 3px 4px;font-size:12.5px;cursor:pointer;transition:border-color .12s,background .12s}
.chip.tag{padding:3px 10px}
.chip:hover{border-color:var(--line-strong)}
.chip[aria-pressed=true]{background:var(--accent-soft);border-color:var(--accent);color:var(--accent)}
.chip .n{font:11px var(--mono);color:var(--muted)}
.chip[aria-pressed=true] .n{color:var(--accent)}
.frow.tools{justify-content:space-between;flex-wrap:wrap;border-top:1px dashed var(--line);padding-top:10px}
.tools-l,.tools-r{display:flex;align-items:center;gap:8px;flex-wrap:wrap}
.tlabel{font-size:12px;color:var(--muted)}
.clear{border:0;background:none;color:var(--accent);font-size:12.5px;cursor:pointer;padding:4px 6px}
.clear[hidden]{display:none}
.more{border:1px dashed var(--line-strong);background:none;color:var(--muted);border-radius:999px;padding:3px 10px;font-size:12.5px;cursor:pointer}
.more:hover{color:var(--accent);border-color:var(--accent)}
.av{width:20px;height:20px;border-radius:50%;display:inline-grid;place-items:center;font-size:10px;font-weight:700;color:#fff;flex:0 0 auto;letter-spacing:0}
.av.lg{width:34px;height:34px;font-size:14px}
.group-h{display:flex;align-items:center;gap:8px;font-size:15px;font-weight:650;margin:22px 0 10px}
.group-h:first-child{margin-top:0}
.group-h .n{font:12px var(--mono);color:var(--muted);font-weight:400}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(300px,1fr));gap:14px}
.card{position:relative;display:flex;flex-direction:column;gap:10px;background:var(--surface);border:1px solid var(--line);
  border-radius:var(--r);padding:16px 16px 14px;box-shadow:var(--shadow);transition:transform .15s,box-shadow .15s,border-color .15s;min-width:0}
.card:hover{transform:translateY(-2px);box-shadow:var(--shadow-hover);border-color:var(--line-strong)}
.card:focus-within{border-color:var(--accent)}
.card .top{display:flex;align-items:center;gap:7px;font-size:12.5px;color:var(--muted);min-width:0}
.card .who{position:relative;z-index:2;display:inline-flex;align-items:center;gap:6px;color:var(--fg-2);text-decoration:none;font-weight:550;cursor:pointer;border:0;background:none;padding:0}
.card .who:hover{color:var(--accent)}
.card .dot{opacity:.5}
.card h2{font-size:16px;line-height:1.4;margin:0;letter-spacing:-.01em;display:-webkit-box;-webkit-line-clamp:2;-webkit-box-orient:vertical;overflow:hidden}
.card h2 a{text-decoration:none}
.card h2 a::after{content:"";position:absolute;inset:0;border-radius:var(--r)}
.card h2 a:focus-visible{outline:none}
.card p{margin:0;color:var(--fg-2);font-size:13.5px;line-height:1.6;display:-webkit-box;-webkit-line-clamp:3;-webkit-box-orient:vertical;overflow:hidden}
.card p.none{color:var(--muted);font-style:italic}
.tags{display:flex;flex-wrap:wrap;gap:5px;margin-top:auto}
.tg{position:relative;z-index:2;font-size:11.5px;padding:1px 8px;border-radius:6px;background:var(--surface-2);color:var(--fg-2);border:0;cursor:pointer}
.tg:hover{color:var(--accent)}
.tg.on{background:var(--accent-soft);color:var(--accent)}
.foot{display:flex;justify-content:space-between;align-items:center;gap:10px;padding-top:10px;border-top:1px solid var(--line);font-size:12px;color:var(--muted)}
.foot code{font:11.5px var(--mono);overflow:hidden;text-overflow:ellipsis;white-space:nowrap;min-width:0;flex:1}
.foot span{white-space:nowrap;flex:0 0 auto}
.badge{display:inline-flex;align-items:center;gap:4px;font-size:11.5px;color:var(--warn);background:var(--warn-soft);border-radius:6px;padding:1px 7px;white-space:nowrap}
.new{font-size:10.5px;font-weight:700;color:#fff;background:var(--accent);border-radius:5px;padding:0 6px;margin-left:auto;letter-spacing:.03em}
.list{background:var(--surface);border:1px solid var(--line);border-radius:var(--r);overflow:hidden;box-shadow:var(--shadow)}
.row{position:relative;display:grid;grid-template-columns:minmax(0,1fr) 150px 96px;gap:16px;align-items:center;padding:11px 16px;border-top:1px solid var(--line)}
.row:first-child{border-top:0}
.row:hover{background:var(--surface-2)}
.row .t{min-width:0}
.row .t a{font-weight:600;text-decoration:none}
.row .t a::after{content:"";position:absolute;inset:0}
.row .t .s{font-size:12.5px;color:var(--muted);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.row .who{position:relative;z-index:2;display:inline-flex;align-items:center;gap:6px;font-size:12.5px;color:var(--fg-2);cursor:pointer;border:0;background:none;padding:0;min-width:0}
.row .d{font:12px var(--mono);color:var(--muted);text-align:right}
.empty{text-align:center;color:var(--muted);padding:56px 0}
.empty b{display:block;color:var(--fg-2);font-size:15px;margin-bottom:4px}
.publish{margin-top:36px;display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1.4fr);gap:18px;background:var(--surface);border:1px solid var(--line);border-radius:var(--r);padding:18px;box-shadow:var(--shadow)}
.publish h3{margin:0 0 6px;font-size:15px}
.publish p{margin:0 0 8px;color:var(--fg-2);font-size:13px}
.publish ul{margin:0;padding-left:18px;color:var(--fg-2);font-size:13px}
.publish code{font:12px var(--mono)}
.code{position:relative;background:var(--surface-2);border:1px solid var(--line);border-radius:9px;padding:12px 14px;font:12px/1.65 var(--mono);white-space:pre;overflow:auto;color:var(--fg-2)}
.copy{position:absolute;top:8px;right:8px}
@media (max-width:760px){
  .bar-in{flex-wrap:wrap;padding:10px 14px}
  .search{order:3;flex-basis:100%;max-width:none}
  .search kbd{display:none}
  .brand span.full{display:none}
  .wrap{padding:16px 14px 48px}
  .flabel{flex-basis:auto;padding-top:0}
  .frow{flex-direction:column;gap:6px}
  .frow.tools{flex-direction:row}
  .grid{grid-template-columns:1fr}
  .row{grid-template-columns:minmax(0,1fr) 84px}
  .row .who{display:none}
  .publish{grid-template-columns:minmax(0,1fr)}
  .bar .btn{display:none}
  .seg button{padding:4px 8px}
  h1{font-size:22px}
}
</style>
</head>
<body>
<div class="bar"><div class="bar-in">
  <a class="brand" href="/" data-home>
    <span class="logo" aria-hidden="true"><svg viewBox="0 0 16 16" fill="none" stroke="#fff" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="2" width="5" height="5" rx="1"/><rect x="9" y="9" width="5" height="5" rx="1"/><path d="M7 4.5h2.5a2 2 0 0 1 2 2V9"/></svg></span>
    <span>{{.SiteName}}</span>
  </a>
  <label class="search">
    <span class="sr" data-i18n="search_label"></span>
    <svg class="ico" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.6" aria-hidden="true"><circle cx="7" cy="7" r="4.5"/><path d="m10.5 10.5 3 3" stroke-linecap="round"/></svg>
    <input id="q" type="search" autocomplete="off" data-i18n-ph="search_ph">
    <kbd>/</kbd>
  </label>
  <span class="spacer"></span>
  <div class="seg" role="group" aria-label="Language">
    <button type="button" data-lang="en" aria-pressed="true">EN</button>
    <button type="button" data-lang="zh" aria-pressed="false">中文</button>
  </div>
  <a class="btn" href="{{.AdminURL}}/" data-i18n="tokens"></a>
</div></div>

<main class="wrap">
  <div class="head">
    <div>
      <div class="crumb" id="crumb" hidden><a href="/" data-home data-i18n="all_pages"></a> / <span id="crumb-user"></span></div>
      <h1 id="title"></h1>
    </div>
    <div class="stats" id="stats"></div>
  </div>

  <section class="filters" aria-label="Filters">
    <div class="frow" id="author-row">
      <div class="flabel" data-i18n="authors"></div>
      <div class="chips" id="authors"></div>
    </div>
    <div class="frow">
      <div class="flabel" data-i18n="tags"></div>
      <div class="chips" id="tagchips"></div>
    </div>
    <div class="frow tools">
      <div class="tools-l">
        <span class="tlabel" data-i18n="sort"></span>
        <div class="seg" id="sort" role="group">
          <button type="button" data-sort="date" aria-pressed="true" data-i18n="sort_date"></button>
          <button type="button" data-sort="updated" aria-pressed="false" data-i18n="sort_updated"></button>
          <button type="button" data-sort="title" aria-pressed="false" data-i18n="sort_title"></button>
        </div>
        <button type="button" class="clear" id="clear" hidden data-i18n="clear"></button>
      </div>
      <div class="tools-r">
        <div class="seg" id="group" role="group">
          <button type="button" data-group="none" aria-pressed="true" data-i18n="g_none"></button>
          <button type="button" data-group="author" aria-pressed="false" data-i18n="g_author"></button>
        </div>
        <div class="seg" id="view" role="group">
          <button type="button" data-view="grid" aria-pressed="true" data-i18n="v_grid"></button>
          <button type="button" data-view="list" aria-pressed="false" data-i18n="v_list"></button>
        </div>
      </div>
    </div>
  </section>

  <div id="out"></div>

  <section class="publish">
    <div>
      <h3 data-i18n="pub_h"></h3>
      <p data-i18n="pub_p"></p>
      <ul>
        <li data-i18n-html="pub_1"></li>
        <li data-i18n-html="pub_2"></li>
        <li data-i18n-html="pub_3"></li>
      </ul>
    </div>
    <div class="code" id="snippet">curl -fsS -X PUT \
  -H "Authorization: Bearer ${SHELF_TOKEN}" \
  -H "Content-Type: text/html; charset=utf-8" \
  --data-binary @2026-12-23-my-design.html \
  {{.AdminURL}}/api/v1/pages/2026-12-23-my-design.html<button type="button" class="btn copy" id="copy" data-i18n="copy"></button></div>
  </section>
</main>

<script>
const SITE_NAME = {{.SiteName}};
const I18N = {
  en: {
    search_label:"Search pages", search_ph:"Search title, summary, tag or author", tokens:"API tokens \u2197",
    all_pages:"All pages", h_all:"Architecture pages", h_user:"{u}\u2019s pages",
    stats:"<b>{n}</b> pages \u00b7 <b>{a}</b> authors \u00b7 last update <b>{t}</b>", stats_u:"<b>{n}</b> pages \u00b7 last update <b>{t}</b>", more:"+{n} more", less:"Show less", stats_f:"Showing <b>{m}</b> of <b>{n}</b>",
    authors:"Authors", tags:"Tags", sort:"Sort", sort_date:"Newest", sort_updated:"Recently updated", sort_title:"A\u2013Z",
    clear:"Clear filters", g_none:"No grouping", g_author:"By author", v_grid:"Cards", v_list:"List",
    missing:"Missing page info", no_summary:"No arch:summary in this page.", updated:"updated {t}", new:"NEW",
    empty_h:"No matching pages", empty_p:"Try a different search or clear the filters.",
    pub_h:"Publish a page", pub_p:"Agents upload with a personal token from the admin site. Same file name overwrites.",
    pub_1:"Put <code>&lt;title&gt;</code>, <code>arch:date</code>, <code>arch:summary</code> and <code>arch:tags</code> in the page head.",
    pub_2:"File name: lowercase letters, digits and hyphens, ending in <code>.html</code>.",
    pub_3:"Your page goes to <code>/&lt;your-email-prefix&gt;/&lt;file&gt;.html</code>.",
    copy:"Copy", copied:"Copied",
    ago_now:"just now", ago_m:"{n} min ago", ago_h:"{n} h ago", ago_d:"{n} days ago", ago_1d:"yesterday"
  },
  zh: {
    search_label:"\u641c\u7d22\u9875\u9762", search_ph:"\u641c\u7d22\u6807\u9898\u3001\u6458\u8981\u3001\u6807\u7b7e\u6216\u4f5c\u8005", tokens:"API Token \u2197",
    all_pages:"\u5168\u90e8\u9875\u9762", h_all:"\u67b6\u6784\u9875", h_user:"{u} \u7684\u9875\u9762",
    stats:"<b>{n}</b> \u7bc7 \u00b7 <b>{a}</b> \u4f4d\u4f5c\u8005 \u00b7 \u6700\u8fd1\u66f4\u65b0 <b>{t}</b>", stats_u:"<b>{n}</b> \u7bc7 \u00b7 \u6700\u8fd1\u66f4\u65b0 <b>{t}</b>", more:"\u518d\u663e\u793a {n} \u4e2a", less:"\u6536\u8d77", stats_f:"\u663e\u793a <b>{m}</b> / <b>{n}</b> \u7bc7",
    authors:"\u4f5c\u8005", tags:"\u6807\u7b7e", sort:"\u6392\u5e8f", sort_date:"\u6700\u65b0", sort_updated:"\u6700\u8fd1\u66f4\u65b0", sort_title:"\u6807\u9898",
    clear:"\u6e05\u9664\u7b5b\u9009", g_none:"\u4e0d\u5206\u7ec4", g_author:"\u6309\u4f5c\u8005", v_grid:"\u5361\u7247", v_list:"\u5217\u8868",
    missing:"\u7f3a\u5c11\u9875\u9762\u4fe1\u606f", no_summary:"\u9875\u9762\u91cc\u6ca1\u6709 arch:summary\u3002", updated:"{t}\u66f4\u65b0", new:"\u65b0",
    empty_h:"\u6ca1\u6709\u5339\u914d\u7684\u9875\u9762", empty_p:"\u6362\u4e2a\u5173\u952e\u8bcd\uff0c\u6216\u6e05\u9664\u7b5b\u9009\u3002",
    pub_h:"\u53d1\u5e03\u9875\u9762", pub_p:"agent \u7528\u7ba1\u7406\u7ad9\u751f\u6210\u7684\u4e2a\u4eba token \u4e0a\u4f20\uff0c\u540c\u540d\u6587\u4ef6\u76f4\u63a5\u8986\u76d6\u3002",
    pub_1:"\u9875\u9762\u5934\u90e8\u5199 <code>&lt;title&gt;</code>\u3001<code>arch:date</code>\u3001<code>arch:summary</code>\u3001<code>arch:tags</code>\u3002",
    pub_2:"\u6587\u4ef6\u540d\u53ea\u7528\u5c0f\u5199\u5b57\u6bcd\u3001\u6570\u5b57\u548c\u8fde\u5b57\u7b26\uff0c\u4ee5 <code>.html</code> \u7ed3\u5c3e\u3002",
    pub_3:"\u9875\u9762\u5730\u5740\u662f <code>/&lt;\u90ae\u7b71\u524d\u7f00&gt;/&lt;\u6587\u4ef6\u540d&gt;.html</code>\u3002",
    copy:"\u590d\u5236", copied:"\u5df2\u590d\u5236",
    ago_now:"\u521a\u521a", ago_m:"{n} \u5206\u949f\u524d", ago_h:"{n} \u5c0f\u65f6\u524d", ago_d:"{n} \u5929\u524d", ago_1d:"\u6628\u5929"
  }
};

const PAGES = {{.PagesJSON}};
const INIT_USER = {{if .FilterUser}}"{{.FilterUser}}"{{else}}null{{end}};

const AV_COLORS = ["#4f46e5","#0891b2","#c2410c","#15803d","#be185d","#7c3aed","#b45309","#0f766e"];
const S = { q:"", user:INIT_USER, tags:new Set(), sort:"date", group:"none", view:"grid", lang:"en", allTags:false };
const TAG_LIMIT = 12;
const $ = s => document.querySelector(s);
const esc = s => String(s).replace(/[&<>"']/g, c => ({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;"}[c]));
const t = (k, v={}) => (I18N[S.lang][k] ?? I18N.en[k]).replace(/\{(\w+)\}/g, (_, x) => v[x]);
const hash = s => [...s].reduce((h, c) => (h * 31 + c.charCodeAt(0)) >>> 0, 7);
const avatar = (u, cls="") => '<span class="av ' + cls + '" style="background:' + AV_COLORS[hash(u) % AV_COLORS.length] + '" aria-hidden="true">' + esc(u[0].toUpperCase()) + '</span>';
const titleOf = p => p.missing ? p.file.replace(/\.html$/, "") : p.title;
const dateOf = p => p.date || p.updated.slice(0, 10);

function ago(iso){
  const m = Math.max(0, (Date.now() - new Date(iso)) / 60000);
  if (m < 2) return t("ago_now");
  if (m < 60) return t("ago_m", {n: Math.round(m)});
  if (m < 60 * 24) return t("ago_h", {n: Math.round(m / 60)});
  const d = Math.round(m / 1440);
  return d === 1 ? t("ago_1d") : t("ago_d", {n: d});
}
const isNew = p => (Date.now() - new Date(p.updated)) < 3 * 864e5;

function matches(p, ignoreTags){
  if (S.user && p.user !== S.user) return false;
  if (!ignoreTags) for (const tg of S.tags) if (!p.tags.includes(tg)) return false;
  if (!S.q) return true;
  const hay = [titleOf(p), p.summary, p.user, p.file, ...(p.tags||[])].join(" ").toLowerCase();
  return S.q.toLowerCase().split(/\s+/).filter(Boolean).every(w => hay.includes(w));
}

function sorted(list){
  const by = {
    date: (a, b) => dateOf(b).localeCompare(dateOf(a)) || b.updated.localeCompare(a.updated),
    updated: (a, b) => b.updated.localeCompare(a.updated),
    title: (a, b) => titleOf(a).localeCompare(titleOf(b), S.lang === "zh" ? "zh-CN" : "en")
  }[S.sort];
  return [...list].sort(by);
}

function cardHTML(p){
  const tags = (p.tags||[]).map(tg => '<button type="button" class="tg' + (S.tags.has(tg) ? " on" : "") + '" data-tag="' + esc(tg) + '">' + esc(tg) + '</button>').join("");
  return '<article class="card"><div class="top"><button type="button" class="who" data-user="' + esc(p.user) + '">' + avatar(p.user) + esc(p.user) + '</button><span class="dot">\u00b7</span><span>' + esc(dateOf(p)) + '</span>' +
    (isNew(p) ? '<span class="new">' + t("new") + '</span>' : '') +
    '</div><h2><a href="/' + esc(p.user) + '/' + esc(p.file) + '">' + esc(titleOf(p)) + '</a></h2>' +
    (p.missing ? '<p class="none">' + t("no_summary") + '</p>' : '<p>' + esc(p.summary) + '</p>') +
    '<div class="tags">' + (p.missing ? '<span class="badge">\u26a0 ' + t("missing") + '</span>' : tags) + '</div>' +
    '<div class="foot"><code>/' + esc(p.user) + '/' + esc(p.file) + '</code><span>' + t("updated", {t: ago(p.updated)}) + '</span></div></article>';
}

function rowHTML(p){
  return '<div class="row"><div class="t"><a href="/' + esc(p.user) + '/' + esc(p.file) + '">' + esc(titleOf(p)) + '</a><div class="s">' +
    (p.missing ? '<span class="badge">\u26a0 ' + t("missing") + '</span>' : esc(p.summary)) +
    '</div></div><button type="button" class="who" data-user="' + esc(p.user) + '">' + avatar(p.user) + esc(p.user) + '</button><div class="d">' + esc(dateOf(p)) + '</div></div>';
}

function block(list){
  return S.view === "grid"
    ? '<div class="grid">' + list.map(cardHTML).join("") + '</div>'
    : '<div class="list">' + list.map(rowHTML).join("") + '</div>';
}

function render(){
  document.documentElement.lang = S.lang === "zh" ? "zh-CN" : "en";
  document.querySelectorAll("[data-i18n]").forEach(el => {
    const keep = el.querySelector("svg"); el.textContent = t(el.dataset.i18n); if (keep) el.prepend(keep);
  });
  document.querySelectorAll("[data-i18n-html]").forEach(el => el.innerHTML = t(el.dataset.i18nHtml));
  document.querySelectorAll("[data-i18n-ph]").forEach(el => el.placeholder = t(el.dataset.i18nPh));
  document.querySelectorAll("[data-lang]").forEach(b => b.setAttribute("aria-pressed", b.dataset.lang === S.lang));
  $("#copy").textContent = t("copy");

  const scope = S.user ? PAGES.filter(p => p.user === S.user) : PAGES;
  $("#crumb").hidden = !S.user;
  if (S.user) $("#crumb-user").textContent = S.user;
  $("#title").innerHTML = S.user ? avatar(S.user, "lg") + esc(t("h_user", {u: S.user})) : esc(t("h_all"));
  $("#author-row").style.display = S.user ? "none" : "";
  document.title = (S.user ? t("h_user", {u: S.user}) : t("h_all")) + " \u00b7 " + SITE_NAME;

  const shown = sorted(PAGES.filter(p => matches(p)));
  const latest = scope.reduce((a, p) => p.updated > a ? p.updated : a, "");
  const authors = new Set(scope.map(p => p.user));
  const filtered = S.q || S.tags.size;
  $("#stats").innerHTML = filtered
    ? t("stats_f", {m: shown.length, n: scope.length})
    : S.user ? t("stats_u", {n: scope.length, t: ago(latest)}) : t("stats", {n: scope.length, a: authors.size, t: ago(latest)});

  const counts = {};
  PAGES.forEach(p => counts[p.user] = (counts[p.user] || 0) + 1);
  $("#authors").innerHTML = Object.keys(counts).sort((a, b) => counts[b] - counts[a] || a.localeCompare(b))
    .map(u => '<button type="button" class="chip" data-user="' + esc(u) + '" aria-pressed="' + (S.user === u) + '">' + avatar(u) + esc(u) + ' <span class="n">' + counts[u] + '</span></button>').join("");

  const pool = PAGES.filter(p => matches(p, true));
  const tc = {};
  pool.forEach(p => (p.tags||[]).forEach(tg => tc[tg] = (tc[tg] || 0) + 1));
  const allTags = Object.keys(tc).concat([...S.tags].filter(tg => !tc[tg]));
  allTags.sort((a, b) => S.tags.has(b) - S.tags.has(a) || (tc[b] || 0) - (tc[a] || 0) || a.localeCompare(b));
  const visible = S.allTags ? allTags : allTags.slice(0, TAG_LIMIT);
  $("#tagchips").innerHTML = visible.map(tg => {
    const on = S.tags.has(tg);
    return '<button type="button" class="chip tag" data-tag="' + esc(tg) + '" aria-pressed="' + on + '">' + esc(tg) + ' <span class="n">' + (tc[tg] || 0) + '</span></button>';
  }).join("") + (allTags.length > TAG_LIMIT
    ? '<button type="button" class="more" id="more">' + (S.allTags ? t("less") : t("more", {n: allTags.length - TAG_LIMIT})) + '</button>' : "");

  document.querySelectorAll("#sort button").forEach(b => b.setAttribute("aria-pressed", b.dataset.sort === S.sort));
  document.querySelectorAll("#group button").forEach(b => b.setAttribute("aria-pressed", b.dataset.group === S.group));
  document.querySelectorAll("#view button").forEach(b => b.setAttribute("aria-pressed", b.dataset.view === S.view));
  $("#group").style.display = S.user ? "none" : "";
  $("#clear").hidden = !filtered;

  if (!shown.length){
    $("#out").innerHTML = '<div class="empty"><b>' + t("empty_h") + '</b>' + t("empty_p") + '</div>';
    return;
  }
  if (S.group === "author" && !S.user){
    const groups = {};
    shown.forEach(p => (groups[p.user] = groups[p.user] || []).push(p));
    $("#out").innerHTML = Object.entries(groups).map(([u, l]) =>
      '<div class="group-h">' + avatar(u) + esc(u) + ' <span class="n">' + l.length + '</span></div>' + block(l)).join("");
  } else {
    $("#out").innerHTML = block(shown);
  }
}

document.addEventListener("click", e => {
  const el = e.target.closest("button, a");
  if (!el) return;
  if (el.matches("[data-home]")) { e.preventDefault(); location.href = "/"; return; }
  if (el.dataset.lang) { S.lang = el.dataset.lang; localStorage.setItem("arch-shelf-lang", S.lang); render(); return; }
  if (el.dataset.user && !el.matches("[data-home]")) {
    e.preventDefault();
    S.tags.clear();
    S.user = el.dataset.user;
    history.pushState({}, "", "/" + el.dataset.user + "/");
    window.scrollTo({top: 0});
    render();
    return;
  }
  if (el.dataset.tag) { const tg = el.dataset.tag; S.tags.has(tg) ? S.tags.delete(tg) : S.tags.add(tg); render(); return; }
  if (el.dataset.sort) { S.sort = el.dataset.sort; render(); return; }
  if (el.dataset.group) { S.group = el.dataset.group; render(); return; }
  if (el.dataset.view) { S.view = el.dataset.view; render(); return; }
  if (el.id === "more") { S.allTags = !S.allTags; render(); return; }
  if (el.id === "clear") { S.q = ""; $("#q").value = ""; S.tags.clear(); render(); return; }
  if (el.id === "copy") {
    const text = $("#snippet").firstChild.textContent;
    navigator.clipboard?.writeText(text).then(() => { el.textContent = t("copied"); setTimeout(() => el.textContent = t("copy"), 1400); });
    return;
  }
});
window.addEventListener("popstate", () => {
  const m = location.pathname.match(/^\/([a-z0-9._-]+)\/?$/);
  S.user = m ? m[1] : null;
  render();
});
$("#q").addEventListener("input", e => { S.q = e.target.value.trim(); render(); });
document.addEventListener("keydown", e => {
  if (e.key === "/" && document.activeElement !== $("#q")) { e.preventDefault(); $("#q").focus(); }
  if (e.key === "Escape" && document.activeElement === $("#q")) { $("#q").value = ""; S.q = ""; render(); $("#q").blur(); }
});
S.lang = localStorage.getItem("arch-shelf-lang") === "zh" ? "zh" : "en";
render();
</script>
</body>
</html>`
