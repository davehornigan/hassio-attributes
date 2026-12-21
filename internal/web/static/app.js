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

const TYPES = ["bool", "number", "string", "time", "date", "datetime", "json"];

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
  // An object goes out as a plain sensor with a placeholder state.
  json: [],
};

// Why a type has nothing to offer, in the words of the thing doing the
// refusing — "none available" on its own reads like a bug.
const NO_CLASS_BECAUSE = {
  string: "A string is published as plain text, and only an enum sensor takes a class.",
  json: "An object is published as a plain sensor, which takes no device class.",
};

let people = [];
let attributes = [];
let values = [];
let deviceClasses = [];
let stateClasses = [];
let current = null; // null means everybody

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
    users(first: 100) { edges { node { id externalID displayName slug } } }
    attributes(first: 200) {
      edges { node {
        id name displayName valueType icon unit deviceClass stateClass
        entitySlug exposed writable valueMin valueMax valueStep
      } }
    }
    attributeValues(first: 500) {
      edges { node {
        id userID value exposed writable effectiveExposed effectiveWritable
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
  renderPeople();
  renderList();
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
  const all = button(`Everyone (${values.length})`, () => { current = null; renderPeople(); renderList(); });
  all.setAttribute("aria-current", current === null);
  nav.append(all);

  for (const p of people) {
    const mine = values.filter((v) => v.userID === p.externalID).length;
    const b = button(`${p.displayName || p.slug || p.externalID} (${mine})`, () => {
      current = p.externalID;
      renderPeople();
      renderList();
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

function renderList() {
  const list = document.getElementById("list");
  list.replaceChildren();

  const rows = values
    .filter((v) => current === null || v.userID === current)
    .sort((a, b) => (a.userID + a.attr.name).localeCompare(b.userID + b.attr.name));

  if (!rows.length) {
    const p = document.createElement("p");
    p.className = "empty";
    p.textContent = "Nothing here yet. Create the first attribute.";
    list.append(p);
  }

  for (const v of rows) list.append(renderRow(v));
  renderUnassigned(list);
}

// An attribute nobody holds publishes nothing and would otherwise be
// invisible: created once and then lost, with the name still taken.
function renderUnassigned(list) {
  const held = new Set(values.map((v) => v.attribute.id));
  const spare = attributes.filter((a) => !held.has(a.id));
  if (!spare.length) return;

  const head = document.createElement("h2");
  head.className = "section";
  head.textContent = "Nobody has these yet";
  list.append(head);

  for (const a of spare) {
    const row = document.createElement("div");
    row.className = "row faded";
    const left = document.createElement("div");
    const name = document.createElement("div");
    name.className = "name";
    name.append(iconImg(a.icon), document.createTextNode(a.displayName || titleCase(a.name)));
    const meta = document.createElement("div");
    meta.className = "meta";
    meta.append(tag(a.valueType), textSpan(a.name));
    meta.append(button("settings", () => openAttributeEditor(a), "link"));
    meta.append(button("delete attribute", () => deleteAttribute(a), "link danger"));
    left.append(name, meta);
    const right = document.createElement("div");
    right.className = "control";
    right.append(button("Give to…", () => openGive(a)));
    row.append(left, right);
    list.append(row);
  }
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

  const meta = document.createElement("div");
  meta.className = "meta";
  if (current === null) meta.append(tag(personName(v.userID)));
  meta.append(tag(a.valueType));
  if (!v.effectiveExposed) meta.append(tag("hidden"));
  if (v.effectiveWritable) meta.append(tag("writable"));
  if (v.exposed !== null || v.writable !== null) meta.append(tag("own rules"));
  meta.append(textSpan(a.name));

  meta.append(button("settings", () => openAttributeEditor(a), "link"));
  meta.append(button("this person", () => openValueEditor(v), "link"));
  // Two deletions, named after what they delete. One ends this person's
  // entity; the other ends the attribute for everybody. A single "remove"
  // covering both would be read as whichever one the reader had in mind.
  meta.append(button("delete value", () => deleteValue(v), "link"));
  meta.append(button("delete attribute", () => deleteAttribute(a), "link danger"));

  left.append(name, meta);
  row.append(left, control(v));
  return row;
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
  return `https://api.iconify.design/mdi/${encodeURIComponent(name)}.svg?color=%23888888`;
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
    } catch (e) {
      toast(e.message, true);
      // The server refused, so the row still holds the old value: redraw
      // rather than leave the control showing something that was not saved.
      renderList();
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
    case "json": {
      const span = document.createElement("span");
      span.className = "meta";
      span.textContent = "object";
      box.append(span);
      return box;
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
    renderList();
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

// One person's value. The attribute, and everybody else's value of it, stay.
async function deleteValue(v) {
  const who = personName(v.userID);
  const what = v.attr.displayName || titleCase(v.attr.name);
  if (!confirm(`Delete ${who}'s value of "${what}"?\n\nTheir entity disappears from Home Assistant. The attribute stays, and so does everybody else's value of it.`)) return;
  try {
    await gql(`mutation($id: ID!) { unassignAttribute(id: $id) { id } }`, { id: v.id });
    toast(`Deleted ${who}'s value`);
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
  return select("stateClass", "state_class",
    [["", "none"], ...stateClasses.map((c) => [c, c])], value ?? "");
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

// Three states, not two: unset means nobody said, and such a row follows
// whatever the level above it says. Flattening that to a checkbox would write
// a decision nobody made.
function flagField(name, label, value) {
  return select(name, label, [["", "default"], ["true", "yes"], ["false", "no"]],
    value === null || value === undefined ? "" : String(value));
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
          `https://api.iconify.design/search?query=${encodeURIComponent(query)}&prefix=mdi&limit=36`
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
        // Offline, or the CDN is unreachable. The text field is the whole
        // feature without it, so say nothing and let it be typed.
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
let giving = null;

// The description, shared by everybody holding it.
function openAttributeEditor(a) {
  editingAttribute = a;
  const fields = document.getElementById("editor-fields");
  fields.replaceChildren();
  document.getElementById("editor-title").textContent = a ? a.name : "New attribute";

  const holders = a ? values.filter((v) => v.attribute.id === a.id).length : 0;
  const note = document.createElement("p");
  note.className = "meta wide";
  note.textContent = a
    ? holders
      ? `Held by ${holders} ${holders === 1 ? "person" : "people"}: a change here reaches all of them.`
      : "Nobody has this attribute yet."
    : "The attribute itself. Pick who gets it at the bottom.";
  fields.append(note);

  if (!a) {
    fields.append(
      text("name", "Attribute name", "", "sleep_time"),
      select("valueType", "Type", TYPES.map((t) => [t, t]), "bool")
    );
  }

  const type = a ? a.valueType : "bool";
  fields.append(
    text("displayName", "Display name", a?.displayName ?? "", "how Home Assistant shows it"),
    text("unit", "Unit", a?.unit ?? "", "₽"),
    deviceClassField(type, a?.deviceClass),
    stateClassField(a?.stateClass),
    text("entitySlug", "entity_id suffix", a?.entitySlug ?? ""),
    number("valueMin", "Minimum", a?.valueMin),
    number("valueMax", "Maximum", a?.valueMax),
    number("valueStep", "Step", a?.valueStep),
    flagField("exposed", "Published to HA", a ? a.exposed : null),
    flagField("writable", "Writable from HA", a ? a.writable : null)
  );
  fields.append(iconField(a?.icon));

  if (!a) {
    fields.append(
      text("value", "Starting value", "", "21:00:00"),
      peoplePicker("Who gets it", current === null ? [] : [current])
    );
  }

  // The type decides which device classes fit, so that field is redrawn when
  // the type changes rather than left offering the wrong vocabulary.
  const typePicker = fields.querySelector('select[name="valueType"]');
  if (typePicker) {
    typePicker.addEventListener("change", () => {
      fields.querySelector('[data-field="deviceClass"]')
        .replaceWith(deviceClassField(typePicker.value, ""));
    });
  }

  document.getElementById("editor").showModal();
}

// What one person differs on. The value itself has the control in its row,
// and everything else is the attribute's business.
function openValueEditor(v) {
  editingValue = v;
  const fields = document.getElementById("value-fields");
  fields.replaceChildren();
  document.getElementById("value-title").textContent = `${personName(v.userID)} — ${v.attr.name}`;

  const note = document.createElement("p");
  note.className = "meta wide";
  note.textContent = "Default means following the attribute, which is what almost every copy should do.";
  fields.append(note,
    flagField("exposed", "Published to HA", v.exposed),
    flagField("writable", "Writable from HA", v.writable));

  document.getElementById("value-editor").showModal();
}

function openGive(a) {
  giving = a;
  document.getElementById("give-title").textContent = `Give out ${a.name}`;
  const body = document.getElementById("give-fields");
  body.replaceChildren();
  const taken = values.filter((x) => x.attribute.id === a.id).map((x) => x.userID);
  body.append(
    text("value", "Starting value", "", a.valueType === "time" ? "21:00:00" : ""),
    peoplePicker("Who gets it", [], taken)
  );
  document.getElementById("give").showModal();
}

function readFields(rootID) {
  const out = {};
  for (const el of document.querySelectorAll(`#${rootID} input, #${rootID} select`)) {
    if (el.name === "person") continue; // read separately, several at a time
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

async function saveAttribute() {
  const form = readFields("editor-fields");
  const settings = {};
  for (const key of TEXTISH) if (form[key]) settings[key] = form[key];
  for (const key of NUMBERISH) if (form[key] !== null) settings[key] = form[key];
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
      await gql(
        `mutation($id: ID!, $input: UpdateAttributeInput!) {
           updateAttribute(id: $id, input: $input) { id }
         }`,
        { id: editingAttribute.id, input }
      );
      toast("Saved for everybody holding it");
    } else {
      if (!form.name) { toast("An attribute needs a name", true); return; }
      const userIDs = pickedPeople(document.getElementById("editor-fields"));
      const created = await gql(
        `mutation($input: CreateAttributeInput!) {
           createAttribute(input: $input) { id }
         }`,
        { input: { ...settings, name: form.name, valueType: form.valueType } }
      );
      if (!userIDs.length) {
        toast("Created. Nobody has it yet.");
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

async function saveValueRules() {
  const v = editingValue;
  if (!v) return;
  const form = readFields("value-fields");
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
  try {
    const data = await gql(
      `mutation($input: AssignAttributeInput!) {
         assignAttribute(input: $input) { userID }
       }`,
      { input: { attributeID: a.id, userIDs, value: initialValue(a.valueType, form.value) } }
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
    case "json": return {};
    default: return raw;
  }
}

// ---- wiring ----------------------------------------------------------------

document.getElementById("add").addEventListener("click", () => openAttributeEditor(null));

document.getElementById("editor").addEventListener("close", (e) => {
  if (e.target.returnValue === "save") saveAttribute();
  editingAttribute = null;
});

document.getElementById("value-editor").addEventListener("close", (e) => {
  if (e.target.returnValue === "save") saveValueRules();
  editingValue = null;
});

document.getElementById("give").addEventListener("close", (e) => {
  if (e.target.returnValue === "give") giveToPeople();
  giving = null;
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
