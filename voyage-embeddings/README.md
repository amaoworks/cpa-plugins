# Voyage Embeddings for CLIProxyAPI

通过 CLIProxyAPI 的 `POST /v1/responses` 或 `POST /v1/chat/completions` 调用 Voyage AI 文本嵌入。两个接口都支持 `voyage-embed` 或已配置的模型名，返回内容是一个 JSON 字符串，例如 `{"embedding":[0.12,-0.04]}`。

## 从仓库源安装

使用支持原生 C ABI 插件的 CLIProxyAPI。已在 `v8.1.19` 验证插件配置页。Linux 发布包适用于 `amd64` 和 glibc 2.35 或更新版本。

1. 添加[仓库插件商店源](../README.md#插件商店)，或将 [config.example.yaml](config.example.yaml) 合并到 CLIProxyAPI 配置。
2. 在插件商店安装 **Voyage Embeddings**。商店从清单里的 `repository` 查找最新 GitHub Release，安装对应平台的 ZIP。
3. 插件 `v0.1.3` 起，在 Oh-My-CPA 左侧「插件 → Voyage Embeddings」填写 API 密钥和远端地址，选择或添加模型，测试后保存。可以使用原版 Oh-My-CPA `v0.4.26`。也可以按 [config.example.yaml](config.example.yaml) 手动配置 CPA。

维护自己的 fork 时，同步更新源地址和根目录 `registry.json` 里的 `repository`，再推送 `v` 开头的版本标签触发发布。发布工作流会生成插件 ZIP、`checksums.txt` 和发布用的 `registry.json`。

插件优先使用配置里的 `api-key` 和 `base-url`，未配置时读取 CPA 进程里的 `VOYAGE_API_KEY` 和 `VOYAGE_BASE_URL`。官方远端地址是 `https://api.voyageai.com/v1`。Voyage 官方 API 未提供模型列表接口，页面预设来自[官方文本嵌入模型文档](https://docs.voyageai.com/docs/embeddings#model-choices)，其他模型名可手填。

`models` 可以配置多个模型，每个模型都可直接用于请求。`voyage-embed` 使用列表中的第一个模型。列表为空时读取 `VOYAGE_MODEL`，默认为 `voyage-4`。停用连接会停止注册和处理这些模型。

## 本地构建

用 Go 1.24+ 和 C 编译器执行 `make test build`，可在仓库根目录或插件目录运行。构建产物位于 `voyage-embeddings/dist/`。将 `plugins.dir` 指向该目录的绝对路径，或将其中的 `voyage-embeddings.so`（macOS 为 `.dylib`，Windows 为 `.dll`）复制到现有插件目录。CPA 会扫描 `plugins.dir` 及其 `<系统>/<架构>` 子目录中的动态库。打开 `plugins.enabled` 和 `plugins.configs.voyage-embeddings.enabled`，配置密钥后重启 CLIProxyAPI。

## 调用

### OpenAI Responses

```sh
curl -sS http://127.0.0.1:8317/v1/responses \
  -H "Authorization: Bearer $CLIPROXY_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"model":"voyage-embed","input":"语义检索怎么用？","metadata":{"voyage_input_type":"query"}}' \
  | jq '.output[0].content[0].text | fromjson | .embedding'
```

`input` 可以是字符串，也可以是 Responses 消息数组。数组中只嵌入最后一条用户消息，多段 `input_text` 用换行连接。请在当前请求里提供需要嵌入的文本。

### OpenAI Chat Completions

从插件 `v0.1.4` 起支持此接口。

```sh
curl -sS http://127.0.0.1:8317/v1/chat/completions \
  -H "Authorization: Bearer $CLIPROXY_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"model":"voyage-embed","messages":[{"role":"user","content":"语义检索怎么用？"}],"metadata":{"voyage_input_type":"query"}}' \
  | jq '.choices[0].message.content | fromjson | .embedding'
```

Chat 格式会嵌入最后一条用户消息，`content` 支持字符串或 `type: "text"` 的文本段数组。Chat 流式响应通过 `choices[0].delta.content` 返回向量字符串。加上 `"stream_options":{"include_usage":true}` 可在流末尾获取用量。

两个接口均可使用 `metadata.voyage_input_type` 指定 `query` 或 `document`。需要 SSE 时加上 `"stream":true` 并使用 `curl -N`。Voyage 返回完整向量后，插件才发送 SSE 事件。
