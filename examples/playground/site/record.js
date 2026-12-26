// A take is one primary-button gesture on the modal canvas. No global
// pointer or keyboard events are collected.
export function pointerRecorder(compile, apply) {
  const dialog = document.querySelector("#take");
  const canvas = dialog.querySelector("canvas");
  const context = canvas.getContext("2d");
  const replay = dialog.querySelector("#take-replay");
  const use = dialog.querySelector("#take-use");
  const status = dialog.querySelector("#take-status");
  let pointer = null, started, timeout, animation, pending, documentV1;
  let points = [];

  function draw(count = points.length) {
    const { width, height } = canvas.getBoundingClientRect();
    const scale = Math.min(3, window.devicePixelRatio || 1);
    canvas.width = Math.round(width * scale);
    canvas.height = Math.round(height * scale);
    context.scale(scale, scale);
    context.strokeStyle = "#dfece7";
    context.lineWidth = 1;
    context.beginPath();
    for (let x = 10; x < width; x += 20) { context.moveTo(x, 0); context.lineTo(x, height); }
    for (let y = 10; y < height; y += 20) { context.moveTo(0, y); context.lineTo(width, y); }
    context.stroke();
    dialog.querySelector("#take-empty").hidden = count !== 0;
    if (!count) return;
    context.strokeStyle = context.fillStyle = "#147461";
    context.lineWidth = 2;
    context.beginPath();
    context.moveTo(points[0].x, points[0].y);
    for (let i = 1; i < count; i++) context.lineTo(points[i].x, points[i].y);
    context.stroke();
    const end = points[count - 1];
    context.beginPath();
    context.arc(end.x, end.y, 5, 0, 2 * Math.PI);
    context.fill();
  }

  function stop() {
    clearTimeout(timeout);
    cancelAnimationFrame(animation);
    pointer = pending = null;
    dialog.dataset.recording = "false";
  }

  function clear(message = "Ready · 15 s max") {
    stop();
    points = [];
    documentV1 = null;
    use.disabled = replay.disabled = true;
    status.textContent = message;
    if (dialog.open) draw();
    else context.clearRect(0, 0, canvas.width, canvas.height);
  }

  function discard() {
    if (pointer !== null) clear("Take discarded");
  }

  document.querySelector("#record-button").addEventListener("click", () => {
    dialog.showModal();
    clear();
  });
  dialog.querySelector("#take-cancel").addEventListener("click", () => dialog.close());
  dialog.addEventListener("close", () => clear());
  window.addEventListener("blur", discard);
  document.addEventListener("visibilitychange", () => { if (document.hidden) discard(); });
  window.addEventListener("resize", () => { if (dialog.open) clear("Canvas resized · ready"); });
  canvas.addEventListener("pointercancel", discard);
  canvas.addEventListener("lostpointercapture", discard);

  function sample(event, action) {
    const rect = canvas.getBoundingClientRect();
    const x = event.clientX - rect.left, y = event.clientY - rect.top;
    const atMs = Math.max(0, Math.round(event.timeStamp - started));
    if (x < 0 || x >= rect.width || y < 0 || y >= rect.height || atMs > 15000) {
      discard();
      return false;
    }
    if (!action && atMs - points.at(-1).atMs < 50) return true;
    const p = { x: Math.floor(x), y: Math.floor(y), atMs };
    if (action) Object.assign(p, { button: "left", action });
    points.push(p);
    draw();
    return true;
  }

  canvas.addEventListener("pointerdown", (event) => {
    if (!dialog.open || pointer !== null || event.button !== 0 || !event.isPrimary) return;
    clear("Recording · 15 s max");
    pointer = event.pointerId;
    started = event.timeStamp;
    dialog.dataset.recording = "true";
    canvas.setPointerCapture(pointer);
    timeout = setTimeout(discard, 15000);
    sample(event, "down");
  });
  canvas.addEventListener("pointermove", (event) => {
    if (event.pointerId === pointer) sample(event);
  });
  canvas.addEventListener("pointerup", (event) => {
    if (event.pointerId !== pointer) return;
    if (event.button !== 0) { discard(); return; }
    if (!sample(event, "up")) return;
    stop();
    // Reserve room in the 64-step export for both edges, pauses and
    // splitting stationary waits. Preserve the first and last samples.
    if (points.length > 30) {
      points = Array.from({ length: 30 }, (_, i) => points[Math.round(i * (points.length - 1) / 29)]);
    }
    draw();
    status.textContent = "Checking take";
    pending = compile(points);
  });

  function ready() {
    use.disabled = replay.disabled = false;
    status.textContent = `${documentV1.steps.length} steps · ${points.at(-1).atMs} ms`;
  }

  replay.addEventListener("click", () => {
    replay.disabled = true;
    status.textContent = "Replaying on canvas";
    const start = performance.now();
    function frame() {
      const elapsed = performance.now() - start;
      const next = points.findIndex((point) => point.atMs > elapsed);
      if (next === -1) { draw(); ready(); return; }
      draw(next);
      animation = requestAnimationFrame(frame);
    }
    frame();
  });
  use.addEventListener("click", () => {
    if (!documentV1) return;
    apply(documentV1);
    dialog.close();
  });

  return {
    abort() {
      if (!dialog.open) return;
      clear();
      dialog.close();
    },
    receive(id, result) {
      if (pending !== id || !dialog.open) return false;
      pending = null;
      if (!result.document) clear(result.problem?.message ?? "Invalid take");
      else { documentV1 = result.document; ready(); }
      return true;
    },
  };
}
