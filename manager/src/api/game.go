package api

import "net/http"

// GamePage is the Game category: the fleet's live platform and planet views.
func GamePage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html;charset=UTF-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(fleetPage("Game", "game", gameContent)))
}

func PlanetsPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html;charset=UTF-8")
	w.Header().Set("Cache-Control", "no-cache")
	_, _ = w.Write([]byte(fleetPage("Planets", "planets", planetsContent)))
}

const gameContent = `<div class="grid grid-cols-1 xl:grid-cols-2 gap-4">
  <div class="accentuated rounded-sm bg-gray-dark shadow-xl pb-4">
    <div class="px-4 py-2 text-xl text-dirty-white font-bold">Platforms</div>
    <div class="text-white rounded-sm bg-gray-medium shadow-inner mx-4 px-6 pt-4 pb-6">
      <p class="mb-4 text-sm text-gray-light">Live inventory, requests, location, copy checks and a forced rebuild.</p>
      <a href="/platforms" class="bg-gray-light hover:glow-orange hover:bg-orange py-2 px-4 inline-block accentuated text-black font-bold">Open platforms</a>
    </div>
  </div>
  <div class="accentuated rounded-sm bg-gray-dark shadow-xl pb-4">
    <div class="px-4 py-2 text-xl text-dirty-white font-bold">Planets</div>
    <div class="text-white rounded-sm bg-gray-medium shadow-inner mx-4 px-6 pt-4 pb-6">
      <p class="mb-4 text-sm text-gray-light">Server state, UPS, speed, players and tick.</p>
      <a href="/planets" class="bg-gray-light hover:glow-orange hover:bg-orange py-2 px-4 inline-block accentuated text-black font-bold">Open planets</a>
    </div>
  </div>
</div>`

const planetsContent = `<div class="accentuated rounded-sm bg-gray-dark shadow-xl pb-4">
  <div class="px-4 py-2 text-xl text-dirty-white font-bold">The servers</div>
  <div class="text-white rounded-sm bg-gray-medium shadow-inner mx-4 px-6 pt-4 pb-6">
    <p class="mb-4 text-sm text-gray-light">Live state from every server. UPS lives here.</p>
    <div id="app" class="text-gray-light">Loading…</div>
  </div>
</div>
<script>
const fmt = n => n === null || n === undefined ? '—' : Number(n).toLocaleString();
async function load() {
  const app = document.getElementById('app');
  try {
    const response = await fetch('/api/nodes', {credentials:'same-origin'});
    if (response.status === 401) { app.textContent = 'Log in to the manager first.'; return; }
    const nodes = await response.json();
    const rows = nodes.map(n => '<tr><td class="pr-4 py-1">'+escapeHTML(n.id)+'</td><td class="pr-4 py-1 '+(n.running?'text-green':'text-red')+'">'+(n.running?'yes':'no')+'</td><td class="pr-4 py-1">'+fmt(n.ups)+'</td><td class="pr-4 py-1">'+fmt(n.speed)+'</td><td class="pr-4 py-1">'+fmt(n.players && n.players.length)+'</td><td class="pr-4 py-1">'+fmt(n.tick)+'</td><td class="pr-4 py-1 text-gray-light">'+escapeHTML(n.dial_address||n.address||'—')+'</td></tr>').join('');
    app.innerHTML = '<div class="overflow-x-auto"><table class="w-full text-left"><thead><tr class="text-gray-light"><th class="pr-4">Server</th><th class="pr-4">Running</th><th class="pr-4">UPS</th><th class="pr-4">Speed</th><th class="pr-4">Players</th><th class="pr-4">Tick</th><th class="pr-4">Address</th></tr></thead><tbody>'+rows+'</tbody></table></div>';
  } catch (e) { app.textContent = String(e); }
}
function escapeHTML(s){return String(s).replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]))}
load(); setInterval(load, 5000);
</script>`
