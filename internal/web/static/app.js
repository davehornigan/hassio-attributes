"use strict";

// One screen over the GraphQL endpoint. Every write goes through a typed
// mutator, the same ones Home Assistant's scripts use: there is no second
// road into a value, and this page does not get an exception.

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

let people = [];
let attributes = [];
let current = null; // null means everybody

async function gql(query, variables = {}) {
  const res = await fetch(QUERY, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ query, variables }),
  });
  const body = await res.json();
  if (body.errors && body.errors.length) {
    // The server's wording is the useful part: "attribute is bool, got
    // int64" says more than anything this page could invent.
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
    users(first: 100) { edges { node { id externalID displayName slug syncedAt } } }
    attributes(first: 500) {
      edges { node {
        id userID attributeName displayName valueType value exposed writable
        icon unit deviceClass stateClass entitySlug valueMin valueMax valueStep
      } }
    }
  }`);
  people = data.users.edges.map((e) => e.node);
  attributes = data.attributes.edges.map((e) => e.node);
  renderPeople();
  renderList();
}

function renderPeople() {
  const nav = document.getElementById("people");
  nav.replaceChildren();
  const all = button(`Everyone (${attributes.length})`, () => { current = null; renderPeople(); renderList(); });
  all.setAttribute("aria-current", current === null);
  nav.append(all);

  for (const p of people) {
    const mine = attributes.filter((a) => a.userID === p.externalID).length;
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

  const rows = attributes
    .filter((a) => current === null || a.userID === current)
    .sort((a, b) =>
      (a.userID + a.attributeName).localeCompare(b.userID + b.attributeName)
    );

  if (!rows.length) {
    const p = document.createElement("p");
    p.className = "empty";
    p.textContent = "Nothing here yet. Create the first attribute.";
    list.append(p);
    return;
  }

  for (const a of rows) list.append(renderRow(a));
}

function renderRow(a) {
  const row = document.createElement("div");
  row.className = "row";
  // exposed is nullable, and null means nobody said: the default is on.
  const exposed = a.exposed === null ? true : a.exposed;
  if (!exposed) row.classList.add("hidden-entity");

  const left = document.createElement("div");
  const name = document.createElement("div");
  name.className = "name";
  name.textContent = a.displayName || titleCase(a.attributeName);
  const meta = document.createElement("div");
  meta.className = "meta";

  if (current === null) meta.append(tag(personName(a.userID)));
  meta.append(tag(a.valueType));
  if (!exposed) meta.append(tag("hidden"));
  if (a.writable) meta.append(tag("writable"));
  const raw = document.createElement("span");
  raw.textContent = a.attributeName;
  meta.append(raw);

  meta.append(button("settings", () => openEditor(a), "link"));
  meta.append(button("copy", () => openCopier(a), "link"));
  meta.append(button("delete", () => remove(a), "link"));

  left.append(name, meta);
  row.append(left, control(a));
  return row;
}

function tag(text) {
  const s = document.createElement("span");
  s.className = "tag";
  s.textContent = text;
  return s;
}

// control builds the editor the type deserves: a switch for a flag, a clock
// for a time. A text box for everything would be fewer lines and worse.
//
// Nothing here writes on its own. A control that saved as it was touched sent
// every step on the way to the value meant: a number scrolled from 30 to 300
// wrote 30 first, and a digit typed by mistake was in Home Assistant before
// it could be taken back. The Save button appears once something changed and
// goes away once it is written.
function control(a) {
  const box = document.createElement("div");
  box.className = "control";

  const save = button("Save", () => commit(), "save");
  save.hidden = true;
  const touched = () => { save.hidden = false; };

  // read is filled in by whichever control the type gets below.
  let read = () => a.value;

  const commit = async () => {
    const m = MUTATOR[a.valueType];
    if (!m) {
      toast(`A ${a.valueType} value cannot be edited here`, true);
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
        `mutation($u: String!, $n: String!, $v: ${argType(a.valueType)}!) {
           ${m.name}(input: {userID: $u, attributeName: $n, ${m.arg}: $v}) { value }
         }`,
        { u: a.userID, n: a.attributeName, v: value }
      );
      a.value = data[m.name].value;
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

  switch (a.valueType) {
    case "bool": {
      const label = document.createElement("label");
      label.className = "switch";
      const input = document.createElement("input");
      input.type = "checkbox";
      input.checked = a.value === true;
      input.addEventListener("change", touched);
      read = () => input.checked;
      const slider = document.createElement("span");
      slider.className = "slider";
      label.append(input, slider);
      box.append(label);
      break;
    }
    case "number": {
      const input = numberInput(a);
      read = () => (input.value === "" ? null : Number(input.value));
      input.addEventListener("input", touched);
      onEnter(input);
      box.append(
        button("−", () => adjust(a, -step(a)), "ghost"),
        input,
        button("+", () => adjust(a, step(a)), "ghost")
      );
      break;
    }
    case "time":
    case "date":
    case "datetime": {
      const input = document.createElement("input");
      input.type = a.valueType === "time" ? "time"
        : a.valueType === "date" ? "date" : "datetime-local";
      if (a.valueType === "time") input.step = 1;
      input.value = forInput(a);
      read = () => (input.value ? fromInput(a, input.value) : null);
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
      input.value = a.value ?? "";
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

function numberInput(a) {
  const input = document.createElement("input");
  input.type = "number";
  input.value = a.value ?? 0;
  if (a.valueStep != null) input.step = a.valueStep;
  if (a.valueMin != null) input.min = a.valueMin;
  if (a.valueMax != null) input.max = a.valueMax;
  return input;
}

function step(a) {
  return a.valueStep || 1;
}

// adjust, not set: two people pressing + at the same moment must both count,
// and the server settles that under a row lock. It writes straight away on
// purpose, unlike the field beside it — "add five" is a whole instruction,
// while a half-typed number is not, and holding it back would mean sending
// the sum this page worked out instead of the one the row really holds.
async function adjust(a, delta) {
  try {
    const data = await gql(
      `mutation($u: String!, $n: String!, $d: Float!) {
         adjustNumberAttribute(input: {userID: $u, attributeName: $n, delta: $d}) { value }
       }`,
      { u: a.userID, n: a.attributeName, d: delta }
    );
    a.value = data.adjustNumberAttribute.value;
    renderList();
    toast(`${delta > 0 ? "+" : ""}${delta} → ${a.value}`);
  } catch (e) {
    toast(e.message, true);
  }
}

// A datetime is stored as a UTC moment; the browser's picker speaks local
// time. Convert at the edge, in both directions, or an hour goes missing.
function forInput(a) {
  if (!a.value) return "";
  if (a.valueType !== "datetime") return a.value;
  const d = new Date(a.value);
  const pad = (n) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}T${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

function fromInput(a, raw) {
  if (a.valueType !== "datetime") return raw;
  return new Date(raw).toISOString();
}

async function remove(a) {
  const label = `${personName(a.userID)} — ${a.displayName || titleCase(a.attributeName)}`;
  if (!confirm(`Delete "${label}"?\n\nThe entity disappears from Home Assistant and the value is lost.`)) return;
  try {
    await gql(`mutation($id: ID!) { deleteAttribute(id: $id) { id } }`, { id: a.id });
    toast("Deleted");
    await load();
  } catch (e) {
    toast(e.message, true);
  }
}

// ---- editor ----------------------------------------------------------------

let editing = null;

function openEditor(a) {
  editing = a;
  const fields = document.getElementById("editor-fields");
  fields.replaceChildren();
  document.getElementById("editor-title").textContent = a
    ? `${personName(a.userID)} — ${a.attributeName}`
    : "New attribute";

  if (!a) {
    fields.append(
      peoplePicker("Who gets it", current === null ? [] : [current]),
      text("attributeName", "Attribute name", "", "sleep_time"),
      select("valueType", "Type", TYPES.map((t) => [t, t])),
      text("value", "Initial value", "", "21:00:00")
    );
  }

  fields.append(
    text("displayName", "Display name", a?.displayName ?? "", "how Home Assistant shows it"),
    text("icon", "Icon", a?.icon ?? "", "mdi:bed-clock"),
    text("unit", "Unit", a?.unit ?? "", "₽"),
    text("deviceClass", "device_class", a?.deviceClass ?? ""),
    text("stateClass", "state_class", a?.stateClass ?? ""),
    text("entitySlug", "entity_id suffix", a?.entitySlug ?? ""),
    number("valueMin", "Minimum", a?.valueMin),
    number("valueMax", "Maximum", a?.valueMax),
    number("valueStep", "Step", a?.valueStep),
    flags(a)
  );

  document.getElementById("editor").showModal();
}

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

function select(name, label, options) {
  const l = document.createElement("label");
  l.textContent = label;
  const s = document.createElement("select");
  s.name = name;
  for (const [value, caption] of options) {
    const o = document.createElement("option");
    o.value = value;
    o.textContent = caption;
    s.append(o);
  }
  l.append(s);
  return l;
}

// Three states, not two: unset means nobody said, and such an attribute
// follows whatever the default is. Flattening that to a checkbox would write
// a decision nobody made.
function flags(a) {
  const wrap = document.createElement("div");
  wrap.className = "pair";
  for (const [name, label] of [["exposed", "Published to HA"], ["writable", "Writable from HA"]]) {
    const value = a ? a[name] : null;
    wrap.append(
      select(name, label, [
        ["", "default"],
        ["true", "yes"],
        ["false", "no"],
      ])
    );
    const s = wrap.querySelector(`select[name="${name}"]`);
    s.value = value === null || value === undefined ? "" : String(value);
  }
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

// ---- copying ---------------------------------------------------------------

let copying = null;

function openCopier(a) {
  copying = a;
  document.getElementById("copier-title").textContent =
    `Copy ${a.displayName || titleCase(a.attributeName)}`;
  const body = document.getElementById("copier-fields");
  body.replaceChildren();

  const note = document.createElement("p");
  note.className = "meta";
  note.textContent = `From ${personName(a.userID)}, with its settings and its current value.`;
  // People who already have an attribute by this name cannot get a second
  // one, so they are not offered: the server would refuse the whole copy.
  const taken = attributes
    .filter((x) => x.attributeName === a.attributeName)
    .map((x) => x.userID);
  body.append(note, peoplePicker("Copy to", [], taken));

  document.getElementById("copier").showModal();
}

async function copyToPeople() {
  const a = copying;
  if (!a) return;
  const userIDs = pickedPeople(document.getElementById("copier-fields"));
  if (!userIDs.length) {
    toast("Pick at least one person", true);
    return;
  }
  try {
    const data = await gql(
      `mutation($id: ID!, $userIDs: [String!]!) {
         copyAttributeToUsers(id: $id, userIDs: $userIDs) { id userID }
       }`,
      { id: a.id, userIDs }
    );
    const made = data.copyAttributeToUsers.map((x) => personName(x.userID));
    toast(`Copied to ${made.join(", ")}`);
    await load();
  } catch (e) {
    toast(e.message, true);
  }
}

function readEditor() {
  const out = {};
  for (const el of document.querySelectorAll("#editor-fields input, #editor-fields select")) {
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

async function save() {
  const form = readEditor();
  const settings = {};
  for (const key of ["displayName", "icon", "unit", "deviceClass", "stateClass", "entitySlug"]) {
    if (form[key] !== "") settings[key] = form[key];
  }
  for (const key of ["valueMin", "valueMax", "valueStep"]) {
    if (form[key] !== null) settings[key] = form[key];
  }
  for (const key of ["exposed", "writable"]) {
    if (form[key] !== null) settings[key] = form[key];
  }

  try {
    if (editing) {
      await gql(
        `mutation($id: ID!, $input: UpdateAttributeInput!) {
           updateAttribute(id: $id, input: $input) { id }
         }`,
        { id: editing.id, input: settings }
      );
      toast("Settings saved");
    } else {
      if (!form.attributeName) { toast("An attribute needs a name", true); return; }
      const userIDs = pickedPeople(document.getElementById("editor-fields"));
      if (!userIDs.length) { toast("Pick at least one person", true); return; }
      // The same mutation for one person as for ten: the server writes them
      // in one transaction, so a name already taken by the third person
      // leaves the first two uncreated rather than half a set to clean up.
      const data = await gql(
        `mutation($input: CreateAttributeForUsersInput!, $value: Any!) {
           createAttributeForUsers(input: $input, value: $value) { id }
         }`,
        {
          input: { ...settings, userIDs, attributeName: form.attributeName, valueType: form.valueType },
          value: initialValue(form.valueType, form.value),
        }
      );
      toast(data.createAttributeForUsers.length > 1
        ? `Created for ${data.createAttributeForUsers.length} people`
        : "Created");
    }
    await load();
  } catch (e) {
    toast(e.message, true);
  }
}

// A new attribute needs a value of the right shape straight away: the server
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

document.getElementById("add").addEventListener("click", () => openEditor(null));

document.getElementById("editor").addEventListener("close", (e) => {
  if (e.target.returnValue === "save") save();
  editing = null;
});

document.getElementById("copier").addEventListener("close", (e) => {
  if (e.target.returnValue === "copy") copyToPeople();
  copying = null;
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

load().catch((e) => toast(e.message, true));
