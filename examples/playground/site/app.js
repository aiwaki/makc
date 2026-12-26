import { pointerRecorder } from "./record.js";

const $ = (selector) => document.querySelector(selector);
const icon = (name) => `<span class="icon i-${name}" aria-hidden="true"></span>`;
const escape = (value) => String(value ?? "").replace(/[&<>"']/g, (c) => ({
  "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;",
})[c]);

const catalog = {
  move: { title: "Move pointer", icon: "move", defaults: { x: 120, y: 80, relative: false } },
  mouse: { title: "Mouse button", icon: "mouse", defaults: { button: "left", action: "click" } },
  key: { title: "Keyboard key", icon: "keyboard", defaults: { key: "enter", action: "tap" } },
  pause: { title: "Pause", icon: "timer", defaults: { delayMs: 180 } },
  text: { title: "Type text", icon: "type", defaults: { text: "hello" } },
  scroll: { title: "Scroll", icon: "arrow-down-up", defaults: { axis: "vertical", delta: 120 } },
};
const example = [
  { kind: "move", x: 140, y: 90, relative: false },
  { kind: "move", x: 320, y: 148, relative: false },
  { kind: "pause", delayMs: 180 },
  { kind: "mouse", button: "left", action: "click" },
  { kind: "move", x: 160, y: 105, relative: true },
  { kind: "key", key: "enter", action: "tap" },
];
const labels = {
  "absolute-move": "Absolute move", "relative-move": "Relative move", "mouse-buttons": "Mouse buttons",
  "vertical-wheel": "Vertical scroll", "horizontal-wheel": "Horizontal scroll", keys: "Keyboard keys",
  "scan-codes": "Scan codes", "unicode-text": "Unicode text",
};
const maxSteps = 64;
const maxScenarioBytes = 64 * 1024;
let steps = example.map((step) => ({ ...step }));
let fault = { mode: "partial", step: 3, accepted: 1 };
let engine = "loading";
let inspection = null;
let trace = null;
let problem = null;
let pending = true;
let activeTab = "plan";
let activeRun = 0;
let stopping = false;
let serial = 0;
let planID = 0;
let importID = 0;
let timer;

const worker = new Worker("./worker.js");
const recorder = pointerRecorder((samples) => {
  const id = ++serial;
  worker.postMessage({ type: "record", id, payload: samples });
  return id;
}, (doc) => {
  applyImport(doc);
  $("#file-status").textContent = "Pointer take loaded";
});
worker.addEventListener("message", ({ data }) => {
  if (data.type === "ready") {
    showRelease(data.version);
    setEngine("ready", "WASM ready");
    schedulePlan(0);
  } else if (data.type === "engine-error") {
    engineFailed(data.message);
  } else if (data.type === "result") {
    let result;
    try { result = JSON.parse(data.data); }
    catch { engineFailed("Invalid response from the simulation engine."); return; }
    if (recorder.receive(data.id, result)) return;
    if (data.id === activeRun) {
      activeRun = 0;
      stopping = false;
      problem = result.problem ?? null;
      trace = result.trace ?? null;
      renderInspector();
      setControls();
    } else if (data.id === importID) {
      importID = 0;
      try {
        if (!result.document) throw new Error(result.problem?.message ?? "Could not read the scenario.");
        applyImport(result.document);
      } catch (error) {
        $("#file-status").textContent = `Import failed: ${error.message}`;
        setControls();
      }
    } else if (data.id === planID) {
      pending = false;
      inspection = result.inspection ?? null;
      problem = result.problem ?? null;
      renderInspector();
      setControls();
    }
  }
});
worker.addEventListener("error", () => engineFailed("Could not start the WebAssembly worker."));
worker.addEventListener("messageerror", () => engineFailed("Could not read the WebAssembly worker response."));

function showRelease(version) {
  if (typeof version !== "string" || !/^v\d+\.\d+\.\d+$/.test(version)) return;
  const project = "https://github.com/aiwaki/makc";
  const tag = `playground-${version}`;
  const link = $("#build-version");
  link.textContent = version;
  link.href = `${project}/releases/tag/${tag}`;
  $("#native-runner-link").href = `${project}/blob/${tag}/examples/playground/README.md#run-on-your-own-desktop`;
}

function setEngine(state, text) {
  engine = state;
  $("#engine-status").dataset.state = state;
  $("#engine-label").textContent = text;
}

function engineFailed(message) {
  recorder.abort();
  clearTimeout(timer);
  setEngine("error", "Engine unavailable");
  problem = { step: -1, message };
  activeRun = 0;
  importID = 0;
  pending = false;
  inspection = null;
  renderInspector();
  setControls();
}

function schedulePlan(delay = 65) {
  clearTimeout(timer);
  importID = 0;
  const id = planID = ++serial;
  pending = true;
  trace = null;
  if (engine === "ready") problem = null;
  setTab("plan");
  setControls();
  if (engine === "ready") {
    timer = setTimeout(() => worker.postMessage({ type: "plan", id, payload: { steps } }), delay);
  }
}

function selectField(label, field, value, options) {
  return `<label class="field"><span>${label}</span><select data-field="${field}">${options.map(([id, name]) =>
    `<option value="${id}"${value === id ? " selected" : ""}>${name}</option>`).join("")}</select></label>`;
}

function numberField(label, field, value, min, max) {
  return `<label class="field"><span>${label}</span><input data-field="${field}" type="number" step="1" inputmode="numeric" min="${min}" max="${max}" value="${escape(value)}"></label>`;
}

function textField(label, field, value, max) {
  return `<label class="field"><span>${label}</span><input data-field="${field}" type="text" autocomplete="off" spellcheck="false" maxlength="${max}" value="${escape(value)}"></label>`;
}

function fieldsFor(step) {
  switch (step.kind) {
    case "move":
      return selectField("Coordinates", "relative", String(step.relative), [["false", "Absolute"], ["true", "Relative"]])
        + numberField("X", "x", step.x, -10000, 10000) + numberField("Y", "y", step.y, -10000, 10000);
    case "mouse":
      return selectField("Button", "button", step.button, [["left", "Left"], ["right", "Right"], ["middle", "Middle"], ["x1", "X1"], ["x2", "X2"], ["side", "Side"]])
        + selectField("Action", "action", step.action, [["click", "Click"], ["down", "Press"], ["up", "Release"]]);
    case "key":
      return textField("Key", "key", step.key, 32)
        + selectField("Action", "action", step.action, [["tap", "Tap"], ["down", "Press"], ["up", "Release"]]);
    case "pause": return numberField("Milliseconds", "delayMs", step.delayMs, 0, 5000);
    case "text": return textField("Text", "text", step.text, 256);
    case "scroll":
      return selectField("Axis", "axis", step.axis, [["vertical", "Vertical"], ["horizontal", "Horizontal"]])
        + numberField("Delta", "delta", step.delta, -12000, 12000);
    default: return "";
  }
}

const formatIndex = (index) => String(index + 1).padStart(2, "0");

function renderSteps() {
  $("#step-count").textContent = steps.length;
  $("#steps").innerHTML = steps.length ? steps.map((step, index) => {
    const meta = catalog[step.kind];
    const layout = step.kind === "move" ? "move" : ["pause", "text"].includes(step.kind) ? "single" : "pair";
    return `<li class="step" data-index="${index}" data-kind="${step.kind}">
      <div class="step-index"><span class="step-glyph">${icon(meta.icon)}</span>${formatIndex(index)}</div>
      <div class="step-body">
        <div class="step-top"><h3>${meta.title}</h3><div class="step-actions">
          <button type="button" data-action="up" ${index === 0 ? 'data-limit="true"' : ""} title="Move up" aria-label="Move step ${index + 1} up">${icon("arrow-up")}</button>
          <button type="button" data-action="down" ${index === steps.length - 1 ? 'data-limit="true"' : ""} title="Move down" aria-label="Move step ${index + 1} down">${icon("arrow-down")}</button>
          <button type="button" data-action="remove" title="Remove step" aria-label="Remove step ${index + 1}">${icon("trash-2")}</button>
        </div></div><div class="step-fields" data-layout="${layout}">${fieldsFor(step)}</div>
      </div>
    </li>`;
  }).join("") : '<li class="step-empty">No steps</li>';
  setControls();
}

function setControls() {
  const busy = activeRun !== 0;
  const run = $("#run-button");
  run.disabled = busy ? stopping : engine !== "ready" || pending || importID !== 0 || !inspection || steps.length === 0;
  const runLabel = busy ? (stopping ? "Stopping…" : "Stop simulation") : "Run simulation";
  if (run.dataset.label !== runLabel) {
    run.innerHTML = `${icon(busy ? "square" : "play")}<span>${runLabel}</span>`;
    run.dataset.label = runLabel;
  }
  run.dataset.running = String(busy);
  for (const control of document.querySelectorAll("#steps input, #steps select, #steps button, #fault-modes button")) {
    control.disabled = busy || control.dataset.limit === "true";
  }
  $("#import-button").disabled = busy || engine !== "ready" || importID !== 0;
  $("#record-button").disabled = busy || engine !== "ready" || importID !== 0;
  $("#export-button").disabled = pending || importID !== 0 || !inspection;
  $("#reset-button").disabled = busy;
  $("#add-step").disabled = busy || steps.length >= maxSteps;
  const batch = selectedBatch();
  const noFault = fault.mode === "none" || !batch;
  $("#fault-step").disabled = busy || pending || noFault;
  $("#fault-count").disabled = busy || pending || noFault;
}

const batches = () => pending ? [] : inspection?.batches ?? [];
const selectedBatch = () => batches().find((batch) => batch.step === fault.step);
const activeFault = () => selectedBatch() ? fault : { mode: "none" };
const maxAccepted = (batch) => Math.max(0, batch.count - (fault.mode === "partial" ? 1 : 0));

function renderFault() {
  const list = batches();
  if (list.length && !selectedBatch()) fault.step = list[0].step;
  const select = $("#fault-step");
  select.innerHTML = list.length ? list.map((batch) =>
    `<option value="${batch.step}">${formatIndex(batch.step)} · ${catalog[steps[batch.step].kind].title}</option>`).join("")
    : '<option value="-1">No input steps</option>';
  select.value = String(list.length ? fault.step : -1);
  const count = $("#fault-count");
  const batch = selectedBatch();
  const max = batch ? maxAccepted(batch) : 0;
  count.max = String(max);
  if (batch) fault.accepted = Math.min(max, Math.max(0, fault.accepted));
  count.value = String(batch ? fault.accepted : 0);
  for (const button of $("#fault-modes").querySelectorAll("button")) {
    button.setAttribute("aria-pressed", String(button.dataset.mode === fault.mode));
  }
  $("#fault-fields").hidden = fault.mode === "none";
}

function duration(ns) {
  const ms = ns / 1e6;
  return ms >= 1000 ? `${Number((ms / 1000).toFixed(2))} s` : `${Number(ms.toFixed(2))} ms`;
}

function renderInspector() {
  const message = $("#problem");
  message.hidden = !problem;
  message.textContent = problem ? `${problem.step >= 0 ? `Step ${formatIndex(problem.step)}: ` : ""}${problem.message}` : "";
  for (const row of $("#steps").children) {
    row.dataset.invalid = String(!!problem && Number(row.dataset.index) === problem.step);
  }

  const plan = inspection?.plan;
  const traceVisible = activeTab === "trace" && trace;
  const metrics = traceVisible ? [
    [trace.attempts?.length ?? 0, "Batches attempted"], [trace.accepted, "Events accepted"], [trace.released, "Recovery releases"],
  ] : [
    [plan?.Steps.length ?? "–", "Steps"], [plan?.EventCount ?? "–", "Input events"],
    [plan ? duration(plan.PauseDuration) : "–", "Programmed pauses"],
  ];
  $("#metrics").innerHTML = metrics.map(([value, name]) => `<div class="metric"><strong>${value}</strong><span>${name}</span></div>`).join("");
  const requirements = plan?.Requirements ?? [];
  $("#requirements").innerHTML = requirements.length ? requirements
    .map((requirement) => `<li>${escape(labels[requirement] ?? requirement)}</li>`).join("")
    : `<li class="muted">${plan ? "No input operations" : "–"}</li>`;
  const warnings = plan?.Warnings ?? [];
  $("#warnings").innerHTML = warnings.length ? warnings.map((warning) =>
    `<div class="warning-row" data-warning="true">${icon("circle-alert")}<span>Step ${formatIndex(warning.StepIndex)} · ${escape(warning.Control)} · ${escape(warning.Kind.replaceAll("-", " "))}</span></div>`).join("")
    : plan ? `<div class="warning-row">${icon("circle-check")}<span>No unmatched controls</span></div>` : "";
  renderTrace();
  renderTimeline(plan, traceVisible);
  renderFault();
  paintChart();
}

function renderTimeline(plan, result) {
  const track = $("#timeline-track");
  // Edits can change the step list before the worker returns the new plan.
  track.inert = pending || activeRun !== 0;
  if (pending) return;
  $("#timeline").hidden = !plan?.Steps.length;
  if (!plan?.Steps.length) {
    track.replaceChildren();
    return;
  }
  const report = result?.report;
  $("#timeline-summary").textContent = report
    ? `${report.CompletedSteps}/${plan.Steps.length} complete · ${duration(report.Elapsed)} elapsed`
    : `${duration(plan.PauseDuration)} programmed`;
  let time = 0;
  track.innerHTML = plan.Steps.map((item, i) => {
    const meta = catalog[steps[i].kind];
    const start = duration(time);
    time += item.PauseDuration;
    const label = item.PauseDuration ? `+${duration(item.PauseDuration)}` : start;
    const state = !report ? "planned" : i === report.FailedStep ? "interrupted"
      : i < report.CompletedSteps ? "completed" : "skipped";
    const title = `Step ${formatIndex(i)}: ${meta.title} at ${start}, ${state}`;
    return `<button type="button" class="timeline-step" data-step="${i}" data-state="${state}"
      data-kind="${steps[i].kind}" title="${title}" aria-label="${title}">
      <span>${icon(state === "interrupted" ? "circle-alert" : meta.icon)}${formatIndex(i)}</span>
      <span class="mono">${label}</span></button>`;
  }).join("");
  const interrupted = track.querySelector('[data-state="interrupted"]');
  if (interrupted) track.scrollLeft = interrupted.offsetLeft - (track.clientWidth - interrupted.offsetWidth) / 2;
}

$("#timeline-track").addEventListener("click", (event) => {
  const button = event.target.closest("button[data-step]");
  if (!button) return;
  const row = $("#steps").children[Number(button.dataset.step)];
  row?.scrollIntoView({ block: "center" });
  row?.querySelector("input, select")?.focus({ preventScroll: true });
});

function renderTrace() {
  const box = $("#trace-content");
  if (!trace) {
    box.innerHTML = `<p class="empty-trace">${activeRun ? "Simulation running…" : "No simulation run yet"}</p>`;
    return;
  }
  const title = { completed: "Simulation completed", failed: "Simulated send failed", canceled: "Simulation canceled" }[trace.outcome] ?? "Simulation ended";
  const event = trace.report?.FailedEvent;
  const last = trace.failedStep >= 0 ? `Step ${formatIndex(trace.failedStep)}${event >= 0 ? ` · Event ${formatIndex(event)}` : ""}` : "";
  const attempts = (trace.attempts ?? []).map((attempt) => `<li class="attempt" data-recovery="${attempt.recovery}">
    <div class="attempt-header"><strong>${attempt.recovery ? "Recovery release" : `Step ${formatIndex(attempt.step)}`}</strong><span>${attempt.accepted}/${attempt.events.length} accepted</span></div>
    <ul class="attempt-events">${attempt.events.map((event, index) => `<li class="attempt-event" data-accepted="${index < attempt.accepted}">
      <span>${escape(event.label)}${event.state ? ` <span class="event-state">${escape(event.state)}</span>` : ""}</span>
      <span>${index < attempt.accepted ? "Accepted" : "Not sent"}</span>
    </li>`).join("")}</ul>${attempt.error ? `<p class="attempt-error">${escape(attempt.error)}</p>` : ""}</li>`).join("");
  box.innerHTML = `<div class="trace-banner" data-outcome="${escape(trace.outcome)}"><strong>${icon(trace.outcome === "completed" ? "circle-check" : "circle-alert")}${title}</strong><span>${last}</span></div>
    ${trace.releaseError ? `<p class="trace-note">Release error: ${escape(trace.releaseError)}</p>` : ""}
    ${trace.error && !attempts ? `<p class="trace-note">${escape(trace.error)}</p>` : ""}
    ${attempts ? `<ol class="attempts">${attempts}</ol>` : ""}
    <p class="trace-note">${trace.held?.length ? `Still held: ${escape(trace.held.join(", "))}` : "No held controls"}</p>`;
}

function setTab(tab, focus = false) {
  activeTab = tab;
  for (const name of ["plan", "trace"]) {
    const button = $(`#${name}-tab`);
    button.setAttribute("aria-selected", String(name === tab));
    button.tabIndex = name === tab ? 0 : -1;
    $(`#${name}-panel`).hidden = name !== tab;
    if (name === tab && focus) button.focus();
  }
  renderInspector();
}

function paintChart() {
  const canvas = $("#pointer-canvas");
  const { width, height } = canvas.getBoundingClientRect();
  if (!width || !height) return;
  const dpr = Math.min(window.devicePixelRatio || 1, 3);
  canvas.width = Math.round(width * dpr);
  canvas.height = Math.round(height * dpr);
  const ctx = canvas.getContext("2d");
  ctx.scale(dpr, dpr);
  ctx.fillStyle = "#f8fbf9";
  ctx.fillRect(0, 0, width, height);

  ctx.strokeStyle = "#e4eee8";
  ctx.lineWidth = 1;
  ctx.beginPath();
  for (let x = 14; x < width; x += 20) { ctx.moveTo(x + .5, 0); ctx.lineTo(x + .5, height); }
  for (let y = 12; y < height; y += 20) { ctx.moveTo(0, y + .5); ctx.lineTo(width, y + .5); }
  ctx.stroke();

  const planned = inspection?.path ?? [{ x: 0, y: 0 }];
  const active = activeTab === "trace" && trace?.path ? trace.path : null;
  const extent = [...planned, ...(active ?? [])];
  const xmin = Math.min(0, ...extent.map((p) => p.x));
  const xmax = Math.max(520, ...extent.map((p) => p.x));
  const ymin = Math.min(0, ...extent.map((p) => p.y));
  const ymax = Math.max(290, ...extent.map((p) => p.y));
  const plot = (p) => ({ x: 32 + (p.x - xmin) / (xmax - xmin) * (width - 72), y: 22 + (p.y - ymin) / (ymax - ymin) * (height - 47) });

  function drawPath(path, color, dashed, showNodes) {
    ctx.beginPath();
    path.map(plot).forEach(({x, y}, i) => i ? ctx.lineTo(x, y) : ctx.moveTo(x, y));
    ctx.strokeStyle = color;
    ctx.lineWidth = 2;
    ctx.lineCap = "round";
    ctx.lineJoin = "round";
    ctx.setLineDash(dashed ? [5, 5] : []);
    ctx.stroke();
    ctx.setLineDash([]);
    if (showNodes) {
      for (const [i, p] of path.entries()) {
        const {x, y} = plot(p);
        ctx.beginPath();
        ctx.arc(x, y, i === path.length - 1 ? 5 : 3.5, 0, Math.PI * 2);
        ctx.fillStyle = i === path.length - 1 ? color : "#ffffff";
        ctx.fill();
        ctx.stroke();
      }
    }
  }

  drawPath(planned, active ? "#b0c2c3" : "#3d7993", true, !active);
  if (active) drawPath(active, "#147461", false, true);
  const path = active ?? planned;
  const end = path[path.length - 1];
  const point = plot(end);
  const label = `${end.x}, ${end.y}`;
  ctx.font = "11px monospace";
  const labelWidth = ctx.measureText(label).width + 12;
  const labelX = Math.min(point.x + 10, width - labelWidth - 8);
  const labelY = Math.max(4, point.y - 22);
  ctx.fillStyle = "#edf5ef";
  ctx.fillRect(labelX, labelY, labelWidth, 17);
  ctx.fillStyle = "#345e50";
  ctx.fillText(label, labelX + 6, labelY + 12);
  $("#end-point").textContent = `x: ${end.x}   y: ${end.y}`;
  canvas.setAttribute("aria-label", `${active ? "Simulated" : "Planned"} pointer path ending at ${label}`);
  const legend = $("#chart-legend");
  legend.dataset.trace = String(!!active);
  legend.innerHTML = `<i></i> ${active ? "Accepted" : "Planned"}`;
}

function numberValue(value) {
  return value.trim() && Number.isInteger(Number(value)) ? Number(value) : null;
}

$("#steps").addEventListener("input", (event) => {
  const field = event.target.dataset.field;
  const row = event.target.closest(".step");
  if (!row || !field || activeRun) return;
  const input = event.target;
  steps[Number(row.dataset.index)][field] = field === "relative" ? input.value === "true"
    : input.type === "number" ? numberValue(input.value) : input.value;
  schedulePlan();
});

$("#steps").addEventListener("click", (event) => {
  const action = event.target.closest("button[data-action]")?.dataset.action;
  const row = event.target.closest(".step");
  if (!row || !action || activeRun) return;
  const index = Number(row.dataset.index);
  if (action === "remove") {
    steps.splice(index, 1);
    if (fault.step > index) fault.step--;
    else if (fault.step === index) fault.step = -1;
  } else {
    const other = index + (action === "up" ? -1 : 1);
    if (other < 0 || other >= steps.length) return;
    [steps[index], steps[other]] = [steps[other], steps[index]];
    if (fault.step === index) fault.step = other;
    else if (fault.step === other) fault.step = index;
  }
  renderSteps();
  schedulePlan();
});

const menu = $("#step-menu");
menu.innerHTML = Object.entries(catalog).map(([kind, { title, icon: name }]) =>
  `<button type="button" data-kind="${kind}">${icon(name)}${title}</button>`).join("");
function showMenu(open) {
  menu.hidden = !open;
  $("#add-step").setAttribute("aria-expanded", String(open));
  if (open) menu.querySelector("button").focus();
}
$("#add-step").addEventListener("click", () => showMenu(menu.hidden));
menu.addEventListener("click", (event) => {
  const kind = event.target.closest("button[data-kind]")?.dataset.kind;
  if (!kind || activeRun || steps.length >= maxSteps) return;
  steps.push({ kind, ...catalog[kind].defaults });
  showMenu(false);
  renderSteps();
  schedulePlan();
  $("#steps").lastElementChild?.querySelector("input, select")?.focus();
});
document.addEventListener("click", (event) => {
  if (!menu.hidden && !event.target.closest(".step-menu-anchor")) showMenu(false);
});
document.addEventListener("keydown", (event) => {
  if (event.key === "Escape" && !menu.hidden) {
    showMenu(false);
    $("#add-step").focus();
  }
});

for (const tab of ["plan", "trace"]) $(`#${tab}-tab`).addEventListener("click", () => setTab(tab));
$(".tab-list").addEventListener("keydown", (event) => {
  if (["ArrowRight", "ArrowLeft", "Home", "End"].includes(event.key)) {
    event.preventDefault();
    setTab(event.key === "Home" ? "plan" : event.key === "End" ? "trace" : activeTab === "plan" ? "trace" : "plan", true);
  }
});

$("#fault-modes").addEventListener("click", (event) => {
  const mode = event.target.closest("button[data-mode]")?.dataset.mode;
  if (!mode || activeRun) return;
  fault.mode = mode;
  renderFault();
  setControls();
});
$("#fault-step").addEventListener("change", (event) => {
  fault.step = Number(event.target.value);
  renderFault();
});
$("#fault-count").addEventListener("input", (event) => {
  const batch = selectedBatch();
  if (batch) fault.accepted = Math.min(maxAccepted(batch), Math.max(0, numberValue(event.target.value) ?? 0));
});
$("#fault-count").addEventListener("change", () => { $("#fault-count").value = String(fault.accepted); });

$("#run-button").addEventListener("click", () => {
  if (activeRun) {
    stopping = true;
    setControls();
    worker.postMessage({ type: "stop" });
    return;
  }
  if (!inspection || !steps.length || pending || importID || problem || engine !== "ready") return;
  activeRun = ++serial;
  trace = null;
  setTab("trace");
  setControls();
  worker.postMessage({ type: "run", id: activeRun, payload: { steps, fault: activeFault() } });
});

function importStep(raw, index) {
  if (!raw || typeof raw.kind !== "string" || !Object.hasOwn(catalog, raw.kind)) {
    throw new Error(`Unknown type at step ${index + 1}.`);
  }
  const step = { kind: raw.kind };
  for (const [key, fallback] of Object.entries(catalog[raw.kind].defaults)) {
    const value = raw[key];
    if (typeof fallback === "number") step[key] = Number.isSafeInteger(value) ? value : null;
    else if (typeof fallback === "boolean") step[key] = value === true;
    else step[key] = typeof value === "string" ? value : "";
  }
  return step;
}

function applyImport(document) {
  const imported = document.steps.map(importStep);
  const savedFault = document.fault;
  steps = imported;
  fault = {
    mode: ["none", "partial", "cancel"].includes(savedFault?.mode) ? savedFault.mode : "none",
    step: Number.isSafeInteger(savedFault?.step) ? savedFault.step : -1,
    accepted: Number.isSafeInteger(savedFault?.accepted) ? savedFault.accepted : 0,
  };
  $("#file-status").textContent = "Scenario imported";
  renderSteps();
  schedulePlan(0);
}

$("#import-button").addEventListener("click", () => $("#scenario-file").click());
$("#scenario-file").addEventListener("change", async (event) => {
  const file = event.target.files[0];
  event.target.value = "";
  if (!file || activeRun || engine !== "ready") return;
  const id = importID = ++serial;
  setControls();
  try {
    if (file.size > maxScenarioBytes) throw new Error("Scenario file exceeds 64 KiB.");
    const payload = await file.text();
    if (id !== importID) return;
    worker.postMessage({ type: "import", id, payload });
  } catch (error) {
    if (id !== importID) return;
    importID = 0;
    $("#file-status").textContent = `Import failed: ${error.message}`;
    setControls();
  }
});
$("#export-button").addEventListener("click", () => {
  const scenario = { version: 1, steps, fault: activeFault() };
  const makeBlob = (space) => new Blob([JSON.stringify(scenario, null, space) + "\n"], { type: "application/json" });
  let blob = makeBlob(2);
  if (blob.size > maxScenarioBytes) blob = makeBlob(0);
  if (blob.size > maxScenarioBytes) {
    $("#file-status").textContent = "Export failed: scenario file exceeds 64 KiB.";
    return;
  }
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = "makc-scenario.json";
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
  $("#file-status").textContent = "Scenario exported";
});
$("#reset-button").addEventListener("click", () => {
  if (activeRun) return;
  steps = example.map((step) => ({ ...step }));
  fault = { mode: "partial", step: 3, accepted: 1 };
  $("#file-status").textContent = "Example restored";
  renderSteps();
  schedulePlan(0);
});

new ResizeObserver(paintChart).observe($("#pointer-canvas"));
renderSteps();
renderInspector();
