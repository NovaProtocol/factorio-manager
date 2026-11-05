-- server-connector-converter: the fleet's conversion engine.
--
-- Private to the manager. It is installed only for a conversion and removed again
-- afterwards; the public `server-connector-mod` does no conversion work at all.
--
-- It is deliberately noisy: nobody is playing while it runs, and the log is how the manager
-- follows the job. It never uses a script command -- no /c, no /sc -- so a converted save is
-- not marked as cheated and achievements survive.
--
-- A surface is taken away in one of two ways, chosen from the surface itself:
--
--   * a surface this build can delete -- a planet the conversion created, or a mod's own
--     surface -- is deleted, and a planet is created again straight after. Instant.
--   * a surface that cannot be deleted -- the native one, nauvis -- has its entities
--     destroyed a batch per tick and then every chunk deleted. Slow, and bounded so the
--     server keeps running and the job can be watched.
--
-- The whole thing is one job in storage, advanced by a permanent on_tick handler, resumed
-- across a restart, and readable while it runs. The job counts the entities it has to
-- destroy up front, so its progress is a real percentage rather than a guess.

local MOD = "server-connector-converter"
local VERSION = "0.1.2"

local ENTITIES_PER_TICK = 400
local CHUNKS_PER_TICK = 512
local REPORT_EVERY = 120          -- ticks between progress lines (2 s at 60 UPS)

--------------------------------------------------------------------------------
-- logging
--------------------------------------------------------------------------------

-- Everything the manager reads is a line in the game log with this prefix.
local function say(fmt, ...)
    log(string.format("[%s] " .. fmt, MOD, ...))
end

--------------------------------------------------------------------------------
-- the job
--------------------------------------------------------------------------------

local function percent(job)
    if job.total <= 0 then
        return 100
    end
    return (job.entities / job.total) * 100
end

local function report_progress(job)
    say("%s: %d/%d entities (%0.1f%%), %d left, %d chunks",
        job.surface or "-", job.entities, job.total, percent(job),
        job.total - job.entities, job.chunks)
end

local build_connectors
local force_platform_requests

local function finish(job, why)
    if not job.platforms_done then
        job.platforms_done = true
        local ok, err = pcall(build_connectors, job.keep, job)
        if not ok then
            say("connector build failed: %s", tostring(err))
        end
        local ok2, err2 = pcall(force_platform_requests)
        if not ok2 then
            say("forcing platform requests failed: %s", tostring(err2))
        end
    end
    job.done = true
    job.phase = "done"
    say("%s: %d/%d entities (%0.1f%%), %d chunks, %d ticks",
        why or "done", job.entities, job.total, percent(job), job.chunks,
        game.tick - job.started)
end

local function kept(keep, name)
    for _, entry in ipairs(keep or {}) do
        if entry == name then
            return true
        end
    end
    return false
end

--------------------------------------------------------------------------------
-- connector platforms
--------------------------------------------------------------------------------

-- The converted save starts with the connector already in it, so the first boot has a
-- platform and its two request groups instead of relying on the next manager push. The
-- names are the same strings the public mod looks for: "Space Platforms" on a planet, and
-- "[planet=<id>] <Planet> Hub" in space.
local function capitalize(name)
    return name:sub(1, 1):upper() .. name:sub(2)
end

local function space_icon()
    return "[space-location=solar-system-edge]"
end

local function connector_name(planet)
    return string.format("~[planet=%s] %s Hub", planet, capitalize(planet))
end

local function groups_for(planet)
    return string.format("%s Space to [planet=%s] %s", space_icon(), planet, capitalize(planet)),
        string.format("[planet=%s] %s to %s Space", planet, capitalize(planet), space_icon())
end

local function force()
    return game.forces.player or game.forces[1]
end

-- Which logistic point holds a hub's requests. The member index names are not the same on
-- every build, so the named guess is tried first and the rest of the table after it.
local function hub_point(hub)
    if not hub or not hub.valid then
        return nil
    end
    for _, name in ipairs({"space_platform_hub_main", "hub_main", "logistic_container"}) do
        local value = defines.logistic_member_index and defines.logistic_member_index[name]
        if value ~= nil then
            local ok, point = pcall(function() return hub.get_logistic_point(value) end)
            if ok and point then
                return point
            end
        end
    end
    for _, value in pairs(defines.logistic_member_index or {}) do
        local ok, point = pcall(function() return hub.get_logistic_point(value) end)
        if ok and point then
            return point
        end
    end
    return nil
end

local function ensure_group(point, name)
    if not point then
        return nil
    end
    for _, section in pairs(point.sections or {}) do
        if section.is_manual and section.group == name then
            return section
        end
    end
    local ok, created = pcall(function() return point.add_section(name) end)
    if not ok or not created then
        ok, created = pcall(function() return point.add_section() end)
    end
    if ok and created then
        pcall(function() created.group = name end)
        say("created the request group %s", name)
    end
    return created
end

local is_base_bay

local function protect(platform)
    local function one(entity)
        if entity and entity.valid then
            pcall(function()
                entity.destructible = false
                entity.minable_flag = true
                entity.operable = true
            end)
        end
    end
    one(platform.hub)
    local surface = platform.surface
    if surface then
        local ok, bays = pcall(function()
            return surface.find_entities_filtered{name = "cargo-bay"}
        end)
        for _, bay in ipairs((ok and bays) or {}) do
            one(bay)
            if is_base_bay(platform.hub, bay) then
                pcall(function() bay.minable_flag = false end)
            end
        end
    end
end

-- The free base grid every connector hub carries: 18 x 18 cargo bays (a bay is 4 tiles, so
-- 72 x 72 tiles) with the hub's own 2 x 2 in the middle, which leaves 320. The math is the
-- mod's, copied verbatim, so a converted connector and one the mod builds are identical.
local GRID = 18
local FALLBACK_HUB = 8
local FALLBACK_BAY = 4
local base_cache = nil

local function offset_key(dx, dy)
    return string.format("%.1f,%.1f", dx, dy)
end

local function base_offsets()
    if base_cache then
        return base_cache
    end
    local hub_size, bay_size = FALLBACK_HUB, FALLBACK_BAY
    local ok, h, b = pcall(function()
        return prototypes.entity["space-platform-hub"].tile_width,
            prototypes.entity["cargo-bay"].tile_width
    end)
    if ok and type(h) == "number" and type(b) == "number" and b > 0 and h >= b and h % b == 0 then
        hub_size, bay_size = h, b
    end
    local half = hub_size / 2
    local list, lookup = {}, {}
    for i = 0, GRID - 1 do
        local dx = (i - (GRID - 1) / 2) * bay_size
        for j = 0, GRID - 1 do
            local dy = (j - (GRID - 1) / 2) * bay_size
            if not (math.abs(dx) < half and math.abs(dy) < half) then
                list[#list + 1] = {x = dx, y = dy}
                lookup[offset_key(dx, dy)] = true
            end
        end
    end
    base_cache = {list = list, lookup = lookup, hub = hub_size, bay = bay_size, span = GRID * bay_size}
    return base_cache
end

local function is_base_offset(dx, dy)
    return base_offsets().lookup[offset_key(dx, dy)] == true
end

is_base_bay = function(hub, bay)
    if not hub or not hub.valid or not bay or not bay.valid then
        return false
    end
    return is_base_offset(bay.position.x - hub.position.x, bay.position.y - hub.position.y)
end

local function place_base_grid(platform)
    local result = {ok = false, created = 0, missing = 0, tiles = 0}
    if not platform or not platform.valid then
        result.error = "invalid platform"
        return result
    end
    local hub, surface = platform.hub, platform.surface
    if not hub or not hub.valid or not surface then
        result.error = "no hub"
        return result
    end

    local grid = base_offsets()
    local origin = hub.position
    local half = grid.span / 2

    pcall(function() surface.request_to_generate_chunks(origin, math.ceil(half / 32) + 1) end)
    pcall(function() surface.force_generate_chunk_requests() end)

    local foundation = nil
    local ok_tile, tile = pcall(function() return surface.get_tile(origin.x, origin.y) end)
    if ok_tile and tile and tile.valid then
        foundation = tile.name
    end
    if not foundation or foundation == "empty-space" then
        foundation = "space-platform-foundation"
    end
    if not (prototypes.tile and prototypes.tile[foundation]) then
        result.error = "no foundation tile " .. tostring(foundation)
        return result
    end

    local x0 = math.floor(origin.x - half)
    local y0 = math.floor(origin.y - half)
    local tiles = {}
    for x = x0, x0 + grid.span - 1 do
        for y = y0, y0 + grid.span - 1 do
            local current = surface.get_tile(x, y)
            if current.name ~= foundation then
                tiles[#tiles + 1] = {name = foundation, position = {x = x, y = y}}
            end
        end
    end
    if #tiles > 0 then
        local ok, err = pcall(function() surface.set_tiles(tiles, true) end)
        if not ok then
            result.error = "set_tiles failed: " .. tostring(err)
            return result
        end
        result.tiles = #tiles
    end

    local existing, bays = {}, {}
    local ok_bays, found = pcall(function()
        return surface.find_entities_filtered{name = "cargo-bay"}
    end)
    if ok_bays and found then
        bays = found
    end
    for _, bay in ipairs(bays) do
        existing[offset_key(bay.position.x - origin.x, bay.position.y - origin.y)] = bay
    end
    local force_name = force().name
    for _, offset in ipairs(grid.list) do
        local bay = existing[offset_key(offset.x, offset.y)]
        if not bay then
            local ok, made = pcall(function()
                return surface.create_entity{
                    name = "cargo-bay",
                    position = {x = origin.x + offset.x, y = origin.y + offset.y},
                    force = force_name,
                }
            end)
            if ok and made then
                bay = made
                result.created = result.created + 1
            else
                result.missing = result.missing + 1
            end
        end
        if bay and bay.valid then
            pcall(function()
                bay.destructible = false
                bay.minable_flag = false
            end)
        end
    end
    result.ok = result.missing == 0
    return result
end

-- The filters a logistic point asks for, as {item, quality, count}. Every manual section is
-- a request group; the converter does not care what a group is called, only what it wants.
local function requested(point)
    local out = {}
    for _, section in pairs(point and point.sections or {}) do
        if section.is_manual then
            for _, filter in pairs(section.filters or {}) do
                local value = filter.value
                local count = tonumber(filter.min) or 0
                if value and value.name and count > 0 then
                    out[#out + 1] = {
                        item = value.name,
                        quality = (value.quality and value.quality.name) or "normal",
                        count = math.floor(count),
                    }
                end
            end
        end
    end
    return out
end

local function describe(list)
    if #list == 0 then
        return "nothing"
    end
    local parts = {}
    for _, entry in ipairs(list) do
        parts[#parts + 1] = string.format("%s/%s x%d", entry.item, entry.quality, entry.count)
    end
    return table.concat(parts, ", ")
end

-- Per planet, keyed by item/quality, keeping the largest count any source asks for.
local function merge_request(bucket, list)
    for _, entry in ipairs(list) do
        local key = entry.item .. "|" .. entry.quality
        local seen = bucket[key]
        if not seen or entry.count > seen.count then
            bucket[key] = {item = entry.item, quality = entry.quality, count = entry.count}
        end
    end
end

local function bucket_list(bucket)
    local out = {}
    for _, entry in pairs(bucket or {}) do
        out[#out + 1] = entry
    end
    table.sort(out, function(a, b)
        if a.item ~= b.item then return a.item < b.item end
        return a.quality < b.quality
    end)
    return out
end

-- Filters for a connector group. The source fields match what the public mod enforces:
-- Incoming is platform-sourced, Outgoing is planet-sourced from this planet.
-- request_from is "planet" | "platforms" | "all" and defaults to "planet"; import_from names
-- the space location the planet-side filter imports from. The planet filter is therefore
-- "planet" plus import_from, exactly as the game writes it.
local function request_filters(list, source, planet)
    local out = {}
    for _, entry in ipairs(list) do
        local from_planet = source == "planet"
        out[#out + 1] = {
            value = {type = "item", name = entry.item, quality = entry.quality},
            min = entry.count,
            max = nil,
            request_from = from_planet and "planet" or "platforms",
            import_from = from_planet and planet or nil,
        }
    end
    return out
end

-- Every real platform asks the other platforms, never the planets.
--
-- request_from takes "all" or "platforms" and nothing else: any other string is accepted by
-- the assignment and then reads back nil, so each write is read back and counted rather
-- than assumed. There is no "provide to other platforms" switch in the API -- import_from
-- only names a space location -- so this is the whole of it.
local function platform_requester(hub)
    for _, name in ipairs({"space_platform_hub_requester", "hub_requester", "space_platform_hub_main"}) do
        local value = defines.logistic_member_index and defines.logistic_member_index[name]
        if value ~= nil then
            local ok, point = pcall(function() return hub.get_logistic_point(value) end)
            if ok and point then
                return point
            end
        end
    end
    return hub_point(hub)
end

local function is_connector_platform(name)
    name = tostring(name)
    return name == "Space Platforms" or string.match(name, "^~?%[planet=[^%]]+%] .+ Hub$") ~= nil
end

force_platform_requests = function()
    local platforms, filters, forced, missed, no_hub = 0, 0, 0, 0, 0
    local providing, not_providing = 0, 0
    for _, platform in pairs(force().platforms or {}) do
        if platform.valid then
            local any_hub = platform.hub
            if any_hub and any_hub.valid then
                local okp, errp = pcall(function() any_hub.providing_to_other_platforms = true end)
                if okp and any_hub.providing_to_other_platforms == true then
                    providing = providing + 1
                else
                    not_providing = not_providing + 1
                    say("could not switch on providing for %s: %s", platform.name, tostring(errp))
                end
            end
        end
        if platform.valid and not is_connector_platform(platform.name) then
            platforms = platforms + 1
            local hub = platform.hub
            local point = (hub and hub.valid) and platform_requester(hub) or nil
            if not point then
                no_hub = no_hub + 1
            else
                for _, section in pairs(point.sections or {}) do
                    local rebuilt, any = {}, false
                    for _, filter in pairs(section.filters or {}) do
                        if filter.value and filter.value.name then
                            -- The filter itself is untouched: only the source moves.
                            filter.request_from = "platforms"
                            rebuilt[#rebuilt + 1] = filter
                            any = true
                        end
                    end
                    if any then
                        local ok, err = pcall(function() section.filters = rebuilt end)
                        if not ok then
                            say("could not force %s on %s: %s",
                                tostring(section.group), platform.name, tostring(err))
                        end
                        for _, filter in pairs(section.filters or {}) do
                            filters = filters + 1
                            if filter.request_from == "platforms" then
                                forced = forced + 1
                            else
                                missed = missed + 1
                            end
                        end
                    end
                end
            end
        end
    end
    -- Every filter on every platform, by source, connectors included: this is the read-back
    -- the manager prints, so "did the planet filter survive" has an answer in the log.
    local by_source = {platforms = 0, planet = 0, all = 0, other = 0}
    for _, platform in pairs(force().platforms or {}) do
        local hub = platform.hub
        local point = (hub and hub.valid) and platform_requester(hub) or nil
        if point then
            for _, section in pairs(point.sections or {}) do
                for _, filter in pairs(section.filters or {}) do
                    local source = filter.request_from
                    if source == nil then
                        by_source.planet = by_source.planet + 1
                    elseif by_source[source] ~= nil then
                        by_source[source] = by_source[source] + 1
                    else
                        by_source.other = by_source.other + 1
                    end
                end
            end
        end
    end
    storage.request_check = {
        platforms = platforms, filters = filters, forced = forced,
        missed = missed, no_hub = no_hub,
        providing = providing, not_providing = not_providing,
        from_planet = by_source.planet, from_all = by_source.all,
        from_platforms = by_source.platforms, from_other = by_source.other,
    }
    say("platform requests: platforms=%d filters=%d forced=%d not_platforms=%d no_hub=%d providing=%d not_providing=%d sources planet=%d all=%d platforms=%d other=%d",
        platforms, filters, forced, missed, no_hub, providing, not_providing,
        by_source.planet, by_source.all, by_source.platforms, by_source.other)
    if missed > 0 then
        say("WARNING: %d platform request(s) still do not ask for platforms", missed)
    end
end

local function write_requests(point, name, filters, planet)
    local section = ensure_group(point, name)
    if not section then
        return
    end
    local ok, err = pcall(function() section.filters = filters end)
    if ok then
        say("wrote %d request(s) into %s", #filters, name)
    else
        say("could not write %s: %s", name, tostring(err))
    end
end

-- Read every platform hub and every landing pad before the strip, so the converted hubs
-- can request what the fleet actually needs. Nothing here mutates the world.
local function scan_requests(job)
    local per_planet = {}

    local function bucket(planet)
        per_planet[planet] = per_planet[planet] or {incoming = {}, outgoing = {}}
        return per_planet[planet]
    end

    for _, platform in pairs(force().platforms or {}) do
        local list = requested(hub_point(platform.hub))
        local planet = platform.space_location and platform.space_location.name
        say("platform %s (at %s) requests: %s", tostring(platform.name), tostring(planet), describe(list))
        if planet then
            merge_request(bucket(planet).incoming, list)
        end
    end

    for name, surface in pairs(game.surfaces) do
        if game.planets and game.planets[name] then
            local ok, pads = pcall(function()
                return surface.find_entities_filtered{name = "cargo-landing-pad"}
            end)
            for index, pad in ipairs((ok and pads) or {}) do
                local list = requested(hub_point(pad))
                say("landing pad %d on %s requests: %s", index, name, describe(list))
                merge_request(bucket(name).outgoing, list)
            end
        end
    end

    job.requests = {}
    local planets = {}
    for planet in pairs(per_planet) do
        planets[#planets + 1] = planet
    end
    table.sort(planets)
    for _, planet in ipairs(planets) do
        job.requests[planet] = {
            incoming = bucket_list(per_planet[planet].incoming),
            outgoing = bucket_list(per_planet[planet].outgoing),
        }
        say("planet %s needs from space: %s", planet, describe(job.requests[planet].incoming))
        say("planet %s needs from planets: %s", planet, describe(job.requests[planet].outgoing))
    end
end

local function create_connector(name, planet)
    local f = force()
    for _, platform in pairs(f.platforms or {}) do
        if platform.valid and platform.name == name then
            return platform
        end
    end

    local ok, platform = pcall(function()
        return f.create_space_platform{
            planet = planet,
            name = name,
            starter_pack = "space-platform-starter-pack",
        }
    end)
    if not ok or not platform then
        say("could not create connector %s at %s: %s", name, planet, tostring(platform))
        return nil
    end

    local applied, hub = pcall(function() return platform.apply_starter_pack(true) end)
    if not applied or not hub then
        say("connector %s has no hub; removing it", name)
        pcall(function() platform.destroy(1) end)
        return nil
    end

    pcall(function() platform.destroy_asteroid_chunks{} end)
    -- Set here, at creation, and not only in the sweep at the end: a connector built late or
    -- with an unreadable hub must still come out sharing its stock with the platforms.
    pcall(function() hub.providing_to_other_platforms = true end)
    local grid = place_base_grid(platform)
    say("base grid on %s: ok=%s created=%d missing=%d tiles=%d %s", name,
        tostring(grid.ok), grid.created, grid.missing, grid.tiles, grid.error or "")
    protect(platform)
    say("created connector %s at %s", name, planet)
    return platform
end

build_connectors = function(keep, job)
    local keep_platforms = false
    local planets_in_keep = {}
    for _, entry in ipairs(keep or {}) do
        if entry == "__platforms__" then
            keep_platforms = true
        elseif game.planets and game.planets[entry] then
            planets_in_keep[#planets_in_keep + 1] = entry
        end
    end

    -- The base save keeps the planets and the platforms; it is an intermediate and must not
    -- gain a connector of its own.
    if keep_platforms and #planets_in_keep > 0 then
        return
    end

    -- The space save (older managers send an empty list) gets one connector per planet and
    -- keeps the real platforms it already holds.
    if #planets_in_keep == 0 then
        local names = {}
        for planet in pairs(game.planets or {}) do
            names[#names + 1] = planet
        end
        table.sort(names)
        for _, planet in ipairs(names) do
            local platform = create_connector(connector_name(planet), planet)
            if platform then
                local point = hub_point(platform.hub)
                local incoming, outgoing = groups_for(planet)
                local needs = (job and job.requests and job.requests[planet]) or {}
                write_requests(point, incoming, request_filters(needs.incoming or {}, "platforms", planet), planet)
                write_requests(point, outgoing, request_filters(needs.outgoing or {}, "planet", planet), planet)
            end
        end
        return
    end

    local planet = planets_in_keep[1]
    local platform = create_connector("Space Platforms", planet)
    if platform then
        local point = hub_point(platform.hub)
        local needs = (job and job.requests and job.requests[planet]) or {}
        write_requests(point, "Incoming (Space to Planet)",
            request_filters(needs.incoming or {}, "platforms", planet), planet)
        write_requests(point, "Outgoing (Planet to Space)",
            request_filters(needs.outgoing or {}, "planet", planet), planet)
    end
end

-- What this job has to do, decided once from the surfaces that exist right now.
--
-- Every surface that is not the one this server exists to hold goes -- planets, mod surfaces
-- and platforms alike. A converted save is a plain save: the nauvis server's save is nauvis
-- and nothing else, with no space platforms in it. The fleet's fake platform hub is built
-- again dynamically by the public mod, so nothing is lost by taking the real ones out here.
local function plan(keep)
    local job = {
        keep = keep or {},
        reset_planets = {},   -- deletable, has a planet: delete, then create again
        delete_only = {},     -- deletable, no planet (a mod's surface): delete, done
        strip = {},           -- not deletable: destroy the entities, then every chunk
        total = 0,
        entities = 0,
        chunks = 0,
        index = 0,
        step = "entities",
        phase = "delete",
        surface = nil,
        started = game.tick,
    }

    for name, surface in pairs(game.surfaces) do
        -- "__platforms__" means "keep the real space platforms": the base save and the
        -- space save. A planet save does not carry it, so only the connector survives there.
        local keep_platforms = false
        for _, entry in ipairs(job.keep) do
            if entry == "__platforms__" then
                keep_platforms = true
            end
        end
        if not kept(job.keep, name) and not (keep_platforms and surface.platform) then
            if surface.deletable then
                local planet = game.planets and game.planets[name]
                if planet then
                    job.reset_planets[#job.reset_planets + 1] = name
                else
                    job.delete_only[#job.delete_only + 1] = name
                end
            else
                job.strip[#job.strip + 1] = name
            end
        end
    end

    table.sort(job.reset_planets)
    table.sort(job.delete_only)
    table.sort(job.strip)

    say("plan: %d to reset, %d to delete, %d to strip",
        #job.reset_planets, #job.delete_only, #job.strip)
    if #job.reset_planets > 0 then
        say("  reset : %s", table.concat(job.reset_planets, ", "))
    end
    if #job.delete_only > 0 then
        say("  delete: %s", table.concat(job.delete_only, ", "))
    end
    if #job.strip > 0 then
        say("  strip : %s", table.concat(job.strip, ", "))
    end

    -- The denominator for the percentage. Only the surfaces that are stripped are counted:
    -- a reset takes everything with it in one call, so it has no entities to progress
    -- through. count_entities_filtered does not build wrappers, which is why it is this
    -- call and not a find.
    for _, name in ipairs(job.strip) do
        local surface = game.surfaces[name]
        local ok, count = pcall(function() return surface.count_entities_filtered{} end)
        if ok and type(count) == "number" then
            job.total = job.total + count
            say("  count : %s = %d entities", name, count)
        else
            say("  count : %s failed: %s", name, tostring(count))
        end
    end
    say("%d entities to destroy across %d surface(s)", job.total, #job.strip)

    return job
end

-- Every planet has a surface before anything else happens.
--
-- Each server in the fleet holds all of them -- empty, but present -- so a player can be
-- moved onto any of them at any time. A planet whose surface is missing is a planet nobody
-- can be sent to, so it is made here. The manager does this as part of its own conversion
-- rather than leaving it to a mod of its own: it already owns the instance doing the work.
local function pregenerate()
    local made = {}
    for name, planet in pairs(game.planets or {}) do
        if not game.surfaces[name] then
            local ok = pcall(function() return planet.create_surface() end)
            if ok then
                made[#made + 1] = name
            end
        end
    end
    if #made > 0 then
        say("pre-generated: %s", table.concat(made, ", "))
    end
end

local function start(keep)
    if storage.job and not storage.job.done then
        return {ok = false, error = "a conversion is already running", status = "busy"}
    end

    -- The simulation runs at 1x. A save carries whatever speed it was last left at, and a
    -- strip that runs at anything else is a strip measured against the wrong clock; the
    -- manager sets it again before it measures, for the same reason.
    game.speed = 1

    pregenerate()

    local job = plan(keep)
    scan_requests(job)
    storage.job = job
    say("started (v%s)", VERSION)
    return {
        started = true,
        total = job.total,
        reset = #job.reset_planets,
        delete = #job.delete_only,
        strip = #job.strip,
    }
end

-- One step per tick. Every phase returns, so nothing ever runs long enough to block the
-- game: a reset is two ticks for any number of planets, and a strip is a batch a tick.
local function advance()
    local job = storage.job
    if not job or job.done then
        return
    end

    if job.phase == "delete" then
        -- delete_surface takes effect at the end of this tick, so the re-create waits for
        -- the next one rather than fighting the deletion.
        for _, name in ipairs(job.reset_planets) do
            local ok, err = pcall(function() game.delete_surface(name) end)
            if ok then say("deleted %s (will be re-created)", name)
            else say("could not delete %s: %s", name, tostring(err)) end
        end
        for _, name in ipairs(job.delete_only) do
            local ok, err = pcall(function() game.delete_surface(name) end)
            if ok then say("deleted %s", name)
            else say("could not delete %s: %s", name, tostring(err)) end
        end
        job.phase = "recreate"
        return
    end

    if job.phase == "recreate" then
        for _, name in ipairs(job.reset_planets) do
            local planet = game.planets and game.planets[name]
            if planet then
                local ok, surface = pcall(function() return planet.create_surface() end)
                if ok and surface then say("re-created %s", name)
                else say("could not re-create %s: %s", name, tostring(surface)) end
            else
                say("no planet to re-create %s", name)
            end
        end
        job.phase = "strip"
        job.index = 0
        job.step = "entities"
        return
    end

    -- Everything that could be deleted is gone; what is left is the slow part.
    if job.index >= #job.strip then
        finish(job)
        return
    end

    local name = job.strip[job.index + 1]
    local surface = game.surfaces[name]
    if not surface then
        say("the strip cannot find %s", name)
        job.index = job.index + 1
        job.step = "entities"
        return
    end
    job.surface = name

    if job.step == "entities" then
        local ok, batch = pcall(function()
            return surface.find_entities_filtered{limit = ENTITIES_PER_TICK}
        end)
        if not ok then
            say("could not look at %s: %s", name, tostring(batch))
            job.step = "chunks"
            return
        end

        local destroyed = 0
        for _, entity in pairs(batch or {}) do
            -- destroy() returns false for the few entities that cannot be destroyed (a rail
            -- under a train, per the API), so only real destructions are counted. Counting
            -- attempts would report work that did not happen and ask for the same entity
            -- again next tick, for ever.
            if entity.valid and entity.type ~= "character" then
                local ok2, gone = pcall(function() return entity.destroy() end)
                if ok2 and gone then
                    destroyed = destroyed + 1
                end
            end
        end
        job.entities = job.entities + destroyed

        if destroyed == 0 then
            say("%s has no more entities it can take after %d", name, job.entities)
            job.step = "chunks"
        elseif game.tick % REPORT_EVERY == 0 then
            report_progress(job)
        end
        return
    end

    -- Chunks: get_chunks is a LuaChunkIterator (iterated, never indexed as a table) whose
    -- values carry their coordinates as x/y. It cannot be held across ticks -- coroutines
    -- are not available here -- so it is started afresh each tick and the chunks already
    -- deleted simply stop appearing.
    local deleted = 0
    if type(surface.get_chunks) == "function" then
        local ok, iter = pcall(function() return surface.get_chunks() end)
        if ok and iter ~= nil then
            local walked = pcall(function()
                for chunk in iter do
                    if deleted >= CHUNKS_PER_TICK then
                        break
                    end
                    if pcall(function()
                        return surface.delete_chunk({x = chunk.x, y = chunk.y})
                    end) then
                        deleted = deleted + 1
                    end
                end
            end)
            if not walked then
                say("could not walk %s's chunks", name)
            end
        else
            say("could not ask %s for its chunks: %s", name, tostring(iter))
        end
    end

    if deleted == 0 then
        say("%s has no more chunks after %d chunks", name, job.chunks)
        job.index = job.index + 1
        job.step = "entities"
        job.surface = nil
        if job.index >= #job.strip then
            finish(job)
        end
        return
    end

    job.chunks = job.chunks + deleted
    if game.tick % REPORT_EVERY == 0 then
        report_progress(job)
    end
end

local function status()
    local job = storage.job
    if not job then
        return {active = false, done = false, phase = "idle", percent = 100}
    end
    return {
        active = not job.done,
        done = job.done,
        phase = job.phase,
        step = job.step,
        surface = job.surface,
        entities = job.entities,
        total = job.total,
        left = job.total - job.entities,
        percent = percent(job),
        chunks = job.chunks,
        elapsed_ticks = job.started and (game.tick - job.started) or 0,
    }
end

local function surfaces()
    local names, platforms = {}, {}
    for name, surface in pairs(game.surfaces) do
        names[#names + 1] = name
        if surface.platform then
            platforms[#platforms + 1] = name
        end
    end
    table.sort(names)
    table.sort(platforms)
    return {
        surfaces = table.concat(names, ","),
        platforms = table.concat(platforms, ","),
    }
end

-- What is actually on every surface now, surface by surface. The manager runs this in the
-- soft launch, after the strip: a converted save has to carry one planet per server and the
-- fleet's platforms, and nothing else. A surface that was meant to go and is still there --
-- with entities or with chunks -- is named, with its counts, rather than assumed away.
local function audit(keep)
    local keep_platforms = false
    for _, entry in ipairs(keep or {}) do
        if entry == "__platforms__" then
            keep_platforms = true
        end
    end

    local out = {}
    for name, surface in pairs(game.surfaces) do
        local entities = -1
        local ok, count = pcall(function() return surface.count_entities_filtered{} end)
        if ok and type(count) == "number" then
            entities = count
        end

        local chunks = 0
        local okc, iter = pcall(function() return surface.get_chunks() end)
        if okc and iter ~= nil then
            pcall(function()
                for _ in iter do
                    chunks = chunks + 1
                end
            end)
        end

        out[#out + 1] = {
            name = name,
            entities = entities,
            chunks = chunks,
            keep = kept(keep, name) or (keep_platforms and surface.platform ~= nil),
            platform = surface.platform ~= nil,
            -- The connector is the one platform that is meant to survive, and its name is
            -- the contract the public mod looks for.
            connector = (function()
                local platform = surface.platform
                if not platform then
                    return false
                end
                local platform_name = platform.name or ""
                return platform_name == "Space Platforms"
                    or string.match(platform_name, "^%[planet=[^%]]+%] .+ Hub$") ~= nil
            end)(),
        }
    end

    table.sort(out, function(a, b) return a.name < b.name end)

    -- Every planet has a surface, here or not. A planet whose surface has gone is a planet
    -- nobody can be sent to, and the fleet relies on each server holding all of them --
    -- empty, but present -- so that a player can be moved onto any of them at any time.
    -- Reported separately from the entity counts because the answer is about existence.
    local missing = {}
    for name in pairs(game.planets or {}) do
        if not game.surfaces[name] then
            missing[#missing + 1] = name
        end
    end
    table.sort(missing)

    return {surfaces = out, missing_planets = table.concat(missing, ","), requests = storage.request_check}
end

--------------------------------------------------------------------------------
-- events and interface
--------------------------------------------------------------------------------

-- The handshake: the manager watches for this line to know the engine is up and can be
-- asked to convert. Logged at load and again from the two init events, so it appears
-- whichever way the save comes up.
say("ready to convert (v%s)", VERSION)

script.on_init(function()
    say("ready to convert (v%s)", VERSION)
end)

script.on_configuration_changed(function()
    say("ready to convert (v%s)", VERSION)
end)

-- A failed step is a log line, not a stopped server.
--
-- An error raised from a handler is non-recoverable in Factorio, and a conversion that
-- quits the game halfway through leaves the fleet with a half-cut world. The job is left
-- exactly as it was, so the next tick tries again; the log is throttled so a step that
-- fails every tick does not fill the disk.
local last_fault = 0
script.on_event(defines.events.on_tick, function()
    local ok, err = pcall(advance)
    if not ok and game.tick - last_fault >= REPORT_EVERY then
        last_fault = game.tick
        say("advance failed: %s", tostring(err))
    end
end)

local calls = {
    start = function(keep) return start(keep) end,
    status = function() return status() end,
    surfaces = function() return surfaces() end,
    audit = function(keep) return audit(keep) end,
    -- The simulation speed, set and read.
    --
    -- A world with nobody in it comes up paused, and a paused world ignores the speed it is
    -- given -- it reads back 0 however many times it is set. So the pause is cleared first,
    -- and both values are handed back, so the manager can tell "it would not take the speed"
    -- from "it was paused and never asked to run".
    speed = function(value)
        if type(value) == "number" and value >= 0 then
            game.tick_paused = false
            game.speed = value
        end
        return {speed = game.speed, paused = game.tick_paused}
    end,
}

remote.add_interface(MOD, calls)

-- One entry point, the same shape as the public mod's: {"fn": ..., "args": [...]} in and
-- JSON out. A mod's own command is not a script command, so this never marks the save.
commands.add_command(
    MOD .. "-call",
    "Private: the conversion engine. Not for players.",
    function(event)
        -- A player can type any command name. This one deletes surfaces.
        if event.player_index then
            local caller = game.get_player(event.player_index)
            if caller then
                caller.print("This command is not available to players.")
            end
            return
        end

        local out = {ok = false}

        local decoded, payload = pcall(function()
            return helpers.json_to_table(event.parameter)
        end)

        if decoded and type(payload) == "table" and type(payload.fn) == "string" and calls[payload.fn] then
            local called, result = pcall(calls[payload.fn], table.unpack(payload.args or {}))
            if called then
                out = result or {ok = true}
            else
                out = {ok = false, error = tostring(result)}
            end
        else
            out = {ok = false, error = "unknown call"}
        end

        if rcon then
            rcon.print(helpers.table_to_json(out))
        end
    end
)
