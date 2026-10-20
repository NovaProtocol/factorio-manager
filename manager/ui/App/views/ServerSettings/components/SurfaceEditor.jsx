import React, {useEffect, useState} from "react";
import Modal from "../../../components/Modal";
import Button from "../../../components/Button";

// A surface is described as a preset plus a form, not as a catalogue of combinations: the
// options are largely independent, and the form is what the mod actually applies.
const PRESETS = [
    {value: "vanilla", name: "Vanilla planet"},
    {value: "flat", name: "Flat tile"},
    {value: "blank", name: "Blank"},
    {value: "sandbox", name: "Sandbox"},
];

const TILES = [
    "lab-dark-1", "lab-white", "concrete", "hazard-concrete-left",
    "refined-concrete", "stone-path", "grass-1", "sand-1",
];

const initial = surface => ({
    id: surface?.id || "",
    preset: surface?.generation?.preset || "vanilla",
    flat: surface?.generation?.flat ?? false,
    tile: surface?.generation?.tile || "lab-dark-1",
    planet: surface?.generation?.planet || "nauvis",
    seed: surface?.generation?.seed ?? "",
    cliffs: surface?.generation?.cliffs ?? true,
    water: surface?.generation?.water || "normal",
    peaceful: surface?.generation?.peaceful ?? false,
    noEnemies: surface?.generation?.noEnemies ?? false,
    alwaysDay: surface?.generation?.alwaysDay ?? false,
    ticksPerDay: surface?.generation?.ticksPerDay ?? 25000,
    solarMultiplier: surface?.generation?.solarMultiplier ?? 1,
    windSpeed: surface?.generation?.windSpeed ?? 0,
    freezing: surface?.generation?.freezing ?? false,
});

const SurfaceEditor = ({isOpen, surface, planets, close, onSave}) => {
    const [form, setForm] = useState(initial(surface));

    useEffect(() => {
        if (isOpen) {
            setForm(initial(surface));
        }
    }, [isOpen, surface]);

    const choosePreset = value => {
        if (value === "flat") {
            setForm(current => ({
                ...current, preset: value, flat: true, cliffs: false, water: "none",
            }));
        } else if (value === "blank") {
            setForm(current => ({
                ...current, preset: value, flat: true, tile: "lab-dark-1",
                cliffs: false, water: "none", peaceful: true, noEnemies: true,
            }));
        } else if (value === "sandbox") {
            setForm(current => ({
                ...current, preset: value, flat: true, tile: "lab-white",
                cliffs: false, water: "none", peaceful: true, noEnemies: true, alwaysDay: true,
            }));
        } else {
            setForm(current => ({...current, preset: value, flat: false}));
        }
    };

    const save = () => {
        onSave({
            id: form.id,
            name: form.id,
            kind: "custom",
            primary: Boolean(surface?.primary),
            generation: {
                preset: form.preset,
                flat: form.flat,
                tile: form.flat ? form.tile : undefined,
                planet: form.flat ? undefined : form.planet,
                seed: form.seed === "" ? undefined : Number(form.seed),
                cliffs: form.cliffs,
                water: form.water,
                peaceful: form.peaceful,
                noEnemies: form.noEnemies,
                alwaysDay: form.alwaysDay,
                ticksPerDay: Number(form.ticksPerDay),
                solarMultiplier: Number(form.solarMultiplier),
                windSpeed: Number(form.windSpeed),
                freezing: form.freezing,
                // Lightning belongs to a planet prototype; a surface created at runtime
                // cannot have it. Kept false rather than offered and silently ignored.
                lightning: false,
            },
        });
    };

    return (
        <Modal
            title={surface ? `Edit ${surface.id}` : "Add surface"}
            isOpen={isOpen}
            content={
                <>
                    <label className="block mb-1 text-sm">Surface name</label>
                    <input
                        className="shadow appearance-none border w-full py-1 px-2 mb-3 text-black"
                        value={form.id}
                        onChange={event => setForm({...form, id: event.target.value})}/>

                    <label className="block mb-1 text-sm">Preset</label>
                    <select
                        className="shadow appearance-none border w-full py-1 px-2 mb-3 text-black"
                        value={form.preset}
                        onChange={event => choosePreset(event.target.value)}>
                        {PRESETS.map(preset => (
                            <option key={preset.value} value={preset.value}>{preset.name}</option>
                        ))}
                    </select>

                    <label className="flex items-center mb-2 text-sm">
                        <input
                            type="checkbox"
                            className="mr-2"
                            checked={form.flat}
                            onChange={event => setForm({...form, flat: event.target.checked})}/>
                        Flat surface
                    </label>

                    {form.flat ? (
                        <>
                            <label className="block mb-1 text-sm">Tile</label>
                            <select
                                className="shadow appearance-none border w-full py-1 px-2 mb-3 text-black"
                                value={form.tile}
                                onChange={event => setForm({...form, tile: event.target.value})}>
                                {TILES.map(tile => <option key={tile} value={tile}>{tile}</option>)}
                            </select>
                        </>
                    ) : (
                        <>
                            <label className="block mb-1 text-sm">Generate like</label>
                            <select
                                className="shadow appearance-none border w-full py-1 px-2 mb-3 text-black"
                                value={form.planet}
                                onChange={event => setForm({...form, planet: event.target.value})}>
                                {(planets.length ? planets : ["nauvis"]).map(planet => (
                                    <option key={planet} value={planet}>{planet}</option>
                                ))}
                            </select>
                        </>
                    )}

                    <label className="block mb-1 text-sm">Seed (blank = random)</label>
                    <input
                        className="shadow appearance-none border w-full py-1 px-2 mb-3 text-black"
                        type="number"
                        value={form.seed}
                        onChange={event => setForm({...form, seed: event.target.value})}/>

                    <label className="flex items-center mb-2 text-sm">
                        <input type="checkbox" className="mr-2" checked={form.cliffs}
                               onChange={event => setForm({...form, cliffs: event.target.checked})}/>
                        Generate cliffs
                    </label>

                    <label className="block mb-1 text-sm">Water</label>
                    <select
                        className="shadow appearance-none border w-full py-1 px-2 mb-3 text-black"
                        value={form.water}
                        onChange={event => setForm({...form, water: event.target.value})}>
                        <option value="normal">Normal</option>
                        <option value="none">No water</option>
                        <option value="high">More water</option>
                    </select>

                    <label className="flex items-center mb-2 text-sm">
                        <input type="checkbox" className="mr-2" checked={form.peaceful}
                               onChange={event => setForm({...form, peaceful: event.target.checked})}/>
                        Peaceful mode
                    </label>
                    <label className="flex items-center mb-2 text-sm">
                        <input type="checkbox" className="mr-2" checked={form.noEnemies}
                               onChange={event => setForm({...form, noEnemies: event.target.checked})}/>
                        No enemies
                    </label>
                    <label className="flex items-center mb-2 text-sm">
                        <input type="checkbox" className="mr-2" checked={form.alwaysDay}
                               onChange={event => setForm({...form, alwaysDay: event.target.checked})}/>
                        Always day
                    </label>
                    <label className="flex items-center mb-2 text-sm">
                        <input type="checkbox" className="mr-2" checked={form.freezing}
                               onChange={event => setForm({...form, freezing: event.target.checked})}/>
                        Freezing (cold property; the full heating mechanic needs a planet prototype)
                    </label>
                    <label className="flex items-center mb-3 text-sm text-gray-light">
                        <input type="checkbox" className="mr-2" disabled={true} checked={false}/>
                        Lightning (unavailable on surfaces created at runtime)
                    </label>

                    <div className="flex flex-wrap">
                        <label className="block mb-1 mr-4 text-sm">
                            Ticks per day
                            <input
                                className="shadow appearance-none border w-32 py-1 px-2 text-black"
                                type="number"
                                value={form.ticksPerDay}
                                onChange={event => setForm({...form, ticksPerDay: event.target.value})}/>
                        </label>
                        <label className="block mb-1 mr-4 text-sm">
                            Solar multiplier
                            <input
                                className="shadow appearance-none border w-32 py-1 px-2 text-black"
                                type="number"
                                step="0.1"
                                value={form.solarMultiplier}
                                onChange={event => setForm({...form, solarMultiplier: event.target.value})}/>
                        </label>
                        <label className="block mb-1 text-sm">
                            Wind speed
                            <input
                                className="shadow appearance-none border w-32 py-1 px-2 text-black"
                                type="number"
                                step="0.1"
                                value={form.windSpeed}
                                onChange={event => setForm({...form, windSpeed: event.target.value})}/>
                        </label>
                    </div>
                </>
            }
            actions={
                <>
                    <Button size="sm" className="mr-2" onClick={close}>Cancel</Button>
                    <Button size="sm" type="success" onClick={save}>Save surface</Button>
                </>
            }
        />
    );
};

export default SurfaceEditor;
