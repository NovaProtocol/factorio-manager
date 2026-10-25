package api

import "strings"

type fleetNavItem struct {
	name string
	href string
	text string
}

type fleetNavGroup struct {
	title string
	items []fleetNavItem
}

var fleetNav = []fleetNavGroup{
	{title: "The fleet", items: []fleetNavItem{
		{name: "research", href: "/research", text: "Research"},
	}},
	{title: "This server", items: []fleetNavItem{
		{name: "controls", href: "/controls", text: "Controls"},
		{name: "saves", href: "/saves", text: "Saves"},
		{name: "mods", href: "/mods", text: "Mods"},
		{name: "server-settings", href: "/server-settings", text: "Server Settings"},
		{name: "game-settings", href: "/game-settings", text: "Game Settings"},
		{name: "console", href: "/console", text: "Console"},
		{name: "logs", href: "/logs", text: "Logs"},
	}},
	{title: "Game", items: []fleetNavItem{
		{name: "game", href: "/game", text: "Game overview"},
		{name: "platforms", href: "/platforms", text: "Platforms"},
		{name: "planets", href: "/planets", text: "Planets"},
	}},
	{title: "Administration", items: []fleetNavItem{
		{name: "users", href: "/user-management", text: "Users"},
		{name: "credentials", href: "/credentials", text: "Credentials"},
		{name: "help", href: "/help", text: "Help"},
	}},
}

func fleetPage(title, active, content string) string {
	var b strings.Builder
	b.WriteString(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>`)
	b.WriteString(title)
	b.WriteString(`</title>
<link rel="icon" href="data:,">
<link rel="stylesheet" href="/style.css">
</head>
<body class="bg-black">
<div class="w-full md:w-88 md:fixed md:top-0 md:left-0 bg-gray-dark md:h-screen overflow-y-auto">
  <div class="py-4 px-2 accentuated">
    <div class="mx-4 flex text-center">
      <span class="text-dirty-white text-xl">Factorio Fleet</span>
    </div>
  </div>
  <div>
`)
	for _, group := range fleetNav {
		b.WriteString(`    <div class="py-4 px-2 accentuated">
      <h1 class="text-dirty-white text-lg mb-2 mx-4">`)
		b.WriteString(group.title)
		b.WriteString(`</h1>
      <div class="text-white text-center rounded-sm bg-black shadow-inner mx-4 p-1">
`)
		for i, item := range group.items {
			classes := "hover:glow-orange accentuated bg-gray-light hover:bg-orange text-black font-bold py-2 px-4 w-full block"
			if item.name == active {
				classes = "bg-orange " + classes
			}
			if i < len(group.items)-1 {
				classes += " mb-1"
			}
			b.WriteString(`        <a href="`)
			b.WriteString(item.href)
			b.WriteString(`" class="`)
			b.WriteString(classes)
			b.WriteString(`">`)
			b.WriteString(item.text)
			b.WriteString("</a>\n")
		}
		b.WriteString(`      </div>
    </div>
`)
	}
	b.WriteString(`    <div class="accentuated-t accentuated-x md:block hidden"></div>
  </div>
</div>
<div class="md:ml-88 min-h-screen">
  <div class="container mx-auto pt-16 px-6">
`)
	b.WriteString(content)
	b.WriteString(`
  </div>
</div>
</body>
</html>`)
	return b.String()
}
