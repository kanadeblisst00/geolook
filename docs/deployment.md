# 部署与维护

[返回快速开始](../README.md) · [English](../README.en.md) · [日本語](../README.ja.md)

## 用 Docker Compose 启动

按 [README](../README.md) 创建 `.env`。在仓库根目录运行命令，首次启动会构建本地镜像、等待 PostgreSQL 就绪并自动执行建表迁移。

```sh
docker compose config --quiet
docker compose up -d --build
docker compose ps
docker compose exec app geolook db status
```

| 配置项 | 使用方式 |
| --- | --- |
| `GEOLOOK_DB_PASSWORD` | Compose 用它初始化新数据库并构造应用的连接串。用 `openssl rand -hex 32` 生成，避免 URL 特殊字符。已有数据卷的密码不会随 `.env` 自动更换。 |
| `GEOLOOK_TOKEN` | 看板访问令牌。单独生成，在登录页面输入。容器内部监听所有接口，应用会拒绝不带令牌的非回环监听。 |
| `DATABASE_URL` | 直接运行二进制时填写。Compose 自动构造指向服务名 `db` 的连接串。容器中的 `127.0.0.1` 指向容器自身。 |
| 模型与发布密钥 | 在「设置」中配置并保存在 PostgreSQL。Compose 只传入应用启动所需的参数，宿主机的 `.env` 不会挂载到应用容器。 |

[compose.yaml](../compose.yaml) 只向宿主机的 `127.0.0.1:8765` 发布看板端口。若宿主机已占用该端口，可以把映射改为 `127.0.0.1:8877:8765`，随后通过 8877 访问。远程使用可通过 SSH 转发到服务器的回环端口，或在受控入口配置 HTTPS 和访问控制。请勿在 URL、截图或工单中填写令牌。

## 从源码运行

准备 Linux 或 macOS、Go 1.27.1 或更高版本，以及已创建的 PostgreSQL 数据库。项目的后台任务依赖 Unix 进程接口，Windows 用户可以使用 Linux 容器。数据库用户需有权在目标数据库中建表及执行迁移。

1. 将 [环境变量示例](../.env.example) 复制为 `.env`，取消 `DATABASE_URL` 行的注释，填写实际连接串。远程数据库请按服务方要求设置 TLS。示例中的 `sslmode=disable` 仅供本地隔离环境使用。
2. 在仓库根目录执行以下命令。首次运行 `db status` 也会检查并应用迁移。

```sh
go build -o geolook ./cmd/geolook
./geolook db status
./geolook ui --no-open
```

本地默认监听 `127.0.0.1:8765`。使用 `ui` 启动看板，`serve --slug <项目标识>` 会执行一轮项目任务。源码运行时，README 里的 `docker compose exec app geolook` 可替换为 `./geolook`。

`DATABASE_URL` 和 `GEOLOOK_*` 属于启动配置，进程环境优先于仓库根目录的 `.env`。当 `app_settings` 表为空时，程序会从本地 `.env` 导入非空的其他设置。请使用项目专用的配置文件，后续通过看板更新密钥。

## 备份与升级

- **数据库**保存配置、凭证、项目和采样记录。**工作卷**保存报告、生成资产与交付包。请在任务结束后备份两者，另行安全保管 `.env`。不要把备份放入源码目录。
- 升级前先在独立环境验证备份可恢复。更新代码后运行 `docker compose up -d --build`，再核对 `db status`、项目列表和最近的报告。
- `docker compose down` 保留数据卷。加上 `-v` 会删除数据库和工作卷。若迁移后需要回退，请同时考虑数据库结构和应用版本的兼容性。

## 开发与回归测试

在原生 Linux 架构、Docker、Bash 和 Python 3 可用的环境中，可以使用仓库自带的隔离回归脚本。它需要本地已有 PostgreSQL 测试镜像，测试期间会创建独立网络和临时数据库。

```sh
docker pull postgres:16-alpine
docker build -t geolook:local .
bash scripts/test_in_docker.sh geolook:local
```

脚本会运行 `go vet`、带竞态检测的 Go 测试，再验证迁移、数据库状态、看板和 API。如果直接执行 `bash scripts/run_go_tests.sh`，需先将 `TEST_DATABASE_URL` 指向专用的、可丢弃的测试库。不要使用生产连接串。

## Gitea Actions

保留两条 Gitea 工作流。GitHub 用户可直接从源码构建，无需访问任何私有镜像仓库。

| 工作流 | 触发条件和工作内容 |
| --- | --- |
| [代码回归检查](../.gitea/workflows/tests.yml) | 分支推送、同仓库 PR 或手动触发，在 amd64 Runner 构建并运行隔离回归。 |
| [发布 Docker 镜像](../.gitea/workflows/docker-release.yml) | 推送 `v*` 版本标签或手动指定版本。在原生 amd64 和 arm64 Runner 分别构建、测试，按摘要上传并拉回验证，再创建和核对多架构清单。 |

发布时默认使用 Gitea 服务地址的主机及端口，镜像路径取仓库的 `所有者/仓库名` 并转成小写。若容器注册表使用独立域名或自定义路径，在 Gitea Actions 仓库变量中设置 `REGISTRY`（主机名及可选端口）和 `IMAGE_NAME`（不带标签的镜像路径）。登录用户沿用仓库所有者。

检出使用 `GITEA_TOKEN`，镜像推拉使用 `REGISTRY_TOKEN`。令牌通过 Gitea Secrets 提供。Runner 标签、基础镜像版本及工具要求以工作流为准。只让受信任的代码访问有 Docker 权限的 Runner。
