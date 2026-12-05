# Nano Notebook

[English](README.md) | [中文](README.zh-CN.md)

给独立研究者和深度学习者用的研究工作台，一切结论以资料为据。在一个有边界的 Notebook 里收集可信资料，围绕这些 Source 提多步问题，每个重要结论都能回到原始证据去核实，而不是依赖模型自己的知识。

Nano Notebook 专注于严谨、有据可查的研究，不做通用聊天。

## 功能特性

- **多格式 Source 导入**：支持上传 PDF、DOCX、PPTX、TXT、Markdown、HTML、YouTube 字幕、音频和图片。每个 Source 都经过一条持久化的处理流水线，并带有分类型的 Evidence Coverage（证据覆盖度）。
- **私有、有据的 Chat**：回答只基于你在 Notebook 中选定的 Source。行内 Citation（引用）把关键论断链接到支撑它的证据。
- **Studio 产物**：从选定的一组 Source 生成一份 Notebook 共享产物，可以是 Report（报告）、Flashcards（记忆卡片）、Mind Map（思维导图）或 Data Table（数据表）。“有据”靠结构保证，而不只是写在 Prompt 里：产物中的每个 section、卡片、节点或行都必须引用一个不可变、已固定（pinned）的 Evidence Set 里的 Source ID；如果被引用的 Source 之后发生变化或已不在该集合中，生成会被拒绝。与 Chat 不同，Studio Output 对 Notebook 的所有成员可见，走和其他功能相同的持久化 Agent/Job 流水线生成，并通过 SSE 实时推送进度。
- **可持久化的 Research Agent**：多步、只读的 Agent Run，刷新页面不会丢进度，可以随时停止、重试或离开页面。持久性靠 Checkpoint 实现：只有在 Action Proposal（行动提案）、已完成的 Action Result（行动结果）或 Final Draft（最终草稿）被接受之后，运行时才写入 Checkpoint；每个 Checkpoint 由稳定的 key 和规范化 JSON 内容的哈希确定。Checkpoint 写入是幂等的：如果在“已提交”和“已确认”之间崩溃，系统会重新比对哈希来对账，而不是重复插入；恢复后的 Attempt 从第一个未被接受的步骤继续。
- **运行时研究子 Agent**：主研究 Agent 在运行中用 `spawn_agent` 自行分派任务。子 Agent 继承主 Agent 固定的模型、工具、Skill 和证据范围，共享预算与截止时间，拥有各自独立的上下文、TODO 和工作区文件。主 Agent 可以继续工作，通过 `list_agents` 或 `wait_agent` 获取终态结果；等待期间会释放 Worker。结果存进 PostgreSQL，以工具结果的形式返回。子 Agent 不能再创建下一层 Agent，也不能互相发消息。每次 Research Run 最多 16 个子 Agent、3 个 scout。
- **先规划、逐条核对论断的 Research**：Planner 先用网页搜索做侦察，必要时通过 `request_user_input` 向成员追问澄清问题，再确定研究计划。长文档交给专门的 reader 子 Agent 阅读。发现记录为 claim card，其中的引文和数字会对照 Source 原文核对；没通过的卡片会重试，仍不通过就丢弃。组装报告时会标出读过但没引用的 Source，以及没有引用支撑的论断。成员可以给运行中的 Agent 发引导消息，Agent 在下一次决策时收到。
- **研究用 Python 沙箱**：研究 Agent 可以调用 `run_python` 做计算和表格分析。每次调用都在一个全新、断网的 E2B 微型虚拟机里运行，沙箱里没有任何 Nano 凭证，只拿到指定的工作区文件。程序写到 `output/` 的文本文件会作为 `data/` 工作区文件存入 Checkpoint，崩溃回放后状态一致。未设置 `NANO_E2B_API_KEY` 时，模型看不到这个工具。
- **Prompt Catalog 与版本管理**：每一条面向模型的指令都是不可变的 `PromptVersion`（identity + version + contract + content，按内容的 SHA-256 寻址）。某个版本一旦被 Agent Run 采用，数据库就拒绝任何修改或删除，并把实际使用的版本固定在这次运行上。Prompt 一直在演进，但每次运行的行为仍可复现、可审计。当前 Prompt 在 `internal/promptcatalog/prompts`；退役的版本（包括旧的 Source Discovery planner）在 `internal/promptcatalog/archive/prompts`，固定了旧版本的运行仍能解析到它们。
- **按角色共享 Notebook**：邀请 Viewer（查看者）和 Editor（编辑者），权限模型参照企业级产品。Source 共享，每个成员的 Chat 历史各自私有。
- **段落级 Citation**：事实性论断和综合结论都必须带行内 Citation，点开直接定位到原始 Source 的对应段落。

## 技术栈

| 层 | 技术 |
| --- | --- |
| 后端 | Go 模块化单体，PostgreSQL、Qdrant、Kafka、ClickHouse、Redis |
| 对象存储 | S3 兼容：本地用 SeaweedFS，生产用 AWS S3 |
| 前端 | React 19、TypeScript、Vite、Tailwind CSS 4、shadcn/ui |
| 模型网关 | Bifrost：经 OpenRouter 调用 Qwen 和 DeepSeek V4，Gemini embedding，Cohere rerank |
| CI/CD | GitHub Actions、Amazon ECR、EC2 |
| 可观测性 | Durable Agent Trace（自研 Collector）、OpenTelemetry（Trace）、Prometheus + Grafana（Metrics） |

## 可观测性

Nano 有三套可观测性手段，分别回答三个问题：这一次 Agent Run 里到底发生了什么（Durable Agent Trace）；这一次请求在各服务之间发生了什么（OpenTelemetry Trace）；整个系统是否健康（Metrics）。

### Durable Agent Trace

每次 Agent Run 对应恰好一条 Trace 和一个根 Trace Span，还原这次运行的每一次执行尝试：Model 调用、Action（工具 / 检索调用）、Job attempt、Agent execution 都作为子 Span 挂在它下面。与普通链路追踪不同，这条 Trace **必须记录，不采样，不过期**：它是产品本身依赖的持久记录，不只是调试工具。

- **Exporter**：`internal/agentobs/otelbridge` 把 Agent 运行时内部的 span/event 记录转成 OpenTelemetry SDK 的 Span，经 OTLP 发到 Jaeger，和系统其他部分一起做可采样的通用请求追踪。
- **存储与 Collector**：Control Plane 和 Worker 把同一份运行时记录发到 Kafka，由 `agent-trace-processor`（`cmd/agent-trace-processor`、`internal/agenttraceprocessor`）写入 ClickHouse 的 `nano_observability` 库，与业务用的 PostgreSQL 完全分开。独立的 `nano-collector` 服务（`cmd/collector`、`internal/collector`）基于这份数据提供查询，应用内的 Trace Dashboard 就从这里读。也正因为有这份独立记录，Research Agent “刷新后接着跑”的行为事后可以单独核查。
- **Trace Dashboard**：应用内、按权限开放（`platform.trace.read`）的视图，包括 Overview（概览）、**Trace Tree**（可折叠的嵌套 Span 调用树，节点为 Model call / Action / Job attempt / Agent execution，各带状态和耗时）、Timeline（时间线）、Inspector（检查器）、Attributes（属性）、Events & Links（事件与关联），以及一个查看敏感 Span 内容、带审计记录的 Replay（回放）视图（`platform.trace.replay`）。

### OpenTelemetry Trace 与 Metrics（Prometheus + Grafana）

- **Trace**（OpenTelemetry，经上面的 Exporter 输出）：按请求完整回放一次 Agent Run 内部发生的事：模型调用、工具调用、检索步骤和决策。
- **Metrics**（Prometheus + Grafana）：汇总整个系统的运行状况，性能回退在看板上就能看到，不用等用户反馈。覆盖：
  - **任务成功率**：按任务类型区分完成 / 失败 / 取消
  - **错误归因**：每次失败都归到一个具体类型（模型、工具、检索、存储等），而不只是一个笼统的错误计数
  - **延迟**：把请求耗时拆成排队、模型调用、工具执行、检索、端到端几个阶段，慢请求能定位到具体阶段
  - **内存 / goroutine 泄漏检测**：对进程的实时堆内存和 goroutine 数量设指标和告警，泄漏在告警阶段就被发现，而不是等到 OOM

本地 Compose 环境默认带 Jaeger、Prometheus 和 Grafana：`make start` 会把它们和其他服务一起启动，看板地址是 `http://localhost:53000`。生产环境跑的是不含这三者的精简栈（`OTEL_TRACES_EXPORTER=none`），Durable Agent Trace 不受影响；需要时在上面叠加 `infra/compose/compose.prod.full.yaml` 即可恢复。

## 快速开始

### 前置依赖

- Go 1.26.4+
- Node.js 22+
- Docker

### 环境搭建

```bash
# 启动依赖服务（PostgreSQL、Kafka、ClickHouse、SeaweedFS、Qdrant、Bifrost 等）
make bootstrap

# 执行数据库迁移并写入种子数据
make migrate
make seed

# 启动 Control Plane、Worker 和 Web 开发服务器
make start
```

其他常用命令：

```bash
make stop       # 停止所有服务
make reset      # 重置到干净状态
make health     # 检查服务健康状况
make test-go    # 运行 Go 测试
make test-web   # 运行前端测试
make test-eval-scripts  # 运行 agent/RAG 评测脚本的测试
make ci-changes # 预览当前分支会触发哪些 CI 套件和服务部署
```

Web Reader、Document Renderer 和 Source Map Parser 各有自己的 `make test-*` 命令。

## CI 与部署

- **CI**（`.github/workflows/ci.yml`）：`scripts/ci-changes` 把一段提交范围映射到测试套件（Go、Web、Web Reader、Document Renderer、Source Map Parser、Eval Scripts）。每个套件只在相关代码改动时运行，最后汇总成一个 `CI passed` 检查。Go 服务按 `go list -deps` 计算依赖，共享包的改动会选中所有链接它的服务。
- **部署**（`.github/workflows/deploy.yml`）：push 到 `main` 后等 CI 通过，只重新部署自上次*成功*部署以来有改动的服务。有改动的镜像重新构建并推送到 ECR，没改动的直接从已部署的提交重新打 tag。`infra/compose` 或 workflow 本身的改动会触发全量部署。EC2 主机只在部署时启动，部署完就关停。
- **生产环境**：`infra/compose/compose.prod.yaml` 通过 EC2 实例角色访问 AWS S3（`NANO_S3_CREDENTIALS=aws`），Kafka 只有一个 broker。`infra/aws/setup-s3` 负责创建 bucket、CORS 规则和实例角色。

## 项目结构

```
cmd/            应用入口（Control Plane、Worker、Collector 等）
internal/       Go 包：Agent、Chat、Source、Retrieval、Notebook、Studio 等
web/            React + TypeScript 单页应用
docs/           产品调研、技术架构与 sprint runbook
infra/          基础设施定义
evals/          评测用例与评测框架（由 scripts/agent-eval 驱动）
scripts/        引导、迁移与运维脚本
```

## 文档

- [产品需求](docs/product-discovery/REQUIREMENTS.md)
- [产品调研与决策](docs/product-discovery/DISCOVERY.md)
- [技术架构](docs/technical-architecture/ARCHITECTURE.md)
- [架构术语表](docs/technical-architecture/CONTEXT.md)
- [Sprint runbook](docs/implementation/)
- [第三方声明](docs/third-party-notices.md)

## License

MIT © 2026 Xinyu Huang，详见 [LICENSE](LICENSE)。
