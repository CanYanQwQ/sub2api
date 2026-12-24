# 个人版部署与更新指南

本目录随 `CanYanQwQ/sub2api` 维护，默认程序、Compose 镜像、安装脚本及辅助运行时来源均为个人仓库。完整流程见[中文维护教程](../docs/personal-maintenance.md)，版本关系见[源码基线记录](../docs/upstream-baseline.md)。

- 个人仓库：[CanYanQwQ/sub2api](https://github.com/CanYanQwQ/sub2api)。
- 程序与校验文件：[GitHub Releases](https://github.com/CanYanQwQ/sub2api/releases)。
- 镜像：`ghcr.io/canyanqwq/sub2api`。
- 个人 1.0 系列的首个完整程序版本为 `1.0.0`，标签为 `v1.0.0`。以下版本示例以对应个人 Release 和镜像已经发布为前提。

**已有生产站点直接看“已有站点更新”，不要为了升级重新执行全新安装流程。** 构建由自己的电脑或 GitHub 托管运行器完成，生产服务器只下载并运行正式产物。

## 已有站点更新前

1. 找到实际部署目录、Compose 文件和服务名，核对运行程序版本与镜像版本，不只看镜像标签。
2. 备份数据库、原有 `.env`、持久化配置、当前程序/镜像版本，以及实际数据卷或目录的映射记录。备份不要上传公开仓库。
3. **保留原有 `.env`、`data`、PostgreSQL 和 Redis 的挂载及命名空间**，不重新生成已有密钥，不替换整个部署目录。已有数据库密码、JWT 和加密密钥不能按新安装方式随意重建。
4. 阅读目标 Release 说明，评估数据库迁移、停机窗口和在途请求；共享数据库/Redis 的多实例还要检查版本和租约配置兼容性。

不要通过重新安装、清空数据库或删除数据卷来处理应用升级问题。禁止执行 `docker compose down -v`；不要清空数据库、数据库目录或全库刷新 Redis。

## 全新 Docker 安装

仅适用于尚未部署的**空目录和新环境**。先确认已有 Docker 与 Compose，再下载个人仓库的准备脚本，阅读后执行：

```bash
curl -fL https://raw.githubusercontent.com/CanYanQwQ/sub2api/production/deploy/docker-deploy.sh -o docker-deploy.sh
less docker-deploy.sh
bash docker-deploy.sh
```

准备脚本会在当前目录生成 `docker-compose.yml`、`.env` 及应用/数据库/Redis 数据目录。它不是已有站点的更新脚本。脚本输出和初始化日志可能含敏感初始化信息，应私下保管，不要粘贴到公开 Issue 或构建日志。

启动前检查 `.env`，在生成的 Compose 中核对个人镜像来源，并建议使用明确版本：

```yaml
image: ghcr.io/canyanqwq/sub2api:1.0.0
```

```bash
docker compose up -d --no-build
docker compose ps
```

默认可通过 `http://localhost:8080` 访问；端口以实际配置为准。生产入口的域名、HTTPS 和反向代理按自己的部署要求另行设置，数据库和 Redis 不应因部署应用而对公网开放。

如果选择手动准备文件，必须从个人仓库取得相匹配的模板；`docker-compose.local.yml` 使用本地目录，`docker-compose.yml` 使用命名卷。两种持久化方式不要在已有站点上未经迁移就互换。

## 已有 Docker 站点更新

完成前面的备份和兼容性检查后，仅将应用的 `image` 改为已发布的个人新版本，例如：

```yaml
image: ghcr.io/canyanqwq/sub2api:1.0.1
```

在原部署目录使用原 Compose 文件，仅更新应用服务：

```bash
docker compose pull sub2api
docker compose up -d --no-deps --no-build sub2api
docker compose ps sub2api
curl -f http://localhost:8080/health
```

上例假设文件是默认的 `docker-compose.yml`、服务名为 `sub2api`、端口为 `8080`。实际文件名不同时，为命令指定正确的 `-f` 文件；服务名和端口也应按原部署调整。不要覆盖自己的数据库、Redis、网络与资源设置，不要无故重建其他服务。

### 后台左上角一键更新

本分支的后台检查更新、历史回滚及重新登录辅助运行时下载跟随个人仓库的 Release。完整 Release 同时包含程序压缩包、`checksums.txt` 和镜像；发布源码提交本身不等于站点已有新版本。

管理员可在后台左上角版本入口检查并安装个人正式版本，按页面提示完成重启和验收。这条路径替换运行程序，**不会同步修改 Compose 的镜像标签**。

例如容器内已更新到 `1.0.1`，但部署文件仍指向 `1.0.0` 镜像，之后重建容器就会重新使用 `1.0.0`。Docker 站点应同时维护正确的镜像版本记录，避免误回退。

## 二进制安装与更新

二进制方式需要自行准备隔离且安全配置的 PostgreSQL、Redis 与持久化目录。安装助手从个人 Release 下载已经编译的程序和校验文件，不应在生产服务器编译源码。

全新 Linux 环境可先下载并阅读个人安装助手，再明确执行安装：

```bash
curl -fL https://raw.githubusercontent.com/CanYanQwQ/sub2api/production/deploy/install.sh -o install.sh
less install.sh
sudo bash install.sh install --version v1.0.0
```

按助手及首次设置页面填写自己的配置，不使用公开的默认密码，不把真实连接信息提交 Git。默认 systemd 服务参考 [sub2api.service](sub2api.service)，实际安装路径、账号和监听端口以自己的配置为准。

已有二进制部署在备份和兼容性检查后，可使用后台一键更新；如果使用已核对来源的安装助手，应明确执行升级命令，而不是重新初始化：

```bash
sudo bash install.sh upgrade --version v1.0.1
```

手工下载时，从个人 Release 选择准确系统与架构的程序压缩包，核对 `checksums.txt` 后再按既有服务方式替换、重启。不要混用上游同名版本或不同提交的辅助文件。

## 验收与回退

健康检查通过只说明服务可响应。还应验证登录、模型广场 V2、账号添加/编辑、reasoning ID 开关、API 请求、计费及错误记录，并确认数据库/Redis 隔离与数据仍正常。

异常时停止更新其他站点，保留错误证据。程序回滚或旧镜像不会自动回滚数据库迁移，必须先确认兼容性；恢复数据应使用已验证的备份恢复方案，不临时试验删除命令。

## 保留的专项技术参考

本指南是个人版的主要安装和更新入口。以下文档保留上游技术细节，涉及仓库地址或发布来源时仍以本个人指南为准：

| 场景 | 参考 |
| --- | --- |
| 反向代理与可信客户端 IP | [Docker 可信代理](../docs/docker-trusted-proxies.md)、[网页认证 IP 防护](AUTH_IP_GUARD.md)、[边缘安全](EDGE_SECURITY.md) |
| 受管重新登录辅助进程 | [受管 Worker](MANAGED_WORKER.md) |
| 多节点流量与升级验收 | [多机部署](traffic/README.md) |
| 可选 Kubernetes / K3s | [上游技术参考](kubernetes/README.md)，不是本个人版的默认部署教程 |
| 可选 Apple container | [上游技术参考](APPLE_CONTAINER.md) |
| 历史迁移与并发槽位 TTL 边界 | [本分支基线对应的上游部署说明](https://github.com/ranxi2001/sub2api/blob/fd19f633053d818341842a691b4704ce0760a318/deploy/README.md)，仅核对技术边界，不照用其中的旧仓库安装地址 |

环境选项见 [.env.example](.env.example)，配置结构见 [config.example.yaml](config.example.yaml)。示例仅作模板，真实配置和数据始终留在私有运行环境。
