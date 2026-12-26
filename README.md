# GeoLook

简体中文 · [English](README.en.md) · [日本語](README.ja.md)

**当用户向 AI 询问一类产品时，它会提到你的品牌吗？回答里引用了谁的网页？**

GeoLook 是一套可以自己部署的生成式引擎优化（GEO）工具。你可以用同一批问题对比不同 AI 引擎的回答，检查官网是否提供了清楚、可引用的事实，再用下一轮采样验证修改后的变化。

例如，你做的是项目管理软件，用户常问“哪些工具能在断网时编辑任务？”如果回答只推荐竞品，可以从样本中查看被引用的原文，再检查自己的帮助页有没有写清离线能力、适用版本和限制。补齐说明后，用同一问题复测，保留前后两次回答作为依据。

![GeoLook 总览，展示品牌提及率、引用来源和待办事项](docs/screenshots/overview.png)

## 你能得到什么

| 想弄清的问题 | 去哪里看 | 接下来可以做什么 |
| --- | --- | --- |
| 哪些问题提到了我和竞品？ | 引擎表现、样本库 | 按市场和引擎查看完整回答及引用链接 |
| 官网页面能被读取和理解吗？ | 站点体检、品牌事实库 | 检查抓取规则、页面正文、结构化数据和事实缺口 |
| 哪些页面值得先改？ | 差距诊断、行动计划 | 按优先级分派工单，核对每项验收条件 |
| 如何跟进改动？ | 内容工作台、效果验收、报告与交付 | 审核 FAQ、JSON-LD 等草稿，复查页面，导出诊断报告、优化方案和执行方案 |

## 在本机启动

准备 Git、带 Compose v2 的 Docker 和 OpenSSL。下列命令适用于 Bash、zsh 等终端。Compose 会一起启动应用和 PostgreSQL 16。**首次体验无需模型 API 密钥。**

```sh
git clone https://github.com/kanadeblisst00/geolook.git
cd geolook
cp .env.example .env
openssl rand -hex 32
openssl rand -hex 32
```

打开 `.env`，把第一次生成的值填入 `GEOLOOK_DB_PASSWORD`，第二次的值填入 `GEOLOOK_TOKEN`。两者分别用作数据库密码和看板访问令牌。保存后运行以下命令。

```sh
docker compose up -d --build
docker compose exec app geolook db status
```

打开 [本地看板](http://127.0.0.1:8765)，输入 `GEOLOOK_TOKEN` 的值。默认只有本机能访问看板，数据库不映射到宿主机端口。

- 查看启动进度可运行 `docker compose ps` 和 `docker compose logs --tail 50 app db`。
- 停止服务用 `docker compose down`，再次启动用 `docker compose up -d`。数据保留在命名卷中。
- 使用现有 PostgreSQL、从源码运行或配置 Gitea 自动构建，请看[部署指南](docs/deployment.md)。

## 做一次有对照的诊断

1. **接入品牌。** 在首次引导里输入有权抓取的官网地址、品牌名和目标市场，点击「创建并开始自动引导」。已有项目可以在「设置」里接入新品牌。
2. **确认事实和问题。** 打开「品牌事实库」，逐条核对产品能力、价格和适用范围。到「问题库」加入几个买家会问的具体问题，先用不含品牌名的问法测试自然提及。
3. **采集回答。** 可以先手工收集，或配置一个引擎做小规模采样。回到「样本库」查看原始回答、引用页面和采样日期。
4. **修改并复测。** 从「行动计划」挑一项能验收的改动，审核后更新自己的网站。用「效果验收」检查页面，再用相同问题、引擎和采样方式比较前后结果。

| 采样方式 | 如何开始 |
| --- | --- |
| 手工录入 | 从「报告与交付」导出人工采样表，把包含引用链接的完整回答填入对应的 `answer` 区块，再导入填好的表格。也可选用 [Chrome 采样助手](extension/README.md)。 |
| 模型 API | 在「设置 → 引擎与密钥」中配置目标市场的引擎，按需发起采样。自动推导和采样可能把网页正文或问题发送到模型服务，并产生费用。 |

**读懂结果。** 没有回答样本时，站点体检仍可用，暂时无法判断品牌提及率。计算总体提及率时会排除问题中已有品牌名的样本。API 与网页端的答案可能不同，少量样本也会波动。建议保留原文并观察多轮变化。详见[采样与指标口径](references/method.md)。

## 用命令行复现

将示例网址替换为自己的站点。以下命令新建 `demo` 项目，最多抓取 5 页，跳过模型推导和自动采样，再把三份交付物复制到当前目录的 `demo-reports/`。

```sh
docker compose exec app geolook new --url https://example.com --name Demo --slug demo --market cn --max-pages 5 --skip-llm --no-sample
docker compose exec app geolook status --slug demo
docker compose cp app:/app/work/demo/deliverables ./demo-reports
```

配置引擎、核对问题后，复用同一项目，每个引擎先试 3 题。

```sh
docker compose exec app geolook autopilot --slug demo --limit 3
docker compose exec app geolook report --slug demo
```

没有独立官网时，可用 `geolook init --no-site --name Demo --slug product --materials "产品介绍正文"` 建立项目。请将示例正文换成详细的品牌和产品资料。运行 `docker compose exec app geolook --help` 查看全部命令。

## 数据与贡献

项目设置、模型密钥和回答样本保存在 PostgreSQL，报告和生成的文件位于 `/app/work/<项目标识>/`。请同时保护数据库和文件卷。发布内容需人工触发，使用前请核对事实、授权和引用来源。

欢迎在 [Issues](https://github.com/kanadeblisst00/geolook/issues) 提交可复现的问题。请先移除日志、截图中的令牌、数据库连接串和客户资料。开发与隔离测试步骤见[部署指南](docs/deployment.md)。

本仓库基于 [aigclink/geolook](https://github.com/aigclink/geolook) 开发，采用 Go 和 PostgreSQL 实现。感谢上游项目及贡献者，沿用 [MIT 许可证](LICENSE)。
