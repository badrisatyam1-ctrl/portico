# Portico

**公司采购的每一种 AI 能力，都从这一个入口进。**

Portico 是开源的企业 AI 网关。模型、网页搜索、生图、MCP 服务、agent 技能，以及之后的沙盒，都是**插件**。公司统一采购，统一决定谁能用，每次调用都计量。员工在一个目录里找到要用的能力，一条命令接进自己的 agent。

[网站](https://caoergou.github.io/portico/zh/) · [English](README.md) · [架构](docs/architecture.md) · [插件模型](docs/plugin-model.md) · [插件清单](docs/plugin-manifest.md)

> **现状：早期 demo。** 已有可运行的 Go 网关（模拟与真实厂商）、Docker、Compose 和 Helm chart。还不能上生产：状态只在单个进程和本地文件里。

## 试用 demo

```bash
docker compose up --build
# 打开 http://localhost:8080，用 pk-alice-demo（管理员）、pk-bob-demo 或 pk-carol-demo 登录
```

不需要任何厂商密钥就能跑：模拟模型、模拟搜索、模拟生图，以及一个会回显「网关注入了谁的令牌」的模拟 MCP 服务。在 `.env` 里填上密钥即可接入真实厂商（见 `.env.example`）。同一个模型可以由多家供应商提供，网关按顺序选择并自动切换（请求里带 `provider` 对象）；`curl -fsSL localhost:8080/v1/skills/pull.sh | PORTICO_KEY=pk-bob-demo sh` 把你有权限的技能装进本机。Kubernetes 用 `helm install portico deploy/helm/portico`。demo 做了什么、没做什么见 [docs/demo.md](docs/demo.md)（英文）。

## 为什么要做

团队用上 AI agent 以后，密钥和后台会越堆越多：

- 一个模型中转站管模型 key，按 token 计费
- 几个搜索、生图 API，各开各的发票
- MCP 服务在每台电脑上手工配置，有的还把个人令牌贴进配置文件
- 技能和提示词在聊天群里来回复制

简单的问题没人答得上来：谁能用生图？上个月搜索按部门花了多少？哪些 MCP 工具能改我们的文档？有人离职，要吊销哪些令牌？

开源网关管模型流量、MCP 流量，有的（如 [agentgateway](https://agentgateway.dev)）两样都管。仍然散着的是其余部分：从厂商采购的搜索和生图 API、技能，以及「谁能用什么、花了多少」的记录。Portico 把它们放在**同一套身份、同一套授权、同一个计量**之下，每类能力都是插件。

## 它是什么

| 能力类型 | 例子 | agent 怎么用 | 计量单位 |
|---|---|---|---|
| 模型 | Claude、GPT、DeepSeek、Qwen | OpenAI／Anthropic 兼容 API | token |
| 能力 API | 网页搜索、生图、OCR、语音 | MCP 工具、REST 接口，或注入模型请求的替身工具 | 次、张、秒 |
| MCP 服务 | 文档、工单、内部数据 | 一个聚合的 MCP 入口，工具按需取 | 次 |
| 技能 | 代码规范、发版手册 | 技能目录，agent 用到才读 | 读取次数 |
| 沙盒（规划中） | 代码执行、无头浏览器 | 按会话隔离的运行环境，出网流量回到 Portico | 秒 |

**类目**：搜索、生图这类能力各有一个标准接口，每家厂商是背后的一个适配插件。员工要的是「搜索」，用哪家、限流时换哪家、花了多少，由 Portico 处理和记录。

## 核心概念

| 概念 | 含义 |
|---|---|
| **能力** | 员工或 agent 能用的一样东西 |
| **插件** | 提供一种或几种能力的包，用一份清单描述 |
| **供给** | 公司买了什么：厂商 key、套餐、预付额度、单价、出网路线 |
| **授权** | 谁（个人、组、部门）能用哪种能力、额度多少，细到单个 MCP 工具 |
| **计量** | 每次使用一行：谁、哪种能力、多少单位、花了多少 |
| **分发** | 把能力送进 agent：API 端点、MCP 入口、技能目录、客户端配置 |

## 架构

每次调用都走同样五步：**认人 → 查授权 → 预扣额度 → 调插件 → 记计量**。

- **身份只走 OIDC**：接任意 OIDC 身份源，人、组、key、额度由 Portico 自己管。
- **数据面与管理面分成两个程序**：数据面不存状态、可以横向扩；管理面管配置、凭证和账本。
- **按人凭证留在保险箱**：MCP 服务需要员工本人的 OAuth 令牌时，Portico 在每次调用时注入，agent 看不到令牌。

插件按信任分层、数据面为什么用 Go，见 [docs/plugin-model.md](docs/plugin-model.md)（英文）。架构图与细节见 [docs/architecture.md](docs/architecture.md)，插件清单的三个完整例子见 [docs/plugin-manifest.md](docs/plugin-manifest.md)。

## 设计原则

1. **一切皆插件，内置功能也是**。插件关掉就是没有：不列出，也不调用。
2. **边界用标准协议**：OpenAI／Anthropic API、MCP、Agent Skills。会说这些协议的客户端都能接，能添加远程提供方的个人工具也能接。
3. **适配器跑在网关进程外**：某家厂商的适配器出问题，只崩它自己，不拖垮全公司依赖的网关。
4. **所有单位进同一个计量**：token、次、张、秒记在同一本账里，按部门分摊成本只要一次查询。
5. **最小权限到工具**：同一个 MCP 服务的只读工具和可写工具分开授权。

## 路线图

- [ ] 数据面骨架：OIDC 登录、网关 key、模型代理、计量记录
- [ ] 插件清单 v1 与加载器
- [ ] 类目接口：`web-search@1`、`image-generation@1`
- [ ] 聚合 MCP 入口：工具按需取、按人 OAuth 注入
- [ ] 技能目录与分发
- [ ] 能力目录门户：浏览、申请、接入、看自己的用量
- [ ] 管理后台：装插件、录供给、设授权、看花费
- [ ] 沙盒作为一类能力

## 参考与致谢

[models.dev](https://models.dev) 提供模型信息与标价。[magpie](https://github.com/yetone/magpie) 展示了怎么把搜索厂商、MCP 路由和技能路由做成插件，放在同一道 key 限额之下，不过它服务的是一个人的 agent。[Model Context Protocol](https://modelcontextprotocol.io) 与 [Agent Skills](https://agentskills.io) 让边界有了共同语言。许多 LLM 网关和 MCP 网关影响了我们对路由与兜底的设计。

## 参与

现在是设计阶段，改起来成本最低，不会写 Go 也能帮忙：

| 你有 | 可以做 |
|---|---|
| 5 分钟 | [说说你们团队现在怎么管 AI 的使用](https://github.com/caoergou/portico/issues/new?template=use-case.yml) |
| 15 分钟 | [指出设计里的漏洞](https://github.com/caoergou/portico/issues/new?template=design-feedback.yml) |
| 30 分钟 | 为你用的厂商或 MCP 服务写一份清单，放进 [`plugins/`](plugins/) |
| 一个想法 | 到 [Discussions](https://github.com/caoergou/portico/discussions) 开个话题 |

详见 [CONTRIBUTING.md](CONTRIBUTING.md)（英文）和 [good first issue](https://github.com/caoergou/portico/labels/good%20first%20issue)。issue 用中文也可以。

## 致谢

Portico 借鉴了 magpie、DeepSeek Harness 与 Cordis、models.dev、Model Context Protocol、Agent Skills、ToolHive、OpenMeter 以及许多前人的网关。从每个项目学到了什么，见 [ACKNOWLEDGMENTS.md](ACKNOWLEDGMENTS.md)（英文）。

## 许可证

[Apache-2.0](LICENSE)
