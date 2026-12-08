# Voyage Embeddings for CLIProxyAPI

通过 CLIProxyAPI 的 `POST /v1/responses` 调用 Voyage AI 文本嵌入。请求使用模型别名 `voyage-embed`，返回的 `output_text` 是一个 JSON 字符串，例如 `{"embedding":[0.12,-0.04]}`。流式调用会在 Voyage 返回完整向量后发送 Responses SSE 事件。

## 从仓库源安装

使用支持原生 C ABI 插件的 CLIProxyAPI。验证版本为 `v8.1.18`。Linux 发布包适用于 `amd64` 和 glibc 2.35 或更新版本。

1. 添加[仓库插件商店源](../README.md#插件商店)，或将 [config.example.yaml](config.example.yaml) 合并到 CLIProxyAPI 配置。
2. 在插件商店安装 **Voyage Embeddings**。商店从清单里的 `repository` 查找最新 GitHub Release，安装对应平台的 ZIP。
3. 从 `v0.1.2` 起，可以在支持插件连接管理的 CPA 面板中通过「API Connections」配置 Voyage AI 密钥和模型列表。也可以直接填写 [config.example.yaml](config.example.yaml) 中的插件配置。

维护自己的 fork 时，同步更新源地址和根目录 `registry.json` 里的 `repository`，再推送 `v` 开头的版本标签触发发布。发布工作流会生成插件 ZIP、`checksums.txt` 和发布用的 `registry.json`。

插件优先使用配置里的 `api-key`，留空时读取 CPA 进程里的 `VOYAGE_API_KEY`。`models` 可填写多个 Voyage 模型名，每个模型都可直接用于请求。`voyage-embed` 会使用列表中的第一个模型。列表为空时使用 `VOYAGE_MODEL`，默认为 `voyage-4`。停用连接会停止注册和处理这些模型。`VOYAGE_BASE_URL` 默认是 `https://api.voyageai.com/v1`。

## 本地构建

用 Go 1.24+ 和 C 编译器执行 `make test build`，可在仓库根目录或插件目录运行。构建产物位于 `voyage-embeddings/dist/`。将 `plugins.dir` 指向该目录的绝对路径，或将其中的 `voyage-embeddings.so`（macOS 为 `.dylib`，Windows 为 `.dll`）复制到现有插件目录。CPA 会扫描 `plugins.dir` 及其 `<系统>/<架构>` 子目录中的动态库。打开 `plugins.enabled` 和 `plugins.configs.voyage-embeddings.enabled`，重启 CLIProxyAPI 后在「API Connections」中配置密钥。

## 调用

```sh
curl -sS http://127.0.0.1:8317/v1/responses \
  -H "Authorization: Bearer $CLIPROXY_API_KEY" \
  -H 'Content-Type: application/json' \
  -d '{"model":"voyage-embed","input":"语义检索怎么用？","metadata":{"voyage_input_type":"query"}}' \
  | jq '.output[0].content[0].text | fromjson | .embedding'
```

`input` 可以是字符串，也可以是 Responses 消息数组。数组中只嵌入最后一条用户消息，多段 `input_text` 用换行连接。`metadata.voyage_input_type` 可省略，也可传 `query` 或 `document`。需要 SSE 时加上 `"stream":true` 并使用 `curl -N`。插件只处理当前请求中的文本，不使用已存储的 Responses、工具调用或多模态输入。
