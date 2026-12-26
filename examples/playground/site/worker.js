importScripts("./wasm_exec.js");

async function boot() {
  const runtime = new Go();
  const response = await fetch("./playground.wasm");
  if (!response.ok) throw new Error("Could not load the WebAssembly module.");
  const { instance } = await WebAssembly.instantiate(await response.arrayBuffer(), runtime.importObject);
  runtime.run(instance).catch(reportError);
}

function reportError(error) {
  self.postMessage({ type: "engine-error", message: error.message || String(error) });
}

self.onmessage = ({ data }) => {
  try {
    if (data.type === "stop") {
      self.makcPlayground?.stop();
      return;
    }
    if (data.type === "import") {
      self.makcPlayground.import(data.id, data.payload);
    } else if (data.type === "plan" || data.type === "run" || data.type === "record") {
      self.makcPlayground[data.type](data.id, JSON.stringify(data.payload));
    }
  } catch (error) {
    reportError(error);
  }
};

boot().catch(reportError);
