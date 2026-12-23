package server

import (
	"html/template"
	"net/http"

	"github.com/jiangfwa/arch-shelf/app/internal/token"
)

type adminPageData struct {
	User     string
	Tokens   []token.ListEntry
	CSRF     string
	NewToken string // shown once after creation; empty on GET
	AdminURL string
	SiteName string
}

var adminTmpl = template.Must(template.New("admin").Parse(adminHTML))

func renderAdminPage(w http.ResponseWriter, data adminPageData) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	adminTmpl.Execute(w, data) //nolint:errcheck
}

// adminHTML uses only external same-origin CSS and JS so it passes the
// Content-Security-Policy: default-src 'self'; frame-ancestors 'none' header.
// No inline style attributes, no inline script, no onclick handlers.
const adminHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{.SiteName}} · API Tokens</title>
<link rel="stylesheet" href="/static/admin.css">
</head>
<body>
<div class="bar"><div class="bar-in">
  <a class="brand" href="{{.AdminURL}}/">{{.SiteName}} Admin</a>
  <span class="spacer"></span>
  <div class="seg" role="group" aria-label="Language">
    <button type="button" data-lang="en" aria-pressed="true">EN</button>
    <button type="button" data-lang="zh" aria-pressed="false">中文</button>
  </div>
</div></div>

<main class="wrap">
  <h1 id="page-title"></h1>
  <p id="page-desc" class="page-desc">Tokens for {{.User}}.</p>

  {{if .NewToken}}
  <div class="new-token">
    <div class="label" id="new-tok-label"></div>
    <div class="tok" id="new-tok-value">{{.NewToken}}</div>
    <div class="label" id="new-tok-warn"></div>
  </div>
  {{end}}

  <div class="card">
    <h2 id="create-h"></h2>
    <form method="POST" action="/tokens">
      <input type="hidden" name="csrf" value="{{.CSRF}}">
      <div class="form-row">
        <div class="field">
          <label for="tok-name" id="name-label"></label>
          <input type="text" id="tok-name" name="name" placeholder="" autocomplete="off" maxlength="80">
        </div>
        <div class="field">
          <label for="tok-days" id="days-label"></label>
          <select id="tok-days" name="days">
            <option value="30" id="opt-30">30 days</option>
            <option value="90" selected id="opt-90">90 days (default)</option>
            <option value="365" id="opt-365">365 days</option>
          </select>
        </div>
        <button type="submit" class="btn primary" id="create-btn">Create token</button>
      </div>
    </form>
  </div>

  <div class="card">
    <h2 id="list-h">Your tokens</h2>
    {{if .Tokens}}
    <table>
      <thead><tr><th id="col-name">Name</th><th id="col-created">Created</th><th id="col-expires">Expires</th><th></th></tr></thead>
      <tbody>
        {{range .Tokens}}
        <tr class="{{if .Expired}}expired{{end}}">
          <td>{{.Name}}</td>
          <td class="mono">{{.CreatedAt.Format "2006-01-02"}}</td>
          <td class="mono">{{.ExpiresAt.Format "2006-01-02"}}</td>
          <td>
            <form method="POST" action="/tokens/revoke">
              <input type="hidden" name="csrf" value="{{$.CSRF}}">
              <input type="hidden" name="hash" value="{{.Hash}}">
              <button type="submit" class="btn danger" data-i18n="revoke">Revoke</button>
            </form>
          </td>
        </tr>
        {{end}}
      </tbody>
    </table>
    <div class="revoke-all">
      <form method="POST" action="/tokens/revoke-all">
        <input type="hidden" name="csrf" value="{{.CSRF}}">
        <button type="submit" class="btn danger" id="revoke-all-btn">Revoke all tokens</button>
      </form>
    </div>
    {{else}}
    <p class="empty-msg" id="no-tokens">No active tokens.</p>
    {{end}}
  </div>
</main>

<script src="/static/admin.js"></script>
</body>
</html>`
