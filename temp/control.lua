local util = require("util")
local crash_site = require("crash-site")
local crash_site_location = {-5, -6}
local cutscene_location = {-5, -4}

-- This function is copied from Wube's freeplay.lua, and modified.
local function on_player_created(event)
  -- unregister. we only get called once.
  script.on_event(defines.events.on_player_created, nil)

  -- vars the freeplay.lua snippit had
  local player = game.players[event.player_index]
  local crashed_ship_items = remote.call("freeplay", "get_ship_items")
  local crashed_debris_items = remote.call("freeplay", "get_debris_items")

  -- our settings
  local disable_crashsite = settings.global["NoFreeplayCutscene-disable-crashsite"].value
  local skip_cutscene = settings.global["NoFreeplayCutscene-skip-cutscene"].value

  -- add a crash site?
  if not disable_crashsite then
    local surface = player.surface
    surface.daytime = 0.7
    crash_site.create_crash_site(surface, crash_site_location, util.copy(crashed_ship_items), util.copy(crashed_debris_items))
    util.remove_safe(player, crashed_ship_items)
    util.remove_safe(player, crashed_debris_items)
    player.get_main_inventory().sort_and_merge()
  end

  -- run a cutscene?
  if not skip_cutscene then
    if player.character then
      player.character.destructible = false
    end
    crash_site.create_cutscene(player, cutscene_location)
  end
end

local function on_init()
  if not remote.interfaces.freeplay then
    -- The mod was loaded in something not freeplay: sandbox, tutorial, etc. Do nothing.
    return
  end

  -- Values from our settings. I used runtime-global because it doesn't require a restart every time
  -- the user toggles the box. "startup" makes more sense, since there's no use for the value after
  -- map generation. But the restarts are needlessly annoying.
  local disable_crashsite = settings.global["NoFreeplayCutscene-disable-crashsite"].value
  local skip_cutscene = settings.global["NoFreeplayCutscene-skip-cutscene"].value

  -- New in 1.1, we always skip the cutscene if the crash site is disabled.
  -- This is because Wube put a "crash_site_cutscene_active" variable into freeplay.lua that
  -- we can't access or react to appropriately. If we try to play a cutscene ourselves, instead
  -- of letting Wube's code do it, it will make a mess.
  -- The rest of our mod could be rewritten around this, with less logic, but I don't care anymore.
  if disable_crashsite then
    skip_cutscene = true
  end

  if (disable_crashsite or skip_cutscene) then
    -- The freeplay interface itself provides a way to disable the crash site, which ALSO skips the
    -- cutscene. It can only do both together.
    -- So if we're making any changes at all, first we have to disable both, then add back the part
    -- we want to keep.
    remote.call("freeplay", "set_disable_crashsite", true)
    if not disable_crashsite or not skip_cutscene then
      -- The next "on_player_created" event will add back whichever part we skipped.
      -- This is the same event the freeplay scenario uses, so it has the least risk
      -- of strange interactions.
      script.on_event(defines.events.on_player_created, on_player_created)
    end
  end
end

script.on_init(on_init)

-- Internals of /regenerate-crash-site
-- Separated here for pcall.
local function regenerate_crash_site_internal(command)
  local player = game.players[command.player_index]
  if not player.admin then
    player.print{"cant-run-command-not-admin", command.name}
    return
  end
  local surface = player.surface

  -- Fail if remnants of the previous crash site still exist.
  -- Build list of all crash site entity names, to search for.
  -- The first has to be hard-coded, but the others can be obtained from the interface.
  local crash_entity_names = { "crash-site-spaceship" }
  for _,part in pairs(crash_site.default_ship_parts()) do
    if not part.variations then
      table.insert(crash_entity_names, part.name)
    else
      for i = 1, part.variations do
        table.insert(crash_entity_names, part.name.."-"..i)
      end
    end
  end
  --[[
  game.print(serpent.block(crash_entity_names))
  --]]
  local n_found = surface.count_entities_filtered{name = crash_entity_names}
  if n_found > 0 then
    error(n_found.." parts of crash site remain, and must be removed before regenerating.", 0)
  end

  crash_site.create_crash_site(surface, crash_site_location, {}, {})
end

commands.add_command('regenerate-crash-site', "Regenerate starter crash site.", function(event)
  local ok, result = pcall(regenerate_crash_site_internal, event)
  if ok then
    return result
  else
    if game.player then
      game.player.print(result)
    else
      game.print(result)
    end
  end
end)
