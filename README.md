# Voyage Embeddings for CLIProxyAPI

通过 CLIProxyAPI 的 `POST /v1/responses` 调用 Voyage AI 文本嵌入。请求使用模型别名 `voyage-embed`，返回的 `output_text` 是一个 JSON 字符串，例如 `{"embedding":[0.12,-0.04]}`。流式调用会在 Voyage 返回完整向量后发送 Responses SSE 事件。

## 从仓库源安装

使用支持原生 C ABI 插件的 CLIProxyAPI。验证版本为 `v8.1.18`。Linux 发布包适用于 `amd64` 和 glibc 2.35 或更新版本。

1. 把仓库推送到 GitHub，推送 `v0.1.0` 标签。发布工作流会生成 Linux 插件 ZIP、`checksums.txt` 和填入实际仓库地址的 `registry.json`。
2. 合并 `config.example.yaml` 到 CLIProxyAPI 配置。Fork 时，将源地址里的 `amaoworks/cpa-plugins` 改成自己的 `owner/repo`。
3. 给 CLIProxyAPI 的进程设置 `VOYAGE_API_KEY`。重启后，在 CLIProxyAPI 管理面板的插件商店中安装 **Voyage Embeddings**。

可以设置 `VOYAGE_MODEL` 选择 Voyage 模型，默认 `voyage-4`。`VOYAGE_BASE_URL` 默认是 `https://api.voyageai.com/v1`。

## 本地构建

用 Go 1.24+ 和 C 编译器执行 `make test build`。将 `dist/voyage-embeddings.so`（macOS 为 `.dylib`，Windows 为 `.dll`）放到配置的 `plugins.dir`，打开 `plugins.enabled` 和 `plugins.configs.voyage-embeddings.enabled`。本地安装可省略 `plugins.store-sources`。首次设置环境变量后重启 CLIProxyAPI。

## 调用

```sh
curl -sS http://127.0.0.1:8317/v1/responses \
  -H "Authorization: Bearer $CLIPROXY_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"model":"voyage-embed","input":"语义检索怎么用？","metadata":{"voyage_input_type":"query"}}' \
  | jq '.output[0].content[0].text | fromjson | .embedding'
```

`input` 可以是字符串，也可以是 Responses 消息数组。数组中只嵌入最后一条用户消息，多段 `input_text` 用换行连接。`metadata.voyage_input_type` 可省略，也可传 `query` 或 `document`。需要 SSE 时加上 `"stream":true` 并使用 `curl -N`。插件只处理当前请求中的文本，不使用已存储的 Responses、工具调用或多模态输入。
