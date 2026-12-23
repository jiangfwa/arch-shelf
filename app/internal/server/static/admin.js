var RA_CONFIRM = "Revoke ALL tokens?";
const I18N = {
  en: {
    page_title:"API Tokens",
    new_tok_label:"Your new token (shown once):",
    new_tok_warn:"Copy it now \u2014 it will not be shown again.",
    create_h:"Create a new token", name_label:"Name", days_label:"Expires in",
    opt_30:"30 days", opt_90:"90 days (default)", opt_365:"365 days",
    create_btn:"Create token",
    list_h:"Your tokens", col_name:"Name", col_created:"Created", col_expires:"Expires",
    revoke:"Revoke", revoke_all:"Revoke all tokens", no_tokens:"No active tokens.",
    ra_confirm:"Revoke ALL your tokens? This cannot be undone."
  },
  zh: {
    page_title:"API Token",
    new_tok_label:"\u4f60\u7684\u65b0 token\uff08\u53ea\u663e\u793a\u4e00\u6b21\uff09\uff1a",
    new_tok_warn:"\u73b0\u5728\u590d\u5236\u597d \u2014 \u5173\u95ed\u540e\u65e0\u6cd5\u518d\u67e5\u770b\u3002",
    create_h:"\u751f\u6210\u65b0 token", name_label:"\u540d\u79f0", days_label:"\u6709\u6548\u671f",
    opt_30:"30 \u5929", opt_90:"90 \u5929\uff08\u9ed8\u8ba4\uff09", opt_365:"365 \u5929",
    create_btn:"\u751f\u6210",
    list_h:"\u6211\u7684 token", col_name:"\u540d\u79f0", col_created:"\u521b\u5efa\u65f6\u95f4", col_expires:"\u5230\u671f\u65f6\u95f4",
    revoke:"\u540a\u9500", revoke_all:"\u540a\u9500\u5168\u90e8 token", no_tokens:"\u6682\u65e0\u6709\u6548 token\u3002",
    ra_confirm:"\u540a\u9500\u4f60\u7684\u5168\u90e8 token\uff1f\u6b64\u64cd\u4f5c\u4e0d\u53ef\u64a4\u9500\u3002"
  }
};
let lang = localStorage.getItem("arch-shelf-lang") === "zh" ? "zh" : "en";
const t = k => (I18N[lang] && I18N[lang][k]) || I18N.en[k] || k;
function applyI18n() {
  document.documentElement.lang = lang === "zh" ? "zh-CN" : "en";
  document.querySelectorAll("[data-lang]").forEach(function(b) {
    b.setAttribute("aria-pressed", b.dataset.lang === lang);
  });
  var ids = {
    "page-title":"page_title","new-tok-label":"new_tok_label","new-tok-warn":"new_tok_warn",
    "create-h":"create_h","name-label":"name_label","days-label":"days_label","create-btn":"create_btn",
    "list-h":"list_h","col-name":"col_name","col-created":"col_created","col-expires":"col_expires",
    "revoke-all-btn":"revoke_all","no-tokens":"no_tokens","opt-30":"opt_30","opt-90":"opt_90","opt-365":"opt_365"
  };
  for (var id in ids) {
    var el = document.getElementById(id);
    if (el) el.textContent = t(ids[id]);
  }
  document.querySelectorAll("[data-i18n=revoke]").forEach(function(el) {
    el.textContent = t("revoke");
  });
  RA_CONFIRM = t("ra_confirm");
}
document.addEventListener("click", function(e) {
  var el = e.target.closest("[data-lang]");
  if (el) { lang = el.dataset.lang; localStorage.setItem("arch-shelf-lang", lang); applyI18n(); }
});
document.getElementById("revoke-all-btn") && document.getElementById("revoke-all-btn").addEventListener("click", function(e) {
  if (!confirm(RA_CONFIRM)) e.preventDefault();
});
applyI18n();
