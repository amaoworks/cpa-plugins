"use strict";

const management = "/v0/management/plugins/voyage-embeddings";
const form = document.getElementById("settings");
const baseURL = document.getElementById("base-url");
const apiKey = document.getElementById("api-key");
const disabled = document.getElementById("disabled");
const model = document.getElementById("model");
const modelsList = document.getElementById("models");
const defaultModel = document.getElementById("default-model");
const status = document.getElementById("status");
const testButton = document.getElementById("test");
const saveButton = document.getElementById("save");

let saved = null;
let models = [];

function showStatus(message, isError = false) {
  status.textContent = message;
  status.toggleAttribute("data-error", isError);
}

async function request(path, method = "GET", body) {
  const response = await fetch(management + path, {
    method,
    credentials: "same-origin",
    cache: "no-store",
    headers: body === undefined ? {} : { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
    signal: AbortSignal.timeout(30000),
  });
  const result = await response.json().catch(() => ({}));
  if (response.status === 401) throw new Error("请登录 Oh-My-CPA，从插件侧栏打开此页面。");
  if (!response.ok) throw new Error(result.message || result.error || `CPA 返回 HTTP ${response.status}`);
  return result;
}

function modelAction(label, onClick) {
  const button = document.createElement("button");
  button.type = "button";
  button.textContent = label;
  button.addEventListener("click", onClick);
  return button;
}

function renderModels() {
  modelsList.replaceChildren();
  for (const [index, name] of models.entries()) {
    const row = document.createElement("li");
    const text = document.createElement("code");
    text.textContent = name;
    row.append(text);
    if (index > 0) {
      row.append(modelAction("设为默认", () => {
        models = [name, ...models.filter((item) => item !== name)];
        renderModels();
      }));
    }
    row.append(modelAction("移除", () => {
      models = models.filter((item) => item !== name);
      renderModels();
    }));
    modelsList.append(row);
  }
  defaultModel.textContent = `voyage-embed 默认调用 ${models[0] || saved.fallback_model}。`;
}

function addModel() {
  const value = model.value.trim();
  if (!value || value === "voyage-embed") {
    showStatus("请输入 Voyage 上游模型名。", true);
    return;
  }
  if (!models.includes(value)) models.push(value);
  model.value = "";
  renderModels();
  showStatus("");
}

function connectionDraft() {
  const draftURL = baseURL.value.trim().replace(/\/+$/, "");
  const parsed = new URL(draftURL);
  if (!["https:", "http:"].includes(parsed.protocol) || parsed.username || parsed.password ||
      /[?#]/.test(draftURL) || parsed.pathname.endsWith("/embeddings")) {
    throw new Error("请输入 HTTP(S) API 根地址，例如 https://api.voyageai.com/v1。");
  }
  const key = apiKey.value.trim();
  if (!key && draftURL !== saved.base_url) throw new Error("更改远端地址时，请填写该地址的 API 密钥。");
  if (!key && !saved.api_key_configured) throw new Error("请输入 Voyage API 密钥。");
  return { base_url: draftURL, api_key: key };
}

function applySaved(settings) {
  saved = settings;
  baseURL.value = settings.base_url;
  apiKey.value = "";
  apiKey.placeholder = settings.api_key_configured ? "已配置，留空保留原密钥" : "输入上游 API 密钥";
  disabled.checked = settings.connection_disabled;
  models = settings.models ?? [];
  renderModels();
  form.hidden = false;
}

async function run(action) {
  testButton.disabled = saveButton.disabled = true;
  try {
    await action();
  } catch (error) {
    showStatus(error.message, true);
  } finally {
    testButton.disabled = saveButton.disabled = false;
  }
}

document.getElementById("add").addEventListener("click", addModel);
model.addEventListener("keydown", (event) => {
  if (event.key === "Enter" && !event.isComposing) {
    event.preventDefault();
    addModel();
  }
});

testButton.addEventListener("click", () => {
  if (!form.reportValidity()) return;
  void run(async () => {
    const draft = connectionDraft();
    showStatus("正在测试连接…");
    const result = await request("/test-connection", "POST", { ...draft, model: models[0] || saved.fallback_model });
    showStatus(`连接成功，${result.model} 返回了 ${result.dimensions} 维向量。`);
  });
});

form.addEventListener("submit", (event) => {
  event.preventDefault();
  void run(async () => {
    const draft = connectionDraft();
    showStatus("正在保存…");
    const settings = { "base-url": draft.base_url, models: [...models], "connection-disabled": disabled.checked };
    if (draft.api_key) settings["api-key"] = draft.api_key;
    await request("/config", "PATCH", settings);
    applySaved({
      ...saved,
      base_url: draft.base_url,
      api_key_configured: true,
      connection_disabled: settings["connection-disabled"],
      models: settings.models,
    });
    showStatus("已保存。");
  });
});

request("/settings-status").then((settings) => {
  applySaved(settings);
  showStatus("");
}).catch((error) => showStatus(error.message, true));
