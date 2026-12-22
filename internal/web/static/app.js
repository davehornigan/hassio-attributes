"use strict";

// One screen over the GraphQL endpoint.
//
// An attribute is a description — a name, a type, how Home Assistant shows it
// — and a person holds a value of it. The list below is the values: one row
// per person per attribute. Editing the description from a row changes it for
// everybody holding it, and says so.

const QUERY = "/query";

const MUTATOR = {
  bool: { name: "setBoolAttribute", arg: "value" },
  number: { name: "setNumberAttribute", arg: "value" },
  string: { name: "setStringAttribute", arg: "value" },
  time: { name: "setTimeAttribute", arg: "time" },
  date: { name: "setDateAttribute", arg: "date" },
  datetime: { name: "setDatetimeAttribute", arg: "datetime" },
};

const TYPES = ["string", "number", "bool", "time", "date", "datetime"];

// Which device classes a type can actually carry.
//
// The type decides the Home Assistant platform — a bool is a binary_sensor,
// or a switch when writable; a number is a sensor or a number; a time is a
// sensor or a time — and each platform accepts its own vocabulary. A class
// from the wrong one is not ignored: Home Assistant refuses the entity, and
// the only sign is an entity that never appears. So only the fitting classes
// are offered at all.
const BINARY_CLASSES = [
  "battery", "battery_charging", "carbon_monoxide", "cold", "connectivity",
  "door", "garage_door", "gas", "heat", "light", "lock", "moisture", "motion",
  "moving", "occupancy", "opening", "plug", "power", "presence", "problem",
  "running", "safety", "smoke", "sound", "tamper", "update", "vibration",
  "window",
  // A writable bool is a switch, and these two are its own.
  "outlet", "switch",
];

const NUMERIC_CLASSES = [
  "apparent_power", "aqi", "area", "atmospheric_pressure", "battery",
  "blood_glucose_concentration", "carbon_dioxide", "carbon_monoxide",
  "conductivity", "current", "data_rate", "data_size", "distance", "duration",
  "energy", "energy_distance", "energy_storage", "frequency", "gas",
  "humidity", "illuminance", "irradiance", "moisture", "monetary",
  "nitrogen_dioxide", "nitrogen_monoxide", "nitrous_oxide", "ozone", "ph",
  "pm1", "pm10", "pm25", "power", "power_factor", "precipitation",
  "precipitation_intensity", "pressure", "reactive_energy", "reactive_power",
  "signal_strength", "sound_pressure", "speed", "sulphur_dioxide",
  "temperature", "volatile_organic_compounds",
  "volatile_organic_compounds_parts", "voltage", "volume", "volume_flow_rate",
  "volume_storage", "water", "weight", "wind_direction", "wind_speed",
];

const CLASSES_FOR_TYPE = {
  bool: BINARY_CLASSES,
  number: NUMERIC_CLASSES,
  // A read-only string is a sensor, where enum is the one class that fits;
  // a writable one is a text entity, which has no device class at all.
  string: ["enum"],
  // These publish a moment, and a moment renders as local time only under
  // timestamp. The server already sets it when the field is left empty.
  time: ["timestamp"],
  date: ["date"],
  datetime: ["timestamp"],
};

// Why a type has nothing to offer, in the words of the thing doing the
// refusing — "none available" on its own reads like a bug.
// The page in Home Assistant's own documentation that lists what a field
// accepts. Linked rather than copied: the lists change with every release,
// and a copy here would quietly fall behind.
const DOCS = {
  deviceClass: {
    bool: "https://developers.home-assistant.io/docs/core/entity/binary-sensor/#device-classes",
    other: "https://developers.home-assistant.io/docs/core/entity/sensor/#device-classes",
  },
  stateClass: "https://developers.home-assistant.io/docs/core/entity/sensor/#state-classes",
};

// What Home Assistant takes as a unit beside each device class, read out of
// its own DEVICE_CLASS_UNITS (core 2026.12.2).
//
// A unit the class does not know is not ignored and not corrected: the
// entity is refused at discovery, and the only sign is a line in the core
// log — "The unit of measurement `day` is not valid together with device
// class `duration`" — with nothing whatever on the dashboard.
// trash_takeout_streak was published that way for as long as it existed.
//
// A class missing from this list is one Home Assistant does not constrain:
// monetary takes "₽", and the binary classes have no units at all. An empty
// list means the class takes no unit. No unit is always allowed: the check
// only runs on a unit that is there.
const UNITS_FOR_CLASS = {
  absolute_humidity: ["g/m³", "mg/m³"],
  apparent_power: ["VA", "kVA", "mVA"],
  aqi: [],
  area: ["ac", "cm²", "ft²", "ha", "in²", "km²", "mi²", "mm²", "m²", "yd²"],
  atmospheric_pressure: [
    "Pa", "atm", "bar", "cbar", "hPa", "inHg", "inH₂O", "kPa", "mPa",
    "mbar", "mmHg", "psi",
  ],
  battery: ["%"],
  blood_glucose_concentration: ["mg/dL", "mmol/L"],
  carbon_dioxide: ["ppm"],
  carbon_monoxide: ["mg/m³", "ppb", "ppm", "μg/m³"],
  conductivity: ["S/cm", "mS/cm", "μS/cm"],
  current: ["A", "mA", "μA"],
  data_rate: [
    "B/s", "GB/s", "Gbit/s", "GiB/s", "KiB/s", "MB/s", "Mbit/s", "MiB/s",
    "bit/s", "kB/s", "kbit/s",
  ],
  data_size: [
    "B", "EB", "EiB", "GB", "Gbit", "GiB", "KiB", "MB", "Mbit", "MiB", "PB",
    "PiB", "TB", "TiB", "YB", "YiB", "ZB", "ZiB", "bit", "kB", "kbit",
  ],
  distance: ["cm", "ft", "in", "km", "m", "mi", "mm", "nmi", "yd"],
  duration: ["d", "h", "min", "ms", "s", "μs"],
  energy: [
    "GJ", "GWh", "Gcal", "J", "MJ", "MWh", "Mcal", "TWh", "Wh", "cal", "kJ",
    "kWh", "kcal", "mWh", "thm",
  ],
  energy_distance: ["Wh/km", "kWh/100km", "km/kWh", "mi/kWh"],
  energy_storage: [
    "GJ", "GWh", "Gcal", "J", "MJ", "MWh", "Mcal", "TWh", "Wh", "cal", "kJ",
    "kWh", "kcal", "mWh", "thm",
  ],
  frequency: ["GHz", "Hz", "MHz", "kHz", "mHz"],
  gas: ["CCF", "L", "MCF", "ft³", "m³"],
  humidity: ["%"],
  illuminance: ["lx"],
  irradiance: ["BTU/(h⋅ft²)", "W/m²"],
  moisture: ["%"],
  nitrogen_dioxide: ["ppb", "ppm", "μg/m³"],
  nitrogen_monoxide: ["ppb", "μg/m³"],
  nitrous_oxide: ["μg/m³"],
  ozone: ["ppb", "ppm", "μg/m³"],
  ph: [],
  pm1: ["μg/m³"],
  pm10: ["μg/m³"],
  pm25: ["μg/m³"],
  pm4: ["μg/m³"],
  power: ["GW", "MW", "TW", "W", "kW", "mW"],
  power_factor: ["%"],
  precipitation: ["cm", "in", "mm"],
  precipitation_intensity: ["in/d", "in/h", "mm/d", "mm/h"],
  pressure: [
    "Pa", "atm", "bar", "cbar", "hPa", "inHg", "inH₂O", "kPa", "mPa",
    "mbar", "mmHg", "psi",
  ],
  radon: ["Bq/m³", "pCi/L"],
  reactive_energy: ["kvarh", "varh"],
  reactive_power: ["kvar", "mvar", "var"],
  signal_strength: ["dB", "dBm"],
  sound_pressure: ["dB", "dBA"],
  speed: [
    "Beaufort", "ft/s", "in/d", "in/h", "in/s", "km/h", "kn", "m/min",
    "m/s", "mm/d", "mm/h", "mm/s", "mph",
  ],
  sulphur_dioxide: ["ppb", "μg/m³"],
  temperature: ["K", "°C", "°F"],
  temperature_delta: ["K", "°C", "°F"],
  volatile_organic_compounds: ["mg/m³", "μg/m³"],
  volatile_organic_compounds_parts: ["ppb", "ppm"],
  voltage: ["MV", "V", "kV", "mV", "μV"],
  volume: ["CCF", "L", "MCF", "fl. oz.", "ft³", "gal", "mL", "m³"],
  volume_flow_rate: [
    "L/h", "L/min", "L/s", "ft³/min", "gal/d", "gal/h", "gal/min", "mL/s",
    "m³/h", "m³/min", "m³/s",
  ],
  volume_storage: ["CCF", "L", "MCF", "fl. oz.", "ft³", "gal", "mL", "m³"],
  water: ["CCF", "L", "MCF", "ft³", "gal", "m³"],
  weight: ["g", "kg", "lb", "mg", "oz", "st", "μg"],
  wind_direction: ["°"],
  wind_speed: [
    "Beaufort", "ft/s", "in/s", "km/h", "kn", "m/min", "m/s", "mm/s", "mph",
  ],
};

const NO_CLASS_BECAUSE = {
  string: "A string is published as plain text, and only an enum sensor takes a class.",
};

let people = [];
let attributes = [];
let values = [];
let deviceClasses = [];
let stateClasses = [];
let current = null; // whose values the first screen is showing
// Which screen: the values people hold, or the attributes themselves.
let view = "values";

async function gql(query, variables = {}) {
  const res = await fetch(QUERY, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ query, variables }),
  });
  const body = await res.json();
  if (body.errors && body.errors.length) {
    // The server's wording is the useful part: "Alice does not have
    // lunch_time" says more than anything this page could invent.
    throw new Error(body.errors[0].message);
  }
  return body.data;
}

function toast(message, bad = false) {
  const el = document.getElementById("toast");
  el.textContent = message;
  el.classList.toggle("bad", bad);
  el.classList.add("show");
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => el.classList.remove("show"), bad ? 6000 : 2500);
}

function personName(userID) {
  const p = people.find((x) => x.externalID === userID);
  return p ? p.displayName || p.slug || userID : userID;
}

function titleCase(name) {
  return name.replace(/_/g, " ").replace(/\b\w/g, (c) => c.toUpperCase());
}

async function load() {
  const data = await gql(`{
    users(first: 100) { edges { node { id externalID displayName slug exposed } } }
    attributes(first: 200) {
      edges { node {
        id name displayName valueType icon unit deviceClass stateClass
        entitySlug exposed writable valueMin valueMax valueStep defaultValue
      } }
    }
    attributeValues(first: 500) {
      edges { node {
        id userID value usesDefault exposed writable
        effectiveExposed effectiveWritable
        attribute { id name }
      } }
    }
  }`);
  people = data.users.edges.map((e) => e.node);
  attributes = data.attributes.edges.map((e) => e.node);
  // The row the list draws is a value joined to its description, so every
  // field the controls need sits in one place.
  const byID = new Map(attributes.map((a) => [a.id, a]));
  values = data.attributeValues.edges.map((e) => {
    const v = e.node;
    return { ...v, attr: byID.get(v.attribute.id) || v.attribute };
  });
  render();
}

// render draws whichever screen is showing, and hides the parts that belong
// to the other one.
function render() {
  for (const [name, button] of [
    ["values", "view-values"],
    ["attributes", "view-attributes"],
    ["people", "view-people"],
  ]) {
    document.getElementById(button).setAttribute("aria-current", view === name);
  }
  // People filter the values; the attributes are the same for everybody.
  document.getElementById("people").hidden = view !== "values";
  // An attribute is created on the screen that lists them.

  closeDrawers();
  if (view === "values") {
    renderPeople();
    renderValues();
  } else if (view === "attributes") {
    renderAttributes();
  } else {
    renderPeopleScreen();
  }
}

// The two vocabularies come from the schema itself, so a class added to the
// enum on the server shows up here without this file being touched.
async function loadVocabularies() {
  try {
    const data = await gql(`{
      device: __type(name: "AttributeDeviceClass") { enumValues { name } }
      state: __type(name: "AttributeStateClass") { enumValues { name } }
    }`);
    deviceClasses = (data.device?.enumValues || []).map((v) => v.name);
    stateClasses = (data.state?.enumValues || []).map((v) => v.name);
  } catch (e) {
    // Not fatal: the editor offers nothing rather than refusing to open.
    deviceClasses = [];
    stateClasses = [];
  }
}

function renderPeople() {
  const nav = document.getElementById("people");
  nav.replaceChildren();

  // One person at a time. Everybody at once was a wall of rows in which the
  // only way to tell whose a row was was the tag beside its name.
  //
  // Somebody holding a value but missing from the users table is here too:
  // they have entities, and dropping them would leave no way to reach them.
  const tabs = everybody()
    .map((id) => people.find((p) => p.externalID === id) ||
      { externalID: id, displayName: personName(id), exposed: false })
    .sort((a, b) => {
      if (!!a.exposed !== !!b.exposed) return a.exposed ? -1 : 1;
      return (a.displayName || a.slug || "").localeCompare(b.displayName || b.slug || "");
    });

  if (!tabs.some((p) => p.externalID === current)) {
    current = tabs.length ? tabs[0].externalID : null;
  }

  for (const p of tabs) {
    const mine = rowsFor(p.externalID).length;
    const b = button(`${p.displayName || p.slug || p.externalID} (${mine})`, () => {
      current = p.externalID;
      renderPeople();
      renderValues();
    });
    b.setAttribute("aria-current", current === p.externalID);
    nav.append(b);
  }
}

function button(label, onClick, cls = "") {
  const b = document.createElement("button");
  b.textContent = label;
  if (cls) b.className = cls;
  b.addEventListener("click", onClick);
  return b;
}

// What one person has: the attributes somebody gave them, and nothing else.
// A default is what a row holds when nobody has written a value into it, not
// a reason for the row to exist — an attribute reaches the people it was
// given to and no one further.
function rowsFor(userID) {
  const byID = new Map(attributes.map((a) => [a.id, a]));
  return values
    .filter((v) => v.userID === userID)
    .map((v) => ({ ...v, attr: byID.get(v.attribute.id) || v.attribute }));
}

function everybody() {
  const ids = people.map((p) => p.externalID);
  // Somebody holding a value who was never synced from Home Assistant still
  // has entities, so they belong on this screen too.
  for (const v of values) if (!ids.includes(v.userID)) ids.push(v.userID);
  return ids;
}

function renderValues() {
  const list = document.getElementById("list");
  list.replaceChildren();

  const rows = (current === null ? [] : [current])
    .flatMap((userID) => rowsFor(userID))
    .sort((a, b) => (a.userID + a.attr.name).localeCompare(b.userID + b.attr.name));

  if (current !== null && attributes.length) {
    list.append(button("+ Give an attribute", () => openGiveTo(current), "add-row"));
  }

  if (!rows.length) {
    const p = document.createElement("p");
    p.className = "empty";
    p.textContent = attributes.length
      ? "Nobody gave them anything yet."
      : "Nothing here yet. Create the first attribute.";
    list.append(p);
  }

  for (const v of rows) list.append(renderRow(v));
}

// The attributes themselves: one row each, however many people hold them,
// gathered under the type they are published as.
//
// The type is what makes two attributes behave alike — it decides the Home
// Assistant component, which device classes fit, and what a value may even
// say — so it is the one grouping that tells a reader something the names
// do not. Flat, the list was a heap in which sleep_time sat between
// sick_leave and trash_takeout_streak for no reason but the alphabet.
function renderAttributes() {
  const list = document.getElementById("list");
  list.replaceChildren();
  list.append(button("+ New attribute", openAttributeCreator, "add-row"));

  if (!attributes.length) {
    const p = document.createElement("p");
    p.className = "empty";
    p.textContent = "No attributes yet.";
    list.append(p);
    return;
  }

  for (const [type, group] of byValueType(attributes)) {
    const heading = document.createElement("h2");
    heading.className = "section";
    heading.textContent = `${type} (${group.length})`;
    list.append(heading);
    for (const a of group) list.append(attributeRow(a));
  }
}

// byValueType gathers the attributes under their type, in the order the
// editor offers the types rather than alphabetically: bool before string is
// the order somebody creating an attribute already read, and nothing about
// the words themselves says which comes first.
//
// A type nobody uses gets no heading at all, and one the editor no longer
// offers — "auto", from before the type was spelled out — comes last, where
// it reads as the leftover it is.
function byValueType(all) {
  const groups = new Map();
  for (const a of [...all].sort((x, y) => x.name.localeCompare(y.name))) {
    const type = a.valueType || "auto";
    if (!groups.has(type)) groups.set(type, []);
    groups.get(type).push(a);
  }
  const offered = TYPES.filter((t) => groups.has(t));
  const leftovers = [...groups.keys()].filter((t) => !TYPES.includes(t)).sort();
  return [...offered, ...leftovers].map((t) => [t, groups.get(t)]);
}

// One attribute, as it reads on the screen that lists them. The type is not
// among its tags: the heading above the row already said it.
function attributeRow(a) {
  const holders = values.filter((v) => v.attribute.id === a.id).length;
  const row = document.createElement("div");
  row.className = "row";
  if (a.exposed === false) row.classList.add("hidden-entity");

  const left = document.createElement("div");
  const name = document.createElement("div");
  name.className = "name";
  name.append(iconImg(a.icon), document.createTextNode(a.displayName || titleCase(a.name)));

  const meta = document.createElement("div");
  meta.className = "meta";
  if (a.unit) meta.append(tag(a.unit));
  if (a.deviceClass) meta.append(tag(a.deviceClass));
  if (a.exposed === false) meta.append(tag("hidden"));
  if (a.writable) meta.append(tag("writable"));
  meta.append(textSpan(a.name));
  // Who it reaches, which is the thing a default changes.
  meta.append(textSpan(reach(holders)));
  const actions = document.createElement("div");
  actions.className = "row-actions";
  actions.append(button("settings", () => openAttributeEditor(a, row), "link"));
  actions.append(button("give to…", () => openGive(a), "link"));
  actions.append(button("delete attribute", () => deleteAttribute(a), "link danger"));

  left.append(name, meta, actions);

  const right = document.createElement("div");
  right.className = "control";
  if (a.defaultValue !== null && a.defaultValue !== undefined) {
    right.append(tag(`default ${a.defaultValue}`));
  }
  row.append(left, right);
  return row;
}

// The people themselves, and the one switch that decides whether anything
// of theirs reaches Home Assistant at all.
function renderPeopleScreen() {
  const list = document.getElementById("list");
  list.replaceChildren();

  if (!people.length) {
    const p = document.createElement("p");
    p.className = "empty";
    p.textContent = "Nobody here yet. Sync reads them from Home Assistant.";
    list.append(p);
    return;
  }

  // Published first: those are the people whose entities exist, and the ones
  // somebody came here to look at. Alphabetical within each half.
  const ordered = [...people].sort((a, b) => {
    if (!!a.exposed !== !!b.exposed) return a.exposed ? -1 : 1;
    return (a.displayName || a.slug || "").localeCompare(b.displayName || b.slug || "");
  });

  for (const person of ordered) {
    const rows = rowsFor(person.externalID);
    const row = document.createElement("div");
    row.className = "row";
    if (!person.exposed) row.classList.add("hidden-entity");

    const left = document.createElement("div");
    const name = document.createElement("div");
    name.className = "name";
    name.append(iconImg(person.exposed ? "mdi:account" : "mdi:account-off"),
      document.createTextNode(person.displayName || person.slug || person.externalID));

    const meta = document.createElement("div");
    meta.className = "meta";
    if (person.slug) meta.append(tag(person.slug));
    meta.append(textSpan(person.externalID));
    meta.append(textSpan(
      person.exposed
        ? `${rows.length} ${rows.length === 1 ? "entity" : "entities"} in Home Assistant`
        : `nothing published (${rows.length} would be)`
    ));
    const actions = document.createElement("div");
    actions.className = "row-actions";
    actions.append(button("settings", () => openPersonEditor(person, row), "link"));
    left.append(name, meta, actions);

    const right = document.createElement("div");
    right.className = "control";
    right.append(tag(person.exposed ? "published" : "not published"));
    row.append(left, right);
    list.append(row);
  }
}

// reach says who has an entity for this attribute. Only the people it was
// given to: a default decides what their entity shows, never who has one.
function reach(holders) {
  if (!holders) return "given to nobody yet";
  return `given to ${holders} ${holders === 1 ? "person" : "people"}`;
}

function renderRow(v) {
  const a = v.attr;
  const row = document.createElement("div");
  row.className = "row";
  if (!v.effectiveExposed) row.classList.add("hidden-entity");

  const left = document.createElement("div");
  const name = document.createElement("div");
  name.className = "name";
  name.append(iconImg(a.icon), document.createTextNode(a.displayName || titleCase(a.name)));

  // Nobody has written a value here: what Home Assistant shows is the
  // attribute's default, and it follows that default when it changes.
  if (v.usesDefault) row.classList.add("by-default");

  const meta = document.createElement("div");
  meta.className = "meta";
  meta.append(tag(a.valueType));
  if (v.usesDefault) {
    const mark = tag("default");
    mark.classList.add("default-tag");
    meta.append(mark);
  }
  if (!v.effectiveExposed) meta.append(tag("hidden"));
  if (v.effectiveWritable) meta.append(tag("writable"));
  if (v.exposed !== null || v.writable !== null) meta.append(tag("own rules"));
  meta.append(textSpan(a.name));

  const actions = document.createElement("div");
  actions.className = "row-actions";
  actions.append(button("this person", () => openValueEditor(v, row), "link"));
  // Only worth offering when there is a default to go back to, and only
  // once they have a value of their own to give up.
  if (!v.usesDefault && hasDefault(a)) {
    actions.append(button("follow default", () => followDefault(v), "link"));
  }
  actions.append(button("take away", () => takeAway(v), "link danger"));

  left.append(name, meta, actions);
  left.append();
  row.append(left, control(v));
  return row;
}

// hasDefault says whether the attribute has something to stand in for a
// value nobody has written.
function hasDefault(a) {
  return a.defaultValue !== null && a.defaultValue !== undefined;
}

function textSpan(text) {
  const s = document.createElement("span");
  s.textContent = text;
  return s;
}

function tag(text) {
  const s = document.createElement("span");
  s.className = "tag";
  s.textContent = text;
  return s;
}

// A Material Design icon, drawn by name from the icon CDN rather than
// bundled: the whole set is some seven thousand files and this page needs the
// dozen somebody picked.
function iconImg(icon) {
  const span = document.createElement("span");
  span.className = "icon";
  if (!icon) return span;
  const img = document.createElement("img");
  img.src = iconURL(icon);
  img.alt = "";
  img.loading = "lazy";
  span.append(img);
  return span;
}

function iconURL(icon) {
  const name = icon.startsWith("mdi:") ? icon.slice(4) : icon;
  // Served by this binary. Nothing here reaches outside the house.
  return `/icons/mdi/${encodeURIComponent(name)}.svg`;
}

// control builds the editor the type deserves: a switch for a flag, a clock
// for a time. A text box for everything would be fewer lines and worse.
//
// Nothing here writes on its own. A control that saved as it was touched sent
// every step on the way to the value meant: a number scrolled from 30 to 300
// wrote 30 first, and a digit typed by mistake was in Home Assistant before
// it could be taken back. Save appears once something changed and goes away
// once it is written.
function control(v) {
  const type = v.attr.valueType;
  const box = document.createElement("div");
  box.className = "control";

  const save = button("Save", () => commit(), "save");
  save.hidden = true;
  const touched = () => { save.hidden = false; };

  let read = () => v.value;

  const commit = async () => {
    const m = MUTATOR[type];
    if (!m) {
      toast(`A ${type} value cannot be edited here`, true);
      return;
    }
    const value = read();
    if (value === null || value === undefined || value === "") {
      toast("Nothing to save", true);
      return;
    }
    save.disabled = true;
    try {
      const data = await gql(
        `mutation($u: String!, $n: String!, $v: ${argType(type)}!) {
           ${m.name}(input: {userID: $u, attributeName: $n, ${m.arg}: $v}) { value }
         }`,
        { u: v.userID, n: v.attr.name, v: value }
      );
      v.value = data[m.name].value;
      save.hidden = true;
      toast("Saved");
      // The default was standing in until now, and this is the write that
      // ends that: the row loses its tag and gains the button handing the
      // question back, so it is rebuilt rather than updated in place.
      if (v.usesDefault) {
        await load();
        return;
      }
    } catch (e) {
      toast(e.message, true);
      // The server refused, so the row still holds the old value: redraw
      // rather than leave the control showing something that was not saved.
      renderValues();
    } finally {
      save.disabled = false;
    }
  };

  // Enter saves, for the same reason every other form does it.
  const onEnter = (input) =>
    input.addEventListener("keydown", (e) => {
      if (e.key === "Enter") {
        e.preventDefault();
        commit();
      }
    });

  switch (type) {
    case "bool": {
      const label = document.createElement("label");
      label.className = "switch";
      const input = document.createElement("input");
      input.type = "checkbox";
      input.checked = v.value === true;
      input.addEventListener("change", touched);
      read = () => input.checked;
      const slider = document.createElement("span");
      slider.className = "slider";
      label.append(input, slider);
      box.append(label);
      break;
    }
    case "number": {
      const input = numberInput(v);
      read = () => (input.value === "" ? null : Number(input.value));
      input.addEventListener("input", touched);
      onEnter(input);
      box.append(
        button("−", () => adjust(v, -step(v)), "ghost"),
        input,
        button("+", () => adjust(v, step(v)), "ghost")
      );
      break;
    }
    case "time":
    case "date":
    case "datetime": {
      const input = document.createElement("input");
      input.type = type === "time" ? "time" : type === "date" ? "date" : "datetime-local";
      if (type === "time") input.step = 1;
      input.value = forInput(v);
      read = () => (input.value ? fromInput(v, input.value) : null);
      input.addEventListener("input", touched);
      onEnter(input);
      box.append(input);
      break;
    }
    default: {
      const input = document.createElement("input");
      input.type = "text";
      input.value = v.value ?? "";
      read = () => input.value;
      input.addEventListener("input", touched);
      onEnter(input);
      box.append(input);
    }
  }

  box.append(save);
  return box;
}

function argType(valueType) {
  return valueType === "bool" ? "Boolean" : valueType === "number" ? "Float" : "String";
}

function numberInput(v) {
  const input = document.createElement("input");
  input.type = "number";
  input.value = v.value ?? 0;
  if (v.attr.valueStep != null) input.step = v.attr.valueStep;
  if (v.attr.valueMin != null) input.min = v.attr.valueMin;
  if (v.attr.valueMax != null) input.max = v.attr.valueMax;
  return input;
}

function step(v) {
  return v.attr.valueStep || 1;
}

// adjust, not set: two people pressing + at the same moment must both count,
// and the server settles that under a row lock. It writes straight away on
// purpose, unlike the field beside it — "add five" is a whole instruction,
// while a half-typed number is not, and holding it back would mean sending
// the sum this page worked out instead of the one the row really holds.
async function adjust(v, delta) {
  try {
    const data = await gql(
      `mutation($u: String!, $n: String!, $d: Float!) {
         adjustNumberAttribute(input: {userID: $u, attributeName: $n, delta: $d}) { value }
       }`,
      { u: v.userID, n: v.attr.name, d: delta }
    );
    v.value = data.adjustNumberAttribute.value;
    renderValues();
    toast(`${delta > 0 ? "+" : ""}${delta} → ${v.value}`);
  } catch (e) {
    toast(e.message, true);
  }
}

// A datetime is stored as a UTC moment; the browser's picker speaks local
// time. Convert at the edge, in both directions, or an hour goes missing.
function forInput(v) {
  if (!v.value) return "";
  if (v.attr.valueType !== "datetime") return v.value;
  const d = new Date(v.value);
  const pad = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function fromInput(v, raw) {
  if (v.attr.valueType !== "datetime") return raw;
  return new Date(raw).toISOString();
}

// Takes the attribute away from one person. The attribute itself stays, and
// so does everybody else's copy of it.
async function takeAway(v) {
  const who = personName(v.userID);
  const what = v.attr.displayName || titleCase(v.attr.name);
  if (!confirm(`Take "${what}" away from ${who}?\n\nTheir entity disappears from Home Assistant, and the value they hold goes with it. The attribute stays, and so does everybody else's.`)) return;
  try {
    await gql(`mutation($id: ID!) { unassignAttribute(id: $id) { id } }`, { id: v.id });
    toast(`${who} no longer has ${what}`);
    await load();
  } catch (e) {
    toast(e.message, true);
  }
}

// Gives up this person's own value, so their entity shows the attribute's
// default again — and keeps up with it when it changes. They still have the
// attribute: this is the value going, not the row.
async function followDefault(v) {
  try {
    await gql(
      `mutation($id: ID!) {
         updateAttributeValue(id: $id, input: {}, clearValue: true) { id }
       }`,
      { id: v.id }
    );
    toast("Following the default again");
    await load();
  } catch (e) {
    toast(e.message, true);
  }
}

// The attribute itself, and with it every value anybody holds of it.
async function deleteAttribute(a) {
  const holders = values.filter((v) => v.attribute.id === a.id).length;
  const also = holders
    ? `\n\n${holders} ${holders === 1 ? "person holds" : "people hold"} it, and ${holders === 1 ? "that value goes" : "those values go"} too.`
    : "";
  if (!confirm(`Delete the attribute "${a.name}" itself?${also}\n\nThis cannot be undone.`)) return;
  try {
    await gql(`mutation($id: ID!) { deleteAttribute(id: $id) { id } }`, { id: a.id });
    toast(`Deleted ${a.name}`);
    await load();
  } catch (e) {
    toast(e.message, true);
  }
}

// ---- form helpers ----------------------------------------------------------

function text(name, label, value, placeholder = "") {
  const l = document.createElement("label");
  l.textContent = label;
  const i = document.createElement("input");
  i.type = "text";
  i.name = name;
  i.value = value ?? "";
  i.placeholder = placeholder;
  l.append(i);
  return l;
}

// The Cyrillic a Russian display name is written in, spelled the way the
// English half of this service can address it. Not a transliteration
// standard, just the one people recognise from URLs.
const CYRILLIC = {
  а: "a", б: "b", в: "v", г: "g", д: "d", е: "e", ё: "e", ж: "zh", з: "z",
  и: "i", й: "y", к: "k", л: "l", м: "m", н: "n", о: "o", п: "p", р: "r",
  с: "s", т: "t", у: "u", ф: "f", х: "h", ц: "c", ч: "ch", ш: "sh", щ: "sch",
  ъ: "", ы: "y", ь: "", э: "e", ю: "yu", я: "ya",
};

// latinise spells Cyrillic in the alphabet the rest of the service uses,
// keeping the case so a camelCased Russian name still splits into words.
//
// A capital letter spelled with two of them follows the letter after it: in
// ЧИСТКА the Ч is part of a shouted word and becomes CH, while in Чистка it
// starts one and becomes Ch. Spelling it Ch either way put a word boundary
// in the middle of the first word.
function latinise(text) {
  const letters = [...text];
  return letters.map((ch, i) => {
    const lower = ch.toLowerCase();
    const spelled = CYRILLIC[lower];
    if (spelled === undefined) return ch;
    if (ch === lower) return spelled;

    const next = letters[i + 1] ?? "";
    const shouting = next !== "" && next === next.toUpperCase() && next !== next.toLowerCase();
    return shouting ? spelled.toUpperCase()
      : spelled.charAt(0).toUpperCase() + spelled.slice(1);
  }).join("");
}

// attributeName turns what somebody called the attribute into what the rest
// of the service addresses it by: a topic segment, part of an entity id, and
// the word they will type in an automation.
//
// It takes a name written any of the ways people write them — words apart,
// sleepTime, SleepTime, SLEEP_TIME — and reads the word boundaries out of
// each. Spaces and dashes join the words with an underscore, anything else
// that cannot be in a name is dropped, and a run of underscores collapses to
// one. What comes out is never longer than the column holding it.
const NAME_LIMIT = 200;

function attributeName(displayName) {
  return latinise(displayName || "")
    // sleepTime, and where SLEEPTime stops shouting: one word into the next.
    .replace(/([a-z0-9])([A-Z])/g, "$1 $2")
    .replace(/([A-Z]+)([A-Z][a-z])/g, "$1 $2")
    .replace(/[\s-]+/g, "_")
    .toLowerCase()
    .replace(/[^a-z0-9_]+/g, "")
    .replace(/_+/g, "_")
    .replace(/^_|_$/g, "")
    .slice(0, NAME_LIMIT)
    .replace(/_$/, "");
}

// A line under a field saying what it will take.
function withHint(field, hint) {
  const line = document.createElement("span");
  line.className = "meta hint";
  line.textContent = hint;
  field.append(line);
  return field;
}

function number(name, label, value) {
  const l = document.createElement("label");
  l.textContent = label;
  const i = document.createElement("input");
  i.type = "number";
  i.name = name;
  i.step = "any";
  i.value = value ?? "";
  l.append(i);
  return l;
}

function select(name, label, options, value = "") {
  const l = document.createElement("label");
  l.textContent = label;
  const s = document.createElement("select");
  s.name = name;
  for (const opt of options) {
    if (Array.isArray(opt)) {
      const o = document.createElement("option");
      o.value = opt[0];
      o.textContent = opt[1];
      s.append(o);
    } else {
      const g = document.createElement("optgroup");
      g.label = opt.label;
      for (const [v, caption] of opt.options) {
        const o = document.createElement("option");
        o.value = v;
        o.textContent = caption;
        g.append(o);
      }
      s.append(g);
    }
  }
  s.value = value ?? "";
  l.append(s);
  return l;
}

// An information icon linking to the Home Assistant page that lists what
// this field accepts. The lists move with each release, so the page is the
// answer rather than anything written here.
function docsLink(field, href) {
  const a = document.createElement("a");
  a.className = "docs";
  a.href = href;
  a.target = "_blank";
  a.rel = "noreferrer noopener";
  a.title = `What ${field} means in Home Assistant`;
  const img = document.createElement("img");
  img.src = iconURL("mdi:information-outline");
  img.alt = `About ${field}`;
  a.append(img);
  return a;
}

// withDocs puts that icon on the same line as the field's name. The label
// stacks its children, so the name and the icon go into one box together
// rather than the icon landing on a line of its own.
function withDocs(field, name, href) {
  const label = field.querySelector("label") || field;
  const head = document.createElement("span");
  head.className = "label-head";
  const caption = label.firstChild;
  label.insertBefore(head, caption);
  head.append(caption, docsLink(name, href));
  return field;
}

// The unit, next to what the device class will accept as one.
//
// A class with a vocabulary offers it, the way device_class itself does,
// instead of taking whatever is typed and letting Home Assistant refuse the
// entity in silence. A class it does not constrain keeps the free text box:
// "₽" is a unit, and no list has it.
//
// What is already stored is kept either way, under a heading saying what
// Home Assistant makes of it — an attribute does not quietly lose its unit
// by having its editor opened.
function unitField(value, deviceClass) {
  const wrap = document.createElement("div");
  wrap.dataset.field = "unit";
  const stored = value ?? "";
  const allowed = deviceClass ? UNITS_FOR_CLASS[deviceClass] : undefined;

  if (allowed === undefined) {
    const field = text("unit", "Unit", stored, "₽");
    if (deviceClass) withHint(field, `${deviceClass} takes any unit.`);
    wrap.append(field);
    return wrap;
  }

  const options = [["", "none"], ...allowed.map((u) => [u, u])];
  if (stored && !allowed.includes(stored)) {
    options.push({
      label: `Refused beside ${deviceClass}`,
      options: [[stored, stored]],
    });
  }
  const field = select("unit", "Unit", options, stored);
  withHint(field, allowed.length
    ? `${deviceClass} takes ${orOneOf(allowed)}, or no unit at all.`
    : `${deviceClass} takes no unit.`);
  wrap.append(field);
  return wrap;
}

// "d, h, min, ms, s or μs" — a sentence, because the hint is one.
function orOneOf(items) {
  if (items.length < 2) return items.join("");
  return `${items.slice(0, -1).join(", ")} or ${items[items.length - 1]}`;
}

// The device classes this type can carry, and nothing else.
function deviceClassField(valueType, value) {
  const wrap = document.createElement("div");
  wrap.dataset.field = "deviceClass";

  // Crossed with the schema's own enum: a class this server does not know
  // would be refused on save, which is a worse way to find out.
  const known = new Set(deviceClasses);
  const fits = (CLASSES_FOR_TYPE[valueType] || []).filter((c) => known.has(c));
  const options = [["", "none"], ...fits.map((c) => [c, c])];

  // Something already set that does not belong to this type — an older row,
  // or a class set through the API. Kept so that opening the editor and
  // saving does not quietly throw it away.
  if (value && !fits.includes(value)) {
    options.push({ label: `Does not fit a ${valueType}`, options: [[value, value]] });
  }

  const field = select("deviceClass", "device_class", options, value ?? "");
  withDocs(field, "device_class", DOCS.deviceClass[valueType === "bool" ? "bool" : "other"]);
  wrap.append(field);

  if (!fits.length) {
    const why = document.createElement("p");
    why.className = "meta";
    why.textContent = NO_CLASS_BECAUSE[valueType] ||
      `A ${valueType} attribute takes no device class.`;
    wrap.append(why);
    if (!value) field.querySelector("select").disabled = true;
  }
  return wrap;
}

function stateClassField(value) {
  const wrap = document.createElement("div");
  wrap.dataset.field = "stateClass";
  wrap.append(withDocs(
    select("stateClass", "state_class",
      [["", "none"], ...stateClasses.map((c) => [c, c])], value ?? ""),
    "state_class", DOCS.stateClass));
  return wrap;
}

// A list of checkboxes, not a multi-select: a browser's multi-select hides
// how many are picked behind a scroll, and picking several there means
// knowing to hold a modifier.
function peoplePicker(label, checked = [], exclude = []) {
  const wrap = document.createElement("fieldset");
  wrap.className = "people-picker";
  const legend = document.createElement("legend");
  legend.textContent = label;
  wrap.append(legend);

  const shown = people.filter((p) => !exclude.includes(p.externalID));
  if (!shown.length) {
    const p = document.createElement("p");
    p.className = "empty";
    p.textContent = "Everybody has this one already.";
    wrap.append(p);
    return wrap;
  }

  for (const person of shown) {
    const l = document.createElement("label");
    l.className = "check";
    const i = document.createElement("input");
    i.type = "checkbox";
    i.name = "person";
    i.value = person.externalID;
    i.checked = checked.includes(person.externalID);
    l.append(i, document.createTextNode(person.displayName || person.slug || person.externalID));
    wrap.append(l);
  }
  return wrap;
}

function pickedPeople(root) {
  return [...root.querySelectorAll('input[name="person"]:checked')].map((i) => i.value);
}

// The attribute's default, in whatever shape its type takes. A bool gets
// three states rather than a checkbox, because "no default" and "default
// false" are different things: one publishes nothing, the other publishes
// off.
function defaultField(valueType, value) {
  const has = value !== null && value !== undefined;
  if (valueType === "bool") {
    return select("defaultValue", "Default value",
      [["", "no default"], ["true", "yes"], ["false", "no"]],
      has ? String(value) : "");
  }
  const placeholder = {
    time: "21:00:00",
    date: "2026-12-31",
    datetime: "2026-12-31T21:00:00Z",
    number: "0",
  }[valueType] || "";
  return text("defaultValue", "Default value", has ? String(value) : "", placeholder);
}

// ---- the yes/no field ------------------------------------------------------

// One component for every yes-or-no setting on this page, in two shapes.
//
// A plain one — a person publishes or they do not — is the switch alone.
//
// One that can defer to the level above it has three states, and a dropdown
// reading default / yes / no told you nothing about which way "default"
// currently falls. So an unset field is a button that offers to decide, and a
// decided one is the switch plus a reset that hands the question back. The
// switch starts where the inherited answer already stood, so pressing set and
// then save changes nothing by itself.
//
// The answer travels in a hidden input under the field's own name — "" for
// unset, "true" or "false" once decided — which is what readFields expects,
// whether the field is in a dialog or in a drawer.
function switchField(name, label, { value, fallback, note } = {}) {
  const overridable = fallback !== undefined;
  const field = document.createElement("div");
  field.className = "toggle-field";

  const caption = document.createElement("span");
  caption.className = "toggle-label";
  caption.textContent = label;

  const state = document.createElement("input");
  state.type = "hidden";
  state.name = name;

  const controls = document.createElement("span");
  controls.className = "toggle-controls";

  field.append(caption, controls);
  field.prepend(state);

  const sw = document.createElement("label");
  sw.className = "switch";
  const box = document.createElement("input");
  box.type = "checkbox";
  const slider = document.createElement("span");
  slider.className = "slider";
  sw.append(box, slider);
  box.addEventListener("change", () => { state.value = String(box.checked); });

  if (!overridable) {
    box.checked = !!value;
    state.value = String(box.checked);
    controls.append(sw);
    return field;
  }

  const inherited = document.createElement("span");
  inherited.className = "meta inherited";

  const set = button("set", () => show(!!fallback), "link");
  const reset = button("reset", () => show(null), "link");

  function show(decided) {
    controls.replaceChildren();
    if (decided === null) {
      state.value = "";
      inherited.textContent = `default — ${fallback ? "yes" : "no"}${note ? ` (${note})` : ""}`;
      controls.append(inherited, set);
      return;
    }
    box.checked = decided;
    state.value = String(decided);
    controls.append(sw, reset);
  }

  show(value === null || value === undefined ? null : !!value);
  return field;
}

// What this page calls its two overridable flags. Named so the call sites read
// as what they are rather than as a pile of arguments.
function flagField(name, label, value, fallback, note) {
  return switchField(name, label, { value, fallback, note });
}

// ---- icon picker -----------------------------------------------------------

// Icons are searched against the icon CDN rather than shipped with the page.
// Typing a name by hand still works, and still works with no network — which
// is the whole fallback this needs.
function iconField(value) {
  const wrap = document.createElement("div");
  wrap.className = "icon-field";

  const label = document.createElement("label");
  label.textContent = "Icon";
  const input = document.createElement("input");
  input.type = "text";
  input.name = "icon";
  input.value = value ?? "";
  input.placeholder = "mdi:bed-clock";
  label.append(input);

  const preview = document.createElement("span");
  preview.className = "icon big";
  const drawPreview = () => {
    preview.replaceChildren();
    const name = input.value.trim();
    if (name) preview.append(...iconImg(name).childNodes);
  };
  drawPreview();

  const results = document.createElement("div");
  results.className = "icon-results";

  let timer = null;
  const search = () => {
    clearTimeout(timer);
    const query = input.value.trim().replace(/^mdi:/, "");
    if (query.length < 2) {
      results.replaceChildren();
      return;
    }
    timer = setTimeout(async () => {
      try {
        const res = await fetch(
          `/icons/search?q=${encodeURIComponent(query)}&limit=36`
        );
        const body = await res.json();
        results.replaceChildren();
        for (const name of body.icons || []) {
          const b = document.createElement("button");
          b.type = "button";
          b.className = "icon-choice";
          b.title = name;
          const img = document.createElement("img");
          img.src = iconURL(name);
          img.alt = name;
          b.append(img);
          b.addEventListener("click", () => {
            input.value = name;
            drawPreview();
            results.replaceChildren();
          });
          results.append(b);
        }
      } catch (e) {
        // The service itself is unreachable, which the rest of the page is
        // about to say far more loudly. The field still takes a typed name.
        results.replaceChildren();
      }
    }, 250);
  };

  input.addEventListener("input", () => { drawPreview(); search(); });

  const head = document.createElement("div");
  head.className = "icon-head";
  head.append(preview, label);
  wrap.append(head, results);
  return wrap;
}

// ---- editors ---------------------------------------------------------------

let editingAttribute = null;
let editingValue = null;
let editingPerson = null;
let giving = null;
let givingTo = null;

// The description, shared by everybody holding it.
// Making one is still a dialog: there is no row to slide out of yet.
function openAttributeCreator() {
  editingAttribute = null;
  const fields = document.getElementById("editor-fields");
  fields.replaceChildren();
  document.getElementById("editor-title").textContent = "New attribute";
  fillAttributeFields(fields, null);
  document.getElementById("editor").showModal();
}

// Changing one slides out of its row.
function openAttributeEditor(a, row) {
  const holders = values.filter((v) => v.attribute.id === a.id).length;
  openDrawer(
    row,
    holders
      ? `Held by ${holders} ${holders === 1 ? "person" : "people"}: a change here reaches all of them.`
      : "Nobody has this attribute yet.",
    (fields) => fillAttributeFields(fields, a),
    () => {
      editingAttribute = a;
      return saveAttribute("drawer-fields");
    }
  );
}

function fillAttributeFields(fields, a) {
  const type = a ? a.valueType : "string";

  // What it is comes first. The type decides which Home Assistant component
  // the attribute becomes, and with it which of the fields below mean
  // anything — a bool has no unit, only a number has bounds. Asked at the
  // bottom, it was the question that settled the answers above it.
  if (!a) {
    const note = document.createElement("p");
    note.className = "meta wide";
    note.textContent = "The attribute itself. Pick who gets it at the bottom.";
    fields.append(note, select("valueType", "Type", TYPES.map((t) => [t, t]), "string"));
  }

  fields.append(
    text("displayName", "Display name", a?.displayName ?? "", "how Home Assistant shows it"));

  // The name follows the display name until somebody edits it themselves,
  // and then it is theirs: nothing typed on purpose gets overwritten. It
  // cannot be changed afterwards, which the note says, because topics and
  // entity ids are built from it.
  if (!a) {
    const nameField = text("name", "Attribute name", "", "sleep_time");
    const nameInput = nameField.querySelector("input");
    nameInput.pattern = "[a-z0-9_]+";
    nameInput.maxLength = NAME_LIMIT;
    nameInput.title = "lowercase letters, digits and underscores only";
    withHint(nameField, "lowercase letters, digits and underscores; fixed once created");

    const shown = fields.querySelector('input[name="displayName"]');
    let typedByHand = false;
    nameInput.addEventListener("input", () => { typedByHand = true; });
    shown.addEventListener("input", () => {
      if (!typedByHand) nameInput.value = attributeName(shown.value);
    });

    fields.append(nameField);
  }

  fields.append(
    unitField(a?.unit, a?.deviceClass),
    deviceClassField(type, a?.deviceClass),
    stateClassField(a?.stateClass),
    text("entitySlug", "entity_id suffix", a?.entitySlug ?? ""),
    boundsField(type, a),
    flagField("exposed", "Published to HA", a ? a.exposed : null, true, "everything is published unless said otherwise"),
    flagField("writable", "Writable from HA", a ? a.writable : null, false, "Home Assistant cannot write it back"),
    defaultField(type, a ? a.defaultValue : null)
  );
  const reachNote = document.createElement("p");
  reachNote.className = "meta wide";
  reachNote.textContent =
    "With a default, everybody gets this attribute and sees the default until they change it. Without one, only the people it is given to.";
  fields.append(reachNote);
  fields.append(iconField(a?.icon));

  if (!a) {
    fields.append(
      text("value", "Starting value", "", "21:00:00"),
      peoplePicker("Who gets it", current === null ? [] : [current])
    );
  }

  // Which units exist at all is the device class's business, so the unit is
  // redrawn whenever the class changes. The listener is attached again each
  // time, because the class picker is replaced rather than refilled.
  const followClass = () => {
    const picker = fields.querySelector('select[name="deviceClass"]');
    if (!picker) return;
    picker.addEventListener("change", () => redrawUnit(fields, picker.value));
  };
  followClass();

  // Everything the type decided is drawn again when the type changes. Both
  // classes belong to the type they were picked under — carrying one across
  // is how an attribute ends up with a class its new platform refuses — and
  // the bounds and the default belong to it just as much.
  const typePicker = fields.querySelector('select[name="valueType"]');
  if (typePicker) {
    typePicker.addEventListener("change", () => {
      fields.querySelector('[data-field="deviceClass"]')
        .replaceWith(deviceClassField(typePicker.value, ""));
      followClass();
      redrawUnit(fields, "");
      fields.querySelector('[data-field="stateClass"]').replaceWith(stateClassField(""));
      fields.querySelector('[data-field="bounds"]')
        .replaceWith(boundsField(typePicker.value, null));
      // The default is read as the old type's shape; a time default under a
      // number attribute would be refused on save.
      const oldDefault = fields.querySelector('[name="defaultValue"]').closest("label");
      oldDefault.replaceWith(defaultField(typePicker.value, null));
    });
  }
}

// Minimum, maximum and step: the bounds of a number entity, and nothing
// else has them. Home Assistant takes all three only from a writable
// number; on a time or a bool there was nowhere for them to go, and three
// empty boxes asking for a step on a sick_leave switch said otherwise.
function boundsField(valueType, a) {
  const wrap = document.createElement("div");
  wrap.dataset.field = "bounds";
  if (valueType !== "number") return wrap;
  wrap.append(
    number("valueMin", "Minimum", a?.valueMin),
    number("valueMax", "Maximum", a?.valueMax),
    number("valueStep", "Step", a?.valueStep)
  );
  const why = document.createElement("p");
  why.className = "meta hint";
  why.textContent = "Reach Home Assistant only while the attribute is writable.";
  wrap.append(why);
  return wrap;
}

// Redraws the unit beside a class it has to fit. What was typed is carried
// over rather than cleared: a unit that fits both classes should survive the
// change, and one that fits neither is better shown than dropped.
function redrawUnit(fields, deviceClass) {
  const box = fields.querySelector('[data-field="unit"]');
  const typed = box.querySelector('[name="unit"]');
  box.replaceWith(unitField(typed ? typed.value : "", deviceClass));
}

// One person's own settings. The switch here is above everything else: off,
// none of their entities exist, whatever their attributes say.
function openPersonEditor(person, row) {
  openDrawer(
    row,
    "Turning publishing off takes every entity of theirs out of Home Assistant, including the ones standing in for values they never set.",
    (fields) => fields.append(
      text("displayName", "Display name", person.displayName ?? "", "shown as the device name"),
      switchField("exposed", "Publish attributes to Home Assistant", { value: person.exposed })
    ),
    () => {
      editingPerson = person;
      return savePerson("drawer-fields");
    }
  );
}

async function savePerson(rootID = "person-fields") {
  const person = editingPerson;
  if (!person) return;
  const form = readFields(rootID);
  const exposed = form.exposed === true;
  try {
    await gql(
      `mutation($id: ID!, $input: UpdateUserInput!) {
         updateUser(id: $id, input: $input) { id }
       }`,
      {
        id: person.id,
        input: { displayName: form.displayName, exposed },
      }
    );
    toast(exposed
      ? "Published. Their entities are on their way to Home Assistant."
      : "Not published. Their entities have been taken out of Home Assistant.");
    await load();
  } catch (e) {
    toast(e.message, true);
  }
}

// What one person differs on. The value itself has the control in its row,
// and everything else is the attribute's business.
function openValueEditor(v, row) {
  openDrawer(
    row,
    "Default means following the attribute, which is what almost every copy should do.",
    (fields) => fields.append(
      flagField("exposed", "Published to HA", v.exposed,
        v.attr.exposed === null ? true : v.attr.exposed, "follows the attribute"),
      flagField("writable", "Writable from HA", v.writable,
        v.attr.writable === null ? false : v.attr.writable, "follows the attribute")
    ),
    () => {
      editingValue = v;
      return saveValueRules("drawer-fields");
    }
  );
}

function openGive(a) {
  giving = a;
  document.getElementById("give-title").textContent = `Give out ${a.name}`;
  const body = document.getElementById("give-fields");
  body.replaceChildren();
  const taken = values.filter((x) => x.attribute.id === a.id).map((x) => x.userID);
  body.append(
    startingValue(a),
    peoplePicker("Who gets it", [], taken)
  );
  document.getElementById("give").showModal();
}

// The value everybody starts at. With a default there is something to follow,
// so leaving it empty is the normal answer and says so; without one there is
// nothing to publish until somebody types a value, so it is required.
function startingValue(a) {
  const field = text("value", "Starting value", "",
    a.valueType === "time" ? "21:00:00" : "");
  return withHint(field, hasDefault(a)
    ? `leave empty to follow the default (${a.defaultValue})`
    : "required: this attribute has no default to fall back on");
}

// Gives one person one attribute, from their own screen. The other direction
// — one attribute to several people — is the button on the attribute itself.
function openGiveTo(userID) {
  givingTo = userID;
  const mine = new Set(rowsFor(userID).map((v) => v.attr.id));
  const spare = attributes.filter((a) => !mine.has(a.id));
  document.getElementById("give-title").textContent = `Give ${personName(userID)} an attribute`;
  const body = document.getElementById("give-fields");
  body.replaceChildren();
  if (!spare.length) {
    const p = document.createElement("p");
    p.className = "empty";
    p.textContent = "They already have every attribute there is.";
    body.append(p);
    document.getElementById("give").showModal();
    return;
  }
  const picked = spare[0];
  const chooser = select("attributeID", "Which attribute",
    spare.map((a) => [a.id, a.displayName || titleCase(a.name)]), picked.id);
  const value = document.createElement("div");
  value.append(startingValue(picked));
  // The hint and the placeholder belong to the attribute chosen, so they
  // follow the chooser rather than freezing on whatever was first.
  chooser.querySelector("select").addEventListener("change", (e) => {
    const a = spare.find((x) => x.id === e.target.value);
    if (a) value.replaceChildren(startingValue(a));
  });
  body.append(chooser, value);
  document.getElementById("give").showModal();
}

// Settings slide out of the row they belong to. A dialog covers the thing
// being changed and says nothing about where it sits; a drawer leaves the
// row, its tags and its neighbours in view the whole time.
//
// Only one is open at a time, so the fields inside can carry a fixed id and
// the save functions can read them the way they read a dialog's.
function closeDrawers() {
  for (const open of document.querySelectorAll(".drawer")) {
    open.closest(".row")?.classList.remove("open");
    open.remove();
  }
}

function openDrawer(row, note, fill, onSave) {
  const alreadyHere = row.querySelector(".drawer");
  closeDrawers();
  if (alreadyHere) return; // pressing settings again puts it away

  const panel = document.createElement("div");
  panel.className = "drawer";

  const fields = document.createElement("div");
  fields.className = "grid";
  fields.id = "drawer-fields";
  if (note) {
    const p = document.createElement("p");
    p.className = "meta wide";
    p.textContent = note;
    fields.append(p);
  }
  fill(fields);

  const menu = document.createElement("div");
  menu.className = "drawer-menu";
  menu.append(
    button("Cancel", () => closeDrawers(), "ghost"),
    // The fields are read inside onSave, so the drawer has to still be
    // standing when it runs: closing first saved nothing and said "Saved".
    button("Save", async () => {
      await onSave();
      closeDrawers();
    })
  );

  panel.append(fields, menu);
  row.append(panel);
  row.classList.add("open");
  panel.querySelector("input, select")?.focus();
}

function readFields(rootID) {
  const out = {};
  for (const el of document.querySelectorAll(`#${rootID} input, #${rootID} select`)) {
    if (el.name === "person") continue; // read separately, several at a time
    if (el.type === "checkbox") {
      // A switch says yes or no by being on or off; its value attribute is
      // the string "on" either way.
      out[el.name] = el.checked;
      continue;
    }
    const raw = el.value.trim();
    if (el.type === "number") {
      out[el.name] = raw === "" ? null : Number(raw);
    } else if (el.name === "exposed" || el.name === "writable") {
      out[el.name] = raw === "" ? null : raw === "true";
    } else {
      out[el.name] = raw;
    }
  }
  return out;
}

const TEXTISH = ["displayName", "icon", "unit", "entitySlug", "deviceClass", "stateClass"];
const NUMBERISH = ["valueMin", "valueMax", "valueStep"];

function cleared(key) {
  return `clear${key[0].toUpperCase()}${key.slice(1)}`;
}

async function saveAttribute(rootID = "editor-fields") {
  const form = readFields(rootID);
  const type = editingAttribute ? editingAttribute.valueType : form.valueType;
  const defaultValue = form.defaultValue === "" ? null : typedValue(type, form.defaultValue);
  const settings = {};
  for (const key of TEXTISH) if (form[key]) settings[key] = form[key];
  // A bound the form did not draw at all is not a bound somebody cleared:
  // only a number has them, and the other types never show the fields.
  for (const key of NUMBERISH) {
    if (form[key] !== null && form[key] !== undefined) settings[key] = form[key];
  }
  for (const key of ["exposed", "writable"]) if (form[key] !== null) settings[key] = form[key];

  try {
    if (editingAttribute) {
      // A field left blank is cleared rather than left behind: the editor
      // showed what was there, so an emptied field is a decision.
      const input = { ...settings };
      for (const key of TEXTISH) if (!form[key]) input[cleared(key)] = true;
      for (const key of [...NUMBERISH, "exposed", "writable"]) {
        if (form[key] === null) input[cleared(key)] = true;
      }
      // Emptied on purpose: the default goes, and with it the entities of
      // everybody who was only following it.
      await gql(
        `mutation($id: ID!, $input: UpdateAttributeInput!, $default: Any, $clear: Boolean) {
           updateAttribute(id: $id, input: $input, defaultValue: $default, clearDefaultValue: $clear) { id }
         }`,
        {
          id: editingAttribute.id,
          input,
          default: defaultValue,
          clear: defaultValue === null,
        }
      );
      toast("Saved for everybody holding it");
    } else {
      if (!form.name) { toast("An attribute needs a name", true); return; }
      if (!/^[a-z0-9_]+$/.test(form.name)) {
        toast("A name is lowercase letters, digits and underscores only, like sleep_time", true);
        return;
      }
      if (form.name.length > NAME_LIMIT) {
        toast(`A name is at most ${NAME_LIMIT} characters`, true);
        return;
      }
      const userIDs = pickedPeople(document.getElementById(rootID));
      const created = await gql(
        `mutation($input: CreateAttributeInput!, $default: Any) {
           createAttribute(input: $input, defaultValue: $default) { id }
         }`,
        {
          input: { ...settings, name: form.name, valueType: form.valueType },
          default: defaultValue,
        }
      );
      if (!userIDs.length) {
        toast(defaultValue === null
          ? "Created. Nobody has it yet."
          : "Created. Everybody gets it, with the default.");
      } else {
        await gql(
          `mutation($input: AssignAttributeInput!) {
             assignAttribute(input: $input) { id }
           }`,
          {
            input: {
              attributeID: created.createAttribute.id,
              userIDs,
              value: initialValue(form.valueType, form.value),
            },
          }
        );
        toast(userIDs.length > 1 ? `Created and given to ${userIDs.length} people` : "Created and given out");
      }
    }
    await load();
  } catch (e) {
    toast(e.message, true);
  }
}

async function saveValueRules(rootID = "value-fields") {
  const v = editingValue;
  if (!v) return;
  const form = readFields(rootID);
  const input = {};
  for (const key of ["exposed", "writable"]) {
    if (form[key] === null) input[cleared(key)] = true;
    else input[key] = form[key];
  }
  try {
    await gql(
      `mutation($id: ID!, $input: UpdateAttributeValueInput!) {
         updateAttributeValue(id: $id, input: $input) { id }
       }`,
      { id: v.id, input }
    );
    toast("Saved");
    await load();
  } catch (e) {
    toast(e.message, true);
  }
}

async function giveToPeople() {
  const a = giving;
  if (!a) return;
  const form = readFields("give-fields");
  const userIDs = pickedPeople(document.getElementById("give-fields"));
  if (!userIDs.length) { toast("Pick at least one person", true); return; }
  await give(a, userIDs, form.value);
}

// One attribute, picked on this person's own screen.
async function giveOneTo() {
  const userID = givingTo;
  if (!userID) return;
  const form = readFields("give-fields");
  const a = attributes.find((x) => x.id === form.attributeID);
  if (!a) return;
  await give(a, [userID], form.value);
}

// give is the one write behind both: an attribute, the people getting it,
// and what they start at. An empty value hands them the attribute without an
// answer of their own, which is what following the default means.
async function give(a, userIDs, typed) {
  const raw = (typed ?? "").trim();
  if (!raw && !hasDefault(a)) {
    toast(`${a.name} has no default, so a starting value is needed`, true);
    return;
  }
  try {
    const data = await gql(
      `mutation($input: AssignAttributeInput!) {
         assignAttribute(input: $input) { userID }
       }`,
      {
        input: {
          attributeID: a.id,
          userIDs,
          value: raw ? initialValue(a.valueType, raw) : null,
        },
      }
    );
    toast(`Given to ${data.assignAttribute.map((x) => personName(x.userID)).join(", ")}`);
    await load();
  } catch (e) {
    toast(e.message, true);
  }
}

// A new value needs a shape the attribute accepts straight away: the server
// refuses a mismatch, and refusing here first says so in fewer steps.
function initialValue(type, raw) {
  switch (type) {
    case "bool": return raw === "true" || raw === "1" || raw === "yes";
    case "number": return raw === "" ? 0 : Number(raw);
    default: return raw;
  }
}

// The same, for a field that may legitimately be empty: a blank default is
// no default, and "0" has to stay a number rather than become one by luck.
function typedValue(type, raw) {
  if (raw === "" || raw === null || raw === undefined) return null;
  switch (type) {
    case "bool": return raw === "true";
    case "number": return Number(raw);
    default: return raw;
  }
}

// ---- wiring ----------------------------------------------------------------


document.getElementById("view-values").addEventListener("click", () => {
  view = "values";
  render();
});

document.getElementById("view-attributes").addEventListener("click", () => {
  view = "attributes";
  render();
});

document.getElementById("view-people").addEventListener("click", () => {
  view = "people";
  render();
});

document.getElementById("editor").addEventListener("close", (e) => {
  if (e.target.returnValue === "save") saveAttribute();
  editingAttribute = null;
});

document.getElementById("give").addEventListener("close", (e) => {
  if (e.target.returnValue === "give") {
    if (giving) giveToPeople();
    else if (givingTo) giveOneTo();
  }
  giving = null;
  givingTo = null;
});

document.getElementById("sync").addEventListener("click", async (e) => {
  e.target.disabled = true;
  try {
    const data = await gql(`mutation { syncUsers { users republished } }`);
    toast(`${data.syncUsers.users} people, ${data.syncUsers.republished ? "republished" : "nothing republished"}`);
    await load();
  } catch (err) {
    toast(err.message, true);
  } finally {
    e.target.disabled = false;
  }
});

loadVocabularies().then(load).catch((e) => toast(e.message, true));
