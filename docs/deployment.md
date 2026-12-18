# GeoLook 容器部署

使用 Dockerfile 构建应用，提供 PostgreSQL 连接串 `DATABASE_URL` 和看板令牌 `GEOLOOK_TOKEN`。把 `/app/work` 挂载到持久卷，备份时同时保存数据库和工作卷。

实例地址、账号及主机目录由部署方单独管理。安装步骤见 [README](../README.md)。
