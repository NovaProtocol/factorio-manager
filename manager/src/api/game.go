package api

import "net/http"

// GamePage is the Game category: the fleet's live platform and planet views.
func GamePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html;charset=UTF-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(gamePageHTML))
}

func PlanetsPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html;charset=UTF-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(planetsPageHTML))
}

const gamePageHTML = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>Game</title>
<style>
body{font:14px/1.4 system-ui,sans-serif;background:#16191d;color:#d8dee6;margin:0;padding:24px}
h1{font-size:18px;font-weight:600;margin:0 0 16px}
.tabs a{color:#9fb3c8;text-decoration:none;margin-right:18px;padding:6px 0}
.tabs a:hover{color:#fff}
.card{max-width:560px;background:#1c2127;border:1px solid #2a3038;border-radius:8px;padding:18px;margin-top:14px}
.muted{color:#6b7a8c}
a.button{display:inline-block;background:#2c6e49;color:#fff;text-decoration:none;border-radius:4px;padding:8px 14px;margin-top:12px}
</style></head>
<body>
<div class="tabs"><a href="/game">Game</a><a href="/platforms">Platforms</a><a href="/planets">Planets</a></div>
<h1>Game</h1>
<p class="muted">Live fleet data from the platform and planet streams.</p>
<div class="card">
  <h2>Platforms</h2>
  <p>Live inventory, requests, location, copy checks and a forced rebuild.</p>
  <a class="button" href="/platforms">Open platforms</a>
</div>
<div class="card">
  <h2>Planets</h2>
  <p>Server state, UPS, speed, players and tick.</p>
  <a class="button" href="/planets">Open planets</a>
</div>
</body></html>`

const planetsPageHTML = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>Planets</title>
<style>
body{font:14px/1.4 system-ui,sans-serif;background:#16191d;color:#d8dee6;margin:0;padding:24px}
h1{font-size:18px;font-weight:600;margin:0 0 16px}
.tabs a{color:#9fb3c8;text-decoration:none;margin-right:18px;padding:6px 0}
.tabs a:hover{color:#fff}
table{border-collapse:collapse;width:100%}
th,td{text-align:left;padding:7px 10px;border-bottom:1px solid #2a3038}
th{color:#8fa3b8;font-weight:500;font-size:12px;text-transform:uppercase;letter-spacing:.04em}
tr:hover td{background:#1c2127}
.ok{color:#98c379}.bad{color:#e06c75}.muted{color:#6b7a8c}
</style></head>
<body>
<div class="tabs"><a href="/game">Game</a><a href="/platforms">Platforms</a><a href="/planets">Planets</a></div>
<h1>Planets</h1>
<p class="muted">Live state from every server. UPS lives here.</p>
<div id="app">Loading…</div>
<script>
const fmt = n => n === null || n === undefined ? '—' : Number(n).toLocaleString();
async function load() {
  const app = document.getElementById('app');
  try {
    const response = await fetch('/api/nodes', {credentials:'same-origin'});
    if (response.status === 401) { app.textContent = 'Log in to the manager first.'; return; }
    const nodes = await response.json();
    const rows = nodes.map(n => '<tr><td>'+escapeHTML(n.id)+'</td><td class="'+(n.running?'ok':'bad')+'">'+(n.running?'yes':'no')+'</td><td>'+fmt(n.ups)+'</td><td>'+fmt(n.speed)+'</td><td>'+fmt(n.players && n.players.length)+'</td><td>'+fmt(n.tick)+'</td><td>'+escapeHTML(n.dial_address||n.address||'—')+'</td></tr>').join('');
    app.innerHTML = '<table><thead><tr><th>Server</th><th>Running</th><th>UPS</th><th>Speed</th><th>Players</th><th>Tick</th><th>Address</th></tr></thead><tbody>'+rows+'</tbody></table>';
  } catch (e) { app.textContent = String(e); }
}
function escapeHTML(s){return String(s).replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]))}
load(); setInterval(load, 5000);
</script>
</body></html>`
