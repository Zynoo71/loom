# 接口合同

> 本文是 Loom 对外接口的合同。「端点」表（`<!-- routes -->` 标记之间）由测试与代码里的路由表 `Routes()` 逐行对拍：
> 加了端点忘写这里、或匹配方式与访问规则写得不对，测试就红。表里「匹配」「访问」两列用代码里的英文词。

## 端点


按匹配次序排列，先到先得。

<!-- routes -->
| 端点 | 匹配 | 访问 | 说明 |
| --- | --- | --- | --- |
| `GET /` | exact | local | 接入信息 |
| `GET /usage` | exact | local | 用量汇总 |
| `GET /calls` | exact | local | 最近调用（可长轮询） |
| `GET /calls/{id}` | exact | local | 单次调用，含请求体与响应体 |
| `GET /activity` | exact | local | 在途请求（可长轮询） |
| `GET /healthz` | exact | local | 提供方健康 |
| `GET /config` | exact | local | 读配置 |
| `PUT /config` | exact | local | 保存配置 |
| `GET /config/keys/{name}` | exact | local | 读一把已配置密钥的值 |
| `PUT /config/keys/{name}` | exact | local | 写一把密钥到 `.env` |
| `GET /config/api-key` | exact | local | 读 Loom 的 API key |
| `PUT /config/api-key` | exact | local | 设置 Loom 的 API key |
| `GET /config/recording` | exact | local | 读是否记录请求体与响应体、保留几天 |
| `PUT /config/recording` | exact | local | 设置是否记录请求体与响应体、保留几天 |
| `GET /config/agents` | exact | local | 本机的编程 agent，及哪些隐藏了 |
| `PUT /config/agents` | exact | local | 设置隐藏哪些编程 agent |
| `POST /config/fetch-models` | exact | local | 拉上游模型列表 |
| `POST /config/test` | exact | local | 测一个提供方 |
| `POST /config/icons` | exact | local | 上传提供方图标 |
| `GET /config/icons/{name}` | exact | local | 已上传的提供方图标 |
| `GET /agents` | exact | local | 本机的编程 agent 与它们用的模型 |
| `PUT /agents/{name}` | exact | local | 让一个 agent 改用 Loom 的某个模型，或还原 |
| `GET /limits` | exact | local | 本机 agent 官方订阅的用量上限，与提供方的余额 |
| `POST /limits/claude-code` | exact | local | Claude Code 的状态栏转来的用量上限 |
| `GET /v1/models` | suffix `/models` | key | 模型清单 |
| `POST /v1/chat/completions` | suffix `/chat/completions` | key | 对话（直通） |
| `POST /v1/responses` | suffix `/responses` | key | Responses（直通） |
| `POST /v1/messages/count_tokens` | suffix `/messages/count_tokens` | key | Anthropic 计 token（转发） |
| `POST /v1/messages` | suffix `/messages` | key | Anthropic Messages（直通） |
| `POST /v1/systemone` | suffix `/systemone` | key | 决策：TypeSafe 格式（直通） |
| `POST /v1/decisions` | suffix `/decisions` | key | 决策：OpenAI 格式（直通） |
| `POST /mcp` | exact | key | 出图与视频的 MCP 工具（Streamable HTTP） |
<!-- /routes -->

- **匹配**：`exact` 只认这个路径；`suffix` 认所有以它结尾的路径，调用方的 base URL 带 `/v1`、`/api/v3` 之类的前缀都能落到同一处。
  路径末尾的 `/` 忽略。结尾的 `{name}`、`{id}` 匹配任意一段非空路径。
- **访问**：
  - `key`：Loom 没有 API key 时不鉴权；有了就要带 `Authorization: Bearer <key>` 或 `X-Api-Key: <key>`，否则 401。
    密钥在接入页设置，存 `.env` 的 `LOOM_API_KEY`（不读进程环境变量）。非本机监听而没有密钥时一律 401（`no_api_key`）。
  - `local`：来源地址必须是环回地址，`Host` 头必须是 `localhost` 或环回地址，否则 403。与 Loom 的 API key 无关。

## 错误格式


```json
{
  "error": {
    "message": "no such endpoint: GET /v2/foo. Supported: GET /, GET /usage, GET /calls, …",
    "type": "invalid_request_error",
    "code": "unknown_path",
    "param": null
  }
}
```

| 状态 | `type` | `code` | 何时 |
| --- | --- | --- | --- |
| 401 | `authentication_error` | `invalid_api_key` | 「密钥」端点没带或带错密钥 |
| 403 | `permission_error` | `local_only` | 「本机」端点收到非本机的请求 |
| 404 | `invalid_request_error` | `unknown_path` | 路径不认识；消息里列出全部端点 |
| 405 | `invalid_request_error` | `method_not_allowed` | 路径认识、方法不对；响应头 `Allow` 列出可用方法 |

## `GET /v1/models`


OpenAI 格式的模型清单。

```json
{
  "object": "list",
  "data": [
    {"id": "deepseek/deepseek-chat", "object": "model", "created": 0, "owned_by": "deepseek"},
    {"id": "dreamina/seedance2.5", "object": "model", "created": 0, "owned_by": "dreamina", "x_kind": "video"},
    {"id": "ds", "object": "model", "created": 0, "owned_by": "deepseek"}
  ]
}
```

- 先是全部 `提供方/模型`，按 `providers.json` 的顺序；然后是别名（`aliases`），按字母序，`owned_by`、`x_kind` 随它指向的模型。
- 媒体模型与决策模型带 `x_kind`（`image`、`video` 或 `decision`），文本模型不带。

## 文本

三个端点都**直通**给说同一协议的上游；`/v1/chat/completions` 与 `/v1/responses` 之间支持双向翻译（包括上游只说其中一种协议，或 chat 遇到上游要求改走 `/responses` 时的被动回退）；Anthropic 提供方也会把 chat 请求译成 `/v1/messages`。`/v1/messages` 本身只直通、不翻译。

`model` 是别名时，文本与决策响应体（含 JSON 与 SSE 块里的 `model`、`response.model`、`message.model`）会回写为调用方请求的别名，网关账本 `calls.model` 仍记实际选中的 `提供方/模型`。当别名指向多个模型时，前一个在首包之前失败就换下一个，
响应头 `X-Loom-Route` 列出试过的，最后一个是答话的（或最后失败的）：`X-Loom-Route: openrouter/~typesafe/jev-latest (answered 503), typesafe/jev-latest`。
括号里是换掉的原因：`answered <状态码>`、`is unreachable`、`has no key set`、`answered a web page`、`does not speak <协议>`，以及没试就排到后面的 `is resting`。只指一个模型的别名与 `提供方/模型` 不带它。

### `POST /v1/chat/completions`

OpenAI chat 协议。上游说 chat 就**直通**：请求体原样转过去，只做这几处改写：

- `model` 换成上游名（`提供方/模型` → 配置里的 `upstream`）；
- `messages` 里 `developer` 角色改为 `system`（很多兼容上游不认 `developer`）；
- `reasoning_effort` 模型不认的值换成它认的最近一档（往上找，没有再往下）：关不掉推理的模型收到 `none` 用它最低的一档。
  改了写进响应头 `X-Loom-Notice`，如 `X-Loom-Notice: reasoning_effort:none->low`。模型认哪些取自 models.dev，
  它不认识的模型原样转发；
- 流式且调用方没要 `stream_options.include_usage` 时，Loom 替它要上，好在流里拿到用量；
  上游为此多发的那一块（`choices` 为空、只带 `usage`）不转给调用方，调用方看到的流与没要时一样。

字段顺序会变（JSON 重新编码），数值原样保留。响应：

- 只复制 `Content-Type` 与请求 id 类响应头；流式另加 `Cache-Control: no-cache`、`X-Accel-Buffering: no`，逐行 flush。
- 流开始后上游断开：在流里写一个 `data: {"error": {"message": "<提供方>: upstream stream broke: …", "code": "stream_broken"}}` 作为终点，不再发 `[DONE]`。
- 转发完 `[DONE]` 就结束，不等上游关连接：调用方收到 `[DONE]` 随即挂断是正常结束，不记为 499。
- 带 `finish_reason` 的那一块就是回复的终点：不少调用方（如 omp）收到它就挂断，不等后面的 usage 块与 `[DONE]`。这也是正常结束，
  不记为 499；Loom 此后仍把上游读完（最多再等 10 秒）拿到 usage 记账。
- 每次调用写进 `calls`：用量、花费、耗时、首字节延迟，以及请求体、响应体各前 256 KiB（打开记录时才记，见 `PUT /config/recording`）。

### `POST /v1/responses`

OpenAI Responses 协议。提供方说 `responses`（配置里写了它的 base URL，或预设带它，如 `openai`、`openrouter`）就**直通**，
只把 `model` 换成上游名：`developer` 角色 Responses 本身支持，流里也总带用量，不需要别的改写。只说 chat 的提供方由 Loom **翻译**（见下）。
`reasoning.effort` 与 chat 的 `reasoning_effort` 一样按模型调整，直通与翻译都是，通知写作 `reasoning.effort:none->low`。

- 流式：上游的 SSE 原样转发，`event:` 行照转。收到 `response.completed`、`response.failed` 或 `response.incomplete` 就算结束，
  用量从它的 `response.usage` 读；上游之后还发 `[DONE]`（OpenRouter）的照转。结束之后调用方挂断不记为 499。
- 流开始后上游断开：写一个 `event: error`，数据是 `{"type": "error", "code": "stream_broken", "message": "<提供方>: upstream stream broke: …"}`，作为终点。
- `previous_response_id`、`store` 由上游处理：对话状态存在上游，同一段对话要一直用同一个模型。上游不支持的照样报错
  （实测 OpenRouter 与不少中转都拒 `store: true`），这时调用方要每轮带上完整历史。Loom 自己不存会话历史。
  `GET /v1/responses/{id}` 这类按 id 的接口不提供：id 里看不出是哪个提供方。
- 响应头与调用记录同 chat。

**翻译**（提供方只说 chat）：请求译成 chat 请求，对上游一律流式；回复编码回 Responses，流式时事件与直通时一样（`response.created` …
`response.completed`），非流式时是整个 Response 对象，`id` 由 Loom 生成、`model` 是调用方写的名字。推理内容（如 DeepSeek 的
`reasoning_content`）成为 `reasoning` 项，工具调用成为 `function_call` 项，停在长度上限时状态 `incomplete`。
调用记录的协议是 `responses → chat`。翻译要点：

- chat 放不下、但不改变结果的字段丢掉，响应头 `X-Loom-Notice` 列出来，如 `X-Loom-Notice: dropped:store, dropped:tools.web_search`。
- 会改变结果的 400（`untranslatable`），`param` 指到具体位置：`previous_response_id`（Loom 不存会话历史，每轮带上完整对话）、
  非 function 的工具、文件与音频内容、`background: true` 等，以及认不出的字段。

两个端点的错误（`param` 点名出问题的字段）：

| 状态 | `code` | 何时 |
| --- | --- | --- |
| 400 | `bad_json` / `missing_model` | 请求体不是 JSON 对象；没写 `model` |
| 404 | `model_not_found` | 模型不存在；消息里列出全部可用模型 |
| 400 | `model_ambiguous` | 裸模型名在多个提供方下都有；消息里列出候选 |
| 400 | `wrong_endpoint` | 用出图、视频模型调文本接口 |
| 400 | `protocol_unsupported` | 提供方不说这个协议，也翻译不了（Loom 只在 `chat` 与 `responses` 之间互译、为 Anthropic 把 `chat` 译成 `messages`，以及把 TypeSafe 格式译成 `decisions`） |
| 400 | `untranslatable` | 翻译时，这个字段 chat 表示不了且会改变结果（见上） |
| 400 | `unsupported_field` | 提供方的 `rejects` 里列了这个字段（上游会静默忽略它）；翻译时查的是译出的 chat 请求 |
| 413 | `body_too_large` | 请求体超过 64 MiB |
| 502 | `key_missing` / `upstream_unreachable` | 提供方的密钥没设；连不上上游 |
| 上游的状态码 | 上游的 `code` | 上游报错：消息改写为 `<提供方>: <上游的消息>`（如 `deepseek: Insufficient Balance`），保留 `Retry-After` 与限流类响应头，不转上游的原始错误体 |

### `POST /v1/messages`

Anthropic Messages 协议，给 Claude Code 与 Anthropic SDK。提供方说 `anthropic`（配置里写了它的 base URL，即厂商给
`ANTHROPIC_BASE_URL` 的那个值、不带 `/v1`，或预设带它）就**直通**：上游地址是 base + `/v1/messages`，查询参数照转
（Claude Code 带 `?beta=true`），只把 `model` 换成上游名。不说 `anthropic` 的提供方 400（`protocol_unsupported`），Loom 不翻译。
调用方 base URL 写 `http://127.0.0.1:8488`（带不带 `/v1` 都行，按后缀匹配）。

- **请求头**：调用方的 `anthropic-*`（`anthropic-version`、`anthropic-beta` 等）原样发给上游，不筛选：beta 功能是请求头与请求体字段
  成对的，只转请求体会被上游 400。调用方没带 `anthropic-version` 时补 `2023-06-01`。上游鉴权同时带 `Authorization: Bearer` 与 `x-api-key`。
- **流式**：SSE 原样转发（含 `ping`、注释行）。收到 `message_stop` 算结束。用量从 `message_start` 与 `message_delta` 合并，逐项取最后一个
  非零值（MiniMax、百炼把输入数放在 `message_delta`）。流开始后上游断开：写 `event: error`，数据是 Anthropic 的错误体，作为终点。
- **用量**：`input_tokens` 本就不含缓存，记为输入；`cache_read_input_tokens`、`cache_creation_input_tokens` 记为缓存命中与写入。
- **错误**是 Anthropic 的形状：`{"type": "error", "error": {"type": "not_found_error", "message": "…"}}`，`type` 按状态码取
  （400 `invalid_request_error`、401 `authentication_error`、403 `permission_error`、404 `not_found_error`、429 `rate_limit_error`、
  5xx `api_error`）。何时报什么同下表；`code`、`param` 在这个形状里没有位置。
- **上游报错的例外**：上游的错误体已经是 Anthropic 形状时**原样**转给调用方，不加「提供方:」前缀——Claude Code 按上游的措辞决定是否
  关掉 thinking 等功能后重试。调用记录里照旧写 `<提供方>: <消息>`。别的形状改写成 Anthropic 形状。另保留 `x-should-retry` 与
  `anthropic-ratelimit-*` 响应头。
- Loom 自己的鉴权失败（401）走通用的错误格式（§错误格式），它也有 `error.message`。

### `POST /v1/messages/count_tokens`

Anthropic 的计 token：换 `model` 后转给提供方的 base + `/v1/messages/count_tokens`，上游怎么答就怎么回，404 也原样回
（Kimi、OpenRouter 没有这个接口；Claude Code 收到 404 会自己估算）。不收费，不进调用记录。

## 决策

### `POST /v1/systemone`

TypeSafe 格式（[它的 API 文档](https://docs.typesafe.ai/api)），给决策模型（Jev、Clef、Gemini Decision）：请求
`{model, state, questions: {<id>: {type: noul | choice | score, instructions, criteria?}}}`，回 `{model, answers, usage}`。
`model` 必须是 `kind: decision` 的模型，提供方说 `systemone`。**直通**：请求体原样转给上游，只把 `model` 换成上游名；回复原样回，
Cloudflare 的回复先拆掉它的外层。不流式。TypeSafe 的 SDK 把 base URL 设成 Loom 的、不带 `/v1`
（`TYPESAFE_BASE_URL=http://127.0.0.1:8488`）。

- **请求体压缩**：`Content-Encoding` 可以是 `gzip`、`x-gzip` 或 `zstd`（SDK 把 1 KiB 以上的压成 zstd），Loom 解开再转；别的 415 `unsupported_encoding`。
- **请求头**：`TypeSafe-*` 原样发给上游。
- **用量**：`input_tokens`、`output_tokens`。花费：上游报的（OpenRouter）、`prices`、models.dev，最后是厂商写明的价（Jev、Clef、Gemini Decision）。
- **译成 OpenAI 格式**：提供方不说 `systemone`、说 `decisions` 时（OpenAI 的 `gpt-6-luna`），请求译成 OpenAI 的格式，答案译回 TypeSafe 的。`assets` 的图译成 `input_image`；`box` 题、`criteria` 里的图、只有一档的 `score` 交给别名的下一个模型，没有则 400 `untranslatable`；有一题被拒答时整个请求失败，别名的下一个模型接手，否则 502 `refused`。
- **Gemini**：`gemini-decision-1` 的格式是 Google 自己的，Loom 把请求改写成它的、答案的 `usage` 改回 TypeSafe 的；
  `box` 题、题目里的图、不到两项的 `choice` 与 `score` 同上：交给别名的下一个模型，没有则 400 `untranslatable`。
- **错误**同 chat（§错误格式）：文本、媒体模型调它 400 `wrong_endpoint`，决策模型调文本接口也是；提供方 `systemone`、`decisions` 都不说 400 `protocol_unsupported`。

### `POST /v1/decisions`

OpenAI 的格式（[它的文档](https://developers.openai.com/api/docs/guides/decisions)），给 OpenAI 的决策模型（`gpt-6-luna`）：请求
`{model, input, questions: [{type: predicate | choice | score, name, instructions, choices? | levels?}]}`，回 `{model, answers: […], usage}`，
`answers` 与 `questions` 同序。`model` 是 `kind: decision` 或 `text` 的模型（OpenAI 聊天与决策用同一个名字，不能决策的它自己拒），提供方说 `decisions`。**直通**：只把 `model` 换成上游名，回复原样回。
不流式。OpenAI 的 SDK 把 base URL 设成 Loom 的 `/v1`，调 `client.decisions.create(...)`。

- **用量**：`input_tokens`（含缓存命中与写入的明细），`output_tokens` 为 0。花费按 models.dev 的价：决策接口只收输入，与它同价。
- **错误**同 chat：媒体模型调它 400 `wrong_endpoint`；提供方不说 `decisions` 400 `protocol_unsupported`。

## 媒体工具（MCP）

### `POST /mcp`

出图与视频只以 MCP 工具的形式提供（`POST /mcp`）。传输是 MCP 的 Streamable HTTP：每个 JSON-RPC 消息一个 `POST`，回一个 JSON（不开 SSE），不建会话；
`GET` 405。支持的方法：`initialize`（协议版本 `2025-11-25`、`2025-06-18`、`2025-03-26`，客户端要别的就回最新的）、`ping`、
`tools/list`、`tools/call`；通知回 202。鉴权同其他 `key` 端点；带了 `Origin` 而不是本请求 `Host` 的页面 403。Loom 没设 API key 时，`Host` 还必须是环回地址，否则 403 `local_only`
（挡 DNS rebinding：恶意页面把自己的域名解析到 127.0.0.1，`Origin` 与 `Host` 就对得上，只有 `Host` 不是环回这一点露馅）。

接入（Loom 有 API key 时带上 `Authorization` 头）：

```sh
claude mcp add --transport http loom http://127.0.0.1:8488/mcp
```

```toml
# ~/.codex/config.toml：出图要几十秒到两分钟，默认 60 秒的工具超时不够
[mcp_servers.loom]
url = "http://127.0.0.1:8488/mcp"
tool_timeout_sec = 300
```

配置里有出图模型才列出 `generate_image`，有视频模型才列出 `generate_video` 与 `get_video_task`；`model` 的取值是配置里的模型（JSON Schema 的 `enum`）。
工具出错回 `isError: true`，文字是原因；可能已经扣费的（提交之后出的错、提交结果不明）末尾写明不要重发。

**素材**（`images`、`mask`、`videos`、`audios`）：`http(s)` 链接、`data:` URI，或本机文件的绝对路径（`file://` 也认）。
路径只给本机来的请求（来源地址与 `Host` 都是环回）；单个 100 MiB 以内。
链接由 Loom 只经公网取（改图要读到图本身）；视频的链接原样交给上游，文件转成 `data:` URI。

**出件**落成文件：`output_dir`（绝对路径，只给本机来的请求）或缺省的 `LOOM_MEDIA_DIR`（`~/.local/share/loom/media`）。
目录在调上游之前就试写一次，写不了当场报错（不扣费）；出件之后 `output_dir` 才写不进的，改存到 `LOOM_MEDIA_DIR`。
文件名是时间、模型加一段随机数（`20261205-153012042-relay-gpt-image-3f9a-1.png`）或任务号（`dreamina-6ad6….mp4`）。Loom 不清理这个目录。
上游给的出件链接按访问上游的方式取（走同一个代理，不限公网：自建中转的链接可能在内网）。

**调用方断开不中断**：工具一旦开始，客户端超时或断开后 Loom 仍把这次生成跑完并存盘（已经扣费的不能丢），每个上游请求最长 15 分钟。
所以工具超时之后先看媒体目录，不要重发。

### `generate_image`

出图，**同步**：出完、存好才返回。给了 `images` 就是改图（OpenAI 的 edits，或各家的参考图）。

| 参数 | 说明 |
| --- | --- |
| `model` | 必填，`kind: image` 的模型 |
| `prompt` | 必填 |
| `images` | 要改、或作参考的图 |
| `mask` | 只有 OpenAI 与中转收：第一张图要改的区域（透明像素），发往别家 400 |
| `size` | `宽x高`（`1024x1024`），或清晰度档（即梦 `1k` / `1.5k` / `2k` / `4k`），或 `auto` |
| `ratio` | 即梦扩展：画幅，如 `16:9`；与 `宽x高` 互斥；发往别家 400 |
| `n` | 张数 |
| `negative_prompt` | 模型收才给；即梦 400 |
| `upstream_fields` | 上游自己的字段，原样转：方舟的 `watermark`、`seed`、`sequential_image_generation`，OpenAI 的 `quality`、`background` 等。与上面的参数重名的、`response_format`、`image` 400 |
| `output_dir` | 见上 |

```json
{"model": "relay/gpt-image", "files": ["/Users/me/.local/share/loom/media/20261205-153012042-relay-gpt-image-3f9a-1.png"]}
```

- `urls`：上游给的是链接时一并返回（即梦的约 1.5 小时有效，方舟的有时效）。`problems` 逐张写明没成的：上游没出的那张（如方舟一组图里被拒的一张）与出了但没存下的那张（已扣费，链接还在）；
  有一张出了就不算工具失败，一张都没出才是（并写明别重发）。
- 各家对同一组参数的处理：

  | | OpenAI 与中转 | xAI | OpenRouter | SiliconFlow |
  | --- | --- | --- | --- | --- |
  | `size` | 原样 | 换成 `aspect_ratio`（最接近的比例，差 3% 以上 400）；长边超过 1536 加 `resolution` | 同 xAI | 原样 |
  | 它会悄悄丢掉、因此 400 的 OpenAI 字段 | 无（它自己 400） | `style`、`background`、`output_format`、`output_compression`、`moderation`、`partial_images` | `style`、`moderation`、`partial_images` | `quality`、`style`、`background`、`output_format`、`output_compression`、`moderation`、`partial_images` |

- **方舟**：字段按方舟的出图字段表查，表外的 400；`n: 1` 与 `size: "auto"` 当没写，`n` 更大 400（方舟出一组图用它的 `sequential_image_generation`）。
- **即梦**：取值（清晰度档是否适用于该模型、画幅是否合法等）由 CLI 与服务端判定，不合法时 400，消息是它们给的原因。
  280 秒内没出完：504，消息里带 `submit_id`，可用 `dreamina query_result` 续查。改图没给画幅、也没给宽×高时，按第一张图取最接近的画幅（它不带画幅一律出 16:9）。
- SiliconFlow 改图最多 3 张。

### `generate_video`

提交视频任务，立即返回任务号；成片要几分钟，用 `get_video_task` 查。

| 参数 | 说明 |
| --- | --- |
| `model` | 必填，`kind: video` 的模型 |
| `prompt` | 画面里发生什么 |
| `images` | `[{"source", "role"?}]`，`role` 为 `first_frame` / `last_frame` / `reference_image`；一张没写 `role` 的图是首帧 |
| `videos`、`audios` | 参考视频、音频 |
| `resolution` | 如 `720p`；即梦必填 |
| `ratio` | 如 `16:9`；`adaptive` 表示跟随首帧 |
| `duration` | 秒 |
| `mode` | 即梦扩展：显式指定 `text2video` / `image2video` / `frames2video` / `multimodal2video` / `multiframe2video` |
| `transitions` | 即梦扩展：多图故事的逐段过渡 `[{"prompt", "duration"}]`，N 张图 N−1 段 |
| `upstream_fields` | 方舟自己的字段（`frames`、`seed`、`generate_audio` 等），原样转；`callback_url` 400 |

不写 `mode` 时按形状选：只有文字 → `text2video`；一张图 → `image2video`；首帧 + 尾帧 → `frames2video`；
有视频或音频、或多张无角色的图 → `multimodal2video`；有 `transitions` → `multiframe2video`。

```json
{"task_id": "dreamina~6ad63992-04e2-4849-a3a2-ca693e58588f", "status": "queued"}
```

- 方舟：`mode`、`transitions` 是即梦扩展，400。`multiframe2video` 的模型由即梦 CLI 固定，`model` 只用来选提供方；它不收整体的 `duration` 与 `ratio`（400）。
- 取值由上游判定，不合法时 400，消息是它给的原因；即梦这种提交不扣积分。

### `get_video_task`

参数 `task_id`（`generate_video` 回的）、`output_dir`。

```json
{"task_id": "dreamina~…", "status": "succeeded", "url": "https://…", "file": "/Users/me/.local/share/loom/media/dreamina-6ad63992-….mp4"}
```

- `status`：`queued` / `running` / `succeeded` / `failed`；失败时带 `error`。方舟的 `cancelled`、`expired` 也算 `failed`（`error` 里写明），轮询的一方不会等不到头。
- 成功时把成片存到 `output_dir`，文件名取自任务号；已经存过的不再下载，再查也是同一个文件。存盘失败写在 `save_error`，再查一次会重试。
- 任务号里的提供方不存在：工具出错（404 的原因）。

## 管理接口

都只认本机（`local`），macOS 应用与命令行用它们。

### `GET /`


接入信息。应用的 Connect 页用它生成各客户端的配置片段；这里只给事实，不含片段。

```json
{
  "name": "loom",
  "version": "v0.1.0",
  "base_url": "http://127.0.0.1:8488/v1",
  "mcp_url": "http://127.0.0.1:8488/mcp",
  "auth": false,
  "apis": [
    {"method": "GET", "path": "/v1/models"},
    {"method": "POST", "path": "/v1/chat/completions", "kinds": ["text"], "protocol": "chat"},
    {"method": "POST", "path": "/mcp", "kinds": ["image", "video"]}
  ],
  "models": [
    {"id": "deepseek/deepseek-chat", "kind": "text", "apis": ["/v1/models", "/v1/chat/completions", "/v1/responses"]},
    {"id": "dreamina/seedance2.5", "kind": "video", "apis": ["/mcp"]}
  ]
}
```

- `base_url` 取请求的 `Host` 头拼出来。`auth`：调用方是否要带 Loom 的 API key。
- `mcp_url`：MCP 客户端注册 Loom 用的完整地址，同样取 `Host`；配置里有出图或视频模型才有。
- `apis` 是给调用方用的「密钥」端点，只列配置里有模型能用的：没配图片模型就没有图片端点，没有说 responses 的提供方就没有
  `/v1/responses`。`kinds` 是这个端点服务的模型种类（协议的端点取协议的，如 `/v1/decisions` 为 `decision` 与 `text`），
  省略表示所有模型共用（如 `/v1/models`）；`protocol` 是模型的提供方必须说的协议，省略表示不限。
- `models` 按 `providers.json` 里的顺序；`kind` 为 `text`、`image`、`video` 或 `decision`；`apis` 是这个模型能用的端点
  （种类对得上、提供方说得了），Connect 页照它显示端点与片段，不自己判断。所有模型共用的端点（`/v1/models`）只列给
  在 base URL 下用的模型：只经 MCP 工具用的出图、视频模型只有 `/mcp`，Connect 页据此显示 `mcp_url` 与 MCP 的片段。

### `GET /usage`


`?period=today|7d|30d`，缺省 `today`。

```json
{
  "period": "today",
  "since": "2026-09-26T00:00:00+08:00",
  "bucket": "hour",
  "totals": {
    "calls": 5,
    "errors": 1,
    "in": 1309,
    "out": 194,
    "cache_read": 10,
    "cache_write": 0,
    "reasoning": 40,
    "cost": {"CNY": 1.5, "USD": 0.002},
    "unpriced": 1
  },
  "models": [
    {"name": "deepseek/deepseek-flash", "provider": "deepseek", "calls": 2, "…": "…"}
  ],
  "providers": [
    {"name": "deepseek", "calls": 2, "…": "…"}
  ],
  "clients": [
    {"name": "Claude Code", "agent": "claude-code", "logo": "claudecode", "calls": 3, "…": "…"}
  ],
  "direct": [
    {"name": "Claude Code", "calls": 1669, "…": "…"}
  ],
  "series": [
    {"label": "00:00", "time": "2026-09-26T00:00:00+08:00", "calls": 0, "…": "…"}
  ]
}
```

- `in` 不含缓存命中与写缓存；`out` 含推理（`reasoning` 单列的是其中多少）。
- `cost` 按币种分开，不换算。花费的来源依次是：上游在响应里报的实际花费（OpenRouter、xAI，美元）、`prices` 配的价目、
  文本调用按厂商的按量公开价（models.dev，美元；套餐也按它，即等效计费）；都没有的成功调用计入 `unpriced`。失败的调用只计 `calls` 与 `errors`。
- `series` 在 `today` 时按小时（到当前小时），`7d` / `30d` 按天；没有调用的时段也有点。时段按本地时区划分。
- `hours` 只在 `7d` / `30d` 时有：按星期（周一在前）再按一天里的小时，7 行各 24 格，字段同 `totals`，按本地时区划分。
- `grid` 只在 `today` 时有：7 行各 24 格，字段同 `totals`，按本地时区划分；24 列对应一天 24 小时，上午（00:00–12:00）落在第 1–3 行、下午（12:00–24:00）落在第 5–7 行（每行 20 分钟，第 4 行空置分隔）。
- `clients` 按发来调用的程序分组，名字由请求的 `User-Agent` 认：`claude-cli` 是 Claude Code，`codex` 开头的（`codex_cli_rs`、
  `codex_exec`、`codex_vscode`……）是 Codex，`grok-` 开头的（`grok-shell`、`grok-pager`）是 Grok，`pi` 是 Pi，`loom/<版本>` 是
  Loom 自己的测试（Loom Test）；其余取第一段、去掉版本号（`curl`、`Python-urllib`）；没有 `User-Agent` 的（含 Loom 开始记它之前的调用）
  是 Unknown。认出的编程工具另有 `agent`，即它在 `GET /agents` 里的 `name`，与 `logo`（同 `GET /agents`）；Loom Test 的 `logo` 是
  `loom`、Unknown 的是 `unknown`，应用按它画 Loom 的标志与问号，不按名字认。
- `models`、`providers`、`clients` 按调用数从多到少。`providers` 每项另带 `models`（该提供方下各模型明细，按花费从高到低）与 `series`（与顶层 `series` 对齐的时段数组）。
- `direct` 是本机的 agent 不经 Loom、直接调它们自己的订阅服务用了多少（Claude Code、Codex、Grok、Antigravity，含 Pi 与 Oh My Pi
  登录这些订阅时的调用），按订阅所属的 agent 分组，token 多的在前，字段同 `totals` 并带 `models`、`series`，`today` 另带 `grid`、`7d` / `30d` 另带 `hours`；读自各 agent 自己记的日志，
  不计入上面的任何一项。`calls` 是请求数（Grok 是一轮里调了几次模型）；花费是 agent 自己报的（Grok），否则按厂商的按量公开价；经 Loom 的调用不在这里，已在上面记过。
- `billing` 按付钱的方式把各提供方的调用归成两组，没有调用的一组不列：`pay-as-you-go` 是真花的钱（`prices`、按量公开价或上游报的），
  `plan` 是套餐付的（提供方的预设是编程套餐或方舟 Agent Plan），花费是按量付费的等效价。按当前的配置归，
  删掉的提供方算按量。速度在 `GET /healthz`。

### `GET /calls`


最近调用，新的在前，不含请求体与响应体。`?limit=`（1–500，缺省 50）。`total` 是库里一共存着多少次调用。

- **往前翻页**：`?before=<id>` 只给比这次调用更早的（一页的最后一个 id 即下一页的 `before`），新调用进来时翻过的页不挪动。
- **长轮询**：`?after=<id>&wait=<秒>`（`wait` 最多 60）。有比 `after` 新的调用就立即返回，否则等到有新调用或 `wait` 用完（回空列表）。
  `after` 比库里最新的 id 还大（库被清过或换过）时当作 0。

```json
{
  "calls": [
    {
      "id": 42,
      "time": "2026-12-05T16:52:04+08:00",
      "model": "deepseek/deepseek-chat",
      "provider": "deepseek",
      "upstream_model": "deepseek-chat",
      "from": "chat",
      "to": "chat",
      "stream": true,
      "status": 200,
      "ms": 3420,
      "ttfb_ms": 480,
      "usage": {"in": 1240, "out": 318, "cache_read": 960, "cache_write": 0, "reasoning": 0},
      "cost": 0.0004,
      "currency": "USD",
      "priced": true,
      "error": "",
      "task": "",
      "client": "Codex",
      "user_agent": "codex_exec/0.154.0 (Mac OS 27.0.1; arm64)"
    }
  ],
  "total": 368
}
```

### `GET /calls/{id}`


单次调用，字段同上（`client` 是 `user_agent` 认出的程序，认法同 `GET /usage` 的 `clients`），另有 `req_body`、`resp_body`（各截前 256 KiB；没记录或已过保留天数时没有）。不存在 404。

### `GET /activity`


正在经过 Loom 去上游的请求（`/v1/*` 里调模型的那些），菜单栏图标用它让 logo 在有请求时亮起来。

```json
{"seq": 12, "inflight": 1, "started": 6}
```

- `inflight`：在途的请求数；`started`：Loom 启动以来开始过的请求数，两次轮询之间来去的短请求也数得到；`seq`：每次变化加一。
- **长轮询**：`?seq=<n>&wait=<秒>`（`wait` 最多 60）。`seq` 不是 `n` 就立即返回，否则等到有变化或 `wait` 用完（回当前值）。
  不带 `seq` 立即返回。

### `GET /healthz`


每个提供方一行：名称（`name` 是配置里的，没配就是 id；`title` 是界面上叫它的：配了与 id 不同的名称就用它，
否则用预设（没有预设时拿 id 当预设名）所属套餐的名称，全球站加 ` Global`，如 `Kimi Global`、`Kimi Code`，都不是就是 id）、
`icon`（配置里选了才有）、`logo`（它所属厂商的卡片图标，按预设或 base URL 的主机认出厂商，认不出没有；与 `icon` 无关）、协议（`protocols` 是它说的；`serves` 是调用方能用的：它说的，加上 Loom 替它译成 chat 的 responses）、base URL、模型数、密钥（`keys`：按使用顺序，每把
`{env, note, source: unset | dotenv | env, hint, cooling}`，**不含值**；`note` 是配置里的备注；`cooling` 表示上游刚拒了它、正在歇，下一把顶上），
以及调用记录里的最近一次成功（`last_ok`）、最近一次失败（`last_fail`、`last_error`）与 24 小时的调用数、失败数。
失败只算上游那边的问题：5xx、401、403、408、429；调用方自己的 400 不算。
速度只算 24 小时里成功的流式调用：`ttfb_ms` 是到首字节的时间的中位数，`out_per_s` 是首字节之后每秒输出 tokens 的中位数（输出含推理）；
没有这样的调用时两者都省略。

### `GET /config`


`{version, path, config, keys, presets, tiles, kind_words, icons, warnings}`：

- `config` 是 `providers.json` 原样（手改成了非法 JSON 时为 `null`）；`version` 是内容的哈希，保存时带回来。
- `keys`：配置里出现的每个密钥变量（`key_env` 列表里的每一项）→ `{source, hint}`（同 `/healthz`）。`hint` 是前 3 位与后 4 位（如 `sk-…a1b2`），
  密钥不足 16 位时不给；够认出是哪把，不够拿来用。**从不返回密钥的值。**
- `presets`：预设名 → 协议 → base URL。`icons`：提供方的 `icon` 可选的图标名。`warnings`：当前配置的提醒（如密钥未设）。
- `tiles`：添加提供方的卡片，按界面上的顺序，每家厂商一张（各厂商在 `internal/vendors` 自己的文件里登记）：
  `{id, name, sub, group: official | relay | local, logo, plans}`。`id` 是第一个套餐的预设名；`sub` 是名字旁的小字（如 `Workers AI`），
  `logo` 是内置图标名，没有就省略。`plans` 是这家卖的套餐，按量付费的 API 在前：每个 `{preset, label, name, models, note, resource, token}`，
  `label` 是卡片里区分套餐的字（`API`、`Coding Plan`），`name` 是加成提供方时的名称，`models` 是厂商给编程工具的文档列的模型，
  `note` 是加之前该知道的话，`resource` 是填模板 base URL 的那项叫什么（如 `Account ID`），`token` 表示厂商把密钥叫 API token；
  这几项没有就省略。例：
  `{"id": "moonshot", "name": "Kimi", "group": "official", "logo": "kimi", "plans": [{"preset": "moonshot", "label": "API", "name": "Kimi"}, {"preset": "kimi-code", "label": "Kimi Code", "name": "Kimi Code", "models": ["kimi-for-coding"]}]}`。
- `kind_words`：模型列表没说种类时，按名字猜种类用的词（`provider.GuessKind`），按猜的顺序：
  `[{kind: "image", words}, {kind: "video", words}, {kind: "decision", words}]`。名字（不分大小写）含某个词就是那一种，先中先算，
  都不含是文本。通用的 `image`、`video` 之外，各厂商登记自己模型的名字（如 `seedream`、`sora`、`jev-`）。

### `PUT /config`


`{version, config}`：整份替换 `providers.json`。先校验，校验不过 400 且文件不动，`problems` 列出全部问题；
`version` 对不上 409（文件在界面外被改过）。写入是原子的（临时文件 → fsync → rename），写完立即生效。回 `{version, warnings}`。

### `GET /config/keys/{name}`、`PUT /config/keys/{name}`


`GET` 回 `{name, value}`，只认 `providers.json` 里配过的或 `.env` 里有的密钥变量（其余 404），界面点击小眼睛查看完整密钥时按需调用。

`PUT` 的请求体是 `{value}`：把一把密钥写进 `providers.json` 旁边的 `.env`（0600），其余行与注释原样保留；空值删掉这一行。
该变量由 Loom 进程的环境变量提供时 409：环境变量优先于 `.env`，在界面里改了也不生效。

### `GET /config/api-key`、`PUT /config/api-key`

Loom 自己的 API key，接入页用它显示密钥、填进片段。`GET` 回 `{key}`（没有时为空串）。
与上游密钥不同，它的值会返回：调用方要用它，而且只有本机能问。

`PUT` 的请求体是 `{key}`：写进 `.env` 的 `LOOM_API_KEY`，立即生效；空串关掉鉴权。
含空白 400（`bad_key`）；非本机监听时不许清空，400（`key_required`）。

### `GET /config/recording`、`PUT /config/recording`

是否记录调用的请求体与响应体，记下的保留几天：`{on, days}`，缺省 `{"on": false, "days": 7}`。`PUT` 同形，写进 `.env` 的
`LOOM_RECORD_BODIES`（`1` 为记录）与 `LOOM_BODY_DAYS`，取缺省值的那一行删掉，立即生效；`days` 小于 1 时 400（`bad_param`）。
过了天数只清掉原文，调用记录本身一直留着，用量报表照旧。

### `GET /config/agents`、`PUT /config/agents`

本机装了的编程 agent（命令在 `PATH` 上，或它的目录在），按 `internal/agent/known` 的顺序，各自是否隐藏：
`{agents: [{name, title, logo, hidden}…]}`。`PUT` 的请求体是 `{hidden: [name…]}`，整个名单，写进 `.env` 的 `LOOM_HIDDEN_AGENTS`
（逗号分隔、排序；空名单删掉这一行），立即生效，回同 `GET`；不认识的名字 400（`bad_param`）。
隐藏的 agent 不出现在 `GET /agents`、`GET /limits` 与 `GET /usage` 的 `direct` 里，Loom 也不再读它的额度（不运行它）与日志；
经 Loom 的调用照记，`calls` 与按客户端的用量照旧。

### `POST /config/fetch-models`


拉上游的模型列表，回 `{models: [{id, upstream?, kind?}…]}`。
请求体是 `{provider}`（已保存的提供方），或正在新建、还没保存的：`{preset, resource, key_env, headers, bases}`。
`bases` 以 `providers.json` 的字段名为键（`chat`、`responses`、`anthropic`、`ark`、`images`、`systemone`、`decisions`、`cli`）：
有 `cli` 的是即梦，按这条命令拉；否则从预设的各协议地址起（`preset` 可空：按它认厂商），模板填进 `resource`，`bases` 里给了的协议换成给的地址
（要是 http(s) 的、不能是模板，否则 400 `bad_param`，`param` 是 `bases.<字段>`；去掉末尾的 `/`），仍是模板的协议不算。
一个地址也没有的 400 `bad_body`。例：`{"preset": "azure", "resource": "my-resource", "key_env": "AZURE_API_KEY", "bases": {}}`、
`{"key_env": "RELAY_API_KEY", "bases": {"chat": "https://relay.example.com/v1"}}`、`{"bases": {"cli": "dreamina"}}`。
按提供方所属的厂商拉：

- 兼容 OpenAI 的上游：`GET {base}/models`（按 chat、responses、images 的顺序挑它说的第一种；都不说的 400 `no_model_list`），15 秒超时，回 `id`，再按名字猜 `kind`（含 `image`、`dall-e`、`seedream`、`imagen` 的是
  `image`，含 `video`、`seedance`、`sora`、`veo-` 的是 `video`，含 `jev-`、`clef` 的是 `decision`，其余不写即文本）。只是预填，界面上可改；提供方不说对应的媒体协议时保存会报错。
- Anthropic：说 anthropic 协议的走原生的 `GET {anthropic base}/v1/models?limit=1000`，密钥只放 `x-api-key`，带 `anthropic-version`
  （兼容层的 `/v1/models` 不认 API key）；回的 `id` 同样猜 `kind`。
- TypeSafe：`GET {systemone base}/v1/models`，回 `{models: [{name, …}]}`，都是 `decision`。
- Cloudflare：说 chat 的，`GET …/accounts/<账号>/ai/models/search?task=Text Generation&format=openrouter` 列文本模型；说 systemone 的，
  再加 `clef`、`clef-flash`（`decision`）。预设里没换成自己地址的模板不算它说的协议。
- 即梦：读 CLI 自己的帮助（各生成子命令 `-h` 里 `--model_version` 的取值，合并去重：`seedance1.5pro` 只在 `image2video` 等里有），按方舟的叫法起全名，
  `upstream` 是 CLI 的原名：`5.0Pro` → `seedream-5.0-pro`，`seedance2.0fast_vip` → `seedance-2.0-fast-vip`。

### `POST /config/test`


`{provider}`：用它的第一个文本模型，按 chat、responses、anthropic 的顺序挑它说的第一种，只发一条最短的请求（"Reply with just: ok"，
不限长度：有的模型只认 `max_tokens`，有的只认 `max_completion_tokens`）；没有文本模型就用第一个决策模型，经 `/v1/systemone`
问一道是非题，`detail` 是「是」的概率（`yes: 0.987`）。回
`{results: [{protocol, model, status, took_ms, detail}…]}`；`detail` 是回复或失败原因（与调用方看到的错误消息相同）。

- 一条就够：回得了话，说明密钥与地址都对。`results` 因此只有一项（格式仍是列表，与原来一致）。
- 请求走 Loom 自己的处理流程，和普通调用一样记进调用记录（会计费，几个 token），健康状态随之更新。
- 文本、决策模型都没有的提供方不测：`results` 为空，`note` 说明原因（媒体模型每试一次都要付一张图的钱）。
- 提供方不存在 404。界面上提供方卡片与编辑窗口里的 Test、命令行的 `loom provider test <id>` 都调它。
- 即梦提供方不发请求（出图要花积分），改查 CLI 的状态；还没保存的用 `{cli}`（命令名或绝对路径）。回
  `{results: [], cli: {tool, logged_in, credits, login?, error?, version?, latest?, notes?, update?}}`：
  `tool` 是查的那个 CLI：`dreamina`，或顶替它的 `jimeng-novel`；
  `credits` 是登录时的积分；`login` 是没登录时该跑的登录命令；`error` 是查不了的原因（找不到命令、超时等）；
  `version` 是本机装的版本，远端有更新时 `latest`、`notes`、`update` 给出新版本、更新说明与更新命令；
  `checked_at` 是查的时刻。每次查的结果按命令存在 `providers.json` 旁的 `dreamina-status.json`；带 `cached: true` 就不查，
  立即回上一次的（没查过就没有 `cli`），界面先显示它，再在后台查。

### `POST /config/icons`


`{data}`：上传一张提供方图标，`data` 是图片的 base64。PNG、JPEG、WebP、GIF、SVG，至多 1 MiB，按内容嗅探类型。
存进 `providers.json` 同目录的 `icons/`，文件名取内容哈希（同一张图只存一份），回 `{icon: "icons/<文件>"}`，填进提供方的 `icon` 再保存配置才生效；
这一步不改 `providers.json`。类型或大小不对 400。

### `GET /config/icons/{name}`


读 `icons/` 下的一张图标，只认 `icons/<文件>` 形式的合法文件名，其余 404。响应带 `Content-Security-Policy: default-src 'none'; …; sandbox`：
SVG 里即使带脚本也不会执行。

### `GET /agents`

本机检测到的编程 agent，隐藏了的除外（`GET /config/agents`）：`{agents: [{name, title, logo, protocol, restart, lists, alias_slots?, loom, model, aliases?, own, can_restore, listed?}…]}`。

- `name`：`claude-code`、`codex`、`pi`、`omp`、`grok`；`protocol` 是它对 Loom 说的协议（`chat`、`anthropic`、`responses`），可选的模型按它筛；`restart` 为真时要重启 agent 才生效。
- `loom`：经这个 Loom。这时 `model` 是 Loom 的 `提供方/模型`，否则是它自己配置的模型（空串表示它的默认模型）。
- `lists`：为真的（pi、Oh My Pi、Grok）不切换，而是把 Loom 的模型列进它自己的模型列表，在它里面用 `/model` 选；`listed` 是列了几个，`loom` 即列着，`model` 为空。
- `alias_slots`：它解析的模型别名，经 Loom 时各自钉到一个 Loom 模型（Claude Code 的 `opus`、`sonnet`、`haiku`、`fable`）；别的 agent 没有。
- `logo`：它的图标，`internal/logos` 里的名字（`claudecode`、`codex`、`grok`、`pi`、`omp`），应用按名字画。
- `aliases`：有别名的 agent 经 Loom 时，列出没跟着 `model` 的别名指向的模型。
- `direct`：它有自己的官方服务可回（Claude Code、Codex；pi 没有）；`own`：它自己配置的模型，即还原后的样子；`can_restore`：带官方服务、经 Loom，且 Loom 知道该还原成什么。

### `PUT /agents/{name}`

`{model, aliases?}`：让 agent 改用 Loom 的一个模型（`alias_slots` 里的别名没给或空串就跟着 `model`）；`{restore: true}`：还原它原来的官方配置（只有 `direct` 的 agent，否则 500）。
`lists` 的 agent（pi、Oh My Pi、Grok）只收 `{list: true}`（列进它能用的全部 Loom 模型，替换之前列的）与 `{list: false}`（撤掉，它的默认模型是 Loom 的就一并去掉），收到别的 400（`bad_body`）。
回改后的状态，格式同 `GET /agents` 的一项。模型要是这个 agent 的协议够得着的文本模型，否则 400（`unknown_model`，`param` 指出是哪一个）；
agent 不认识或没装 404。第一次切换前 Loom 记下原值、备份文件。列着的 agent 在配置每次生效后（`providers.json` 或 `.env` 改了）自动重列一次，地址用它已有的。

### `GET /limits`

本机登录了官方订阅的 agent，以及套餐提供方的用量上限；另列按量付费提供方的余额：
`{limits: [{name, kind, title, logo?, plan?, windows: [{minutes, monthly?, used, resets_at?, group?, paused?}…], error?, checked_at?}…], balances: [{name, kind, title, windows: [], balance?: {currency, amount, parts?: [{name, amount}…]}, error?, checked_at?}…], reading}`。

- `kind`：`agent` 或 `plan`。agent 的 `name` 是 `claude-code`、`codex`、`grok`、`antigravity`，命令在 `PATH` 里才列，`logo` 同 `GET /agents`；套餐的 `name` 是提供方的 id（Kimi Code、智谱的提供方，
  用它们自己的 key 查；key 查不出套餐的不列）。`plan` 是套餐名（`Ultra`、`Free`、`SuperGrok`、`Max`）。
- `windows`：每个限额一项。`minutes` 是窗口时长（300 是 5 小时，10080 是一周），`monthly` 为真时是自然月（Kimi Code），`used` 是已用百分比（0–100），`resets_at` 是重置时刻，`group` 是按模型组分开限额时的组名（Antigravity），`paused` 为真时表示该短窗口因同组周限额用满而暂停（`resets_at` 沿用该组的重置时刻）。
- `balances`：`kind` 为 `balance`，`name` 是提供方的 id，用它自己的第一把 key 查（DeepSeek、OpenRouter、Kimi 的 API，按提供方所属的厂商认；Kimi 国际站的是美元）；即梦是 CLI 的积分，不用 key，`currency` 为 `credits`。
  `balance.currency` 是 `CNY` 或 `USD`，`amount` 是剩下的；`parts` 是它的组成：充值与赠送（DeepSeek）、现金与代金券（Kimi），或买的与用掉的（OpenRouter）。
  没读过的只有 `name`、`title`，没有 `balance`。
- `error`：这次没读到（没登录、登录过期、Claude Code 的状态栏还没转来等），这时 `windows`（余额是 `balance`）与 `checked_at` 是上一次读到的，没有就是空。
- 立即回上一次读到的（存在 `providers.json` 旁的 `limits.json`，重启后也在）；没读过的 agent 只有 `name`、`title` 与空的 `windows`。
  上一次已过 5 分钟（或没读过）就在后台再读，`reading` 为真。
- `?wait=1`：等正在进行的这次读完再回。`?fresh=1`：现在就读（离上一次不足一分钟时不读），读完再回。

### `POST /limits/claude-code`

Claude Code 的用量上限只告诉它的状态栏：每次回答后，状态栏命令从 stdin 拿到的 JSON 里有 `rate_limits`（`five_hour`、`seven_day`，
各带 `used_percentage` 与秒级的 `resets_at`，窗口过了就不带）。状态栏命令把这份 JSON 原样 POST 到这里，Loom 取 `rate_limits`，
`GET /limits` 里 `claude-code` 的 `windows` 与 `checked_at` 就是最后转来的；没有 `rate_limits` 的（用 API key 登录、切到了 Loom 的模型）不动上一次的。
不是 JSON 400（`bad_statusline`），否则 204。写接口，带下面的 CSRF 请求头，例如在状态栏脚本里：

```sh
printf '%s' "$payload" | curl -s --max-time 1 -X POST http://127.0.0.1:8488/limits/claude-code \
  -H 'X-Loom-UI: 1' -H 'Content-Type: application/json' --data-binary @- >/dev/null 2>&1 &
```

### 写接口的 CSRF 防护


管理接口（local）的写请求（非 GET）除了「只认本机」，还要求：请求头 `X-Loom-UI: 1`；`Content-Type: application/json`；
有 `Origin` 头时它必须是 `http://` + 本请求的 `Host`。不满足 403，`code: csrf`。
