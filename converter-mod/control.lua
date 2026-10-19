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
local VERSION = "0.1.1"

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

local function finish(job, why)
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
        if not kept(job.keep, name) then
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
            keep = kept(keep, name),
            platform = surface.platform ~= nil,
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

    return {surfaces = out, missing_planets = table.concat(missing, ",")}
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
