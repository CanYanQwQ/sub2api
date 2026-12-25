# 给朋友的 AI Agent 的提示词

请直接复制以下内容给 AI，并让它定位这个提示词旁边的统一交接目录：

---

你要在我这台电脑上编译 Sub2API 1.0.2，并把最终结果作为一个 ZIP 文件交回。不要上传 GitHub，不要登录或连接任何生产服务器，不要更新网站，不要获取或使用生产数据库、账号池或 API 凭据。

如发送者另行提供了源 ZIP 的 SHA256，先核对压缩包，再完整阅读 `README.md`、`SOURCE_MANIFEST.json` 和 `source/tools/release-handoff/` 下的构建脚本。统一目录包含固定提交的完整源码，`SOURCE_MANIFEST.json` 中的 `version` 应为 `1.0.2`，`sourceCommit` 是唯一允许构建的来源。不要拉取其他分支、升级依赖、修改版本或重新生成业务代码。源目录没有 `.git` 是正常情况，不要制造 Git 提交冒充来源。

使用本机 Linux 或 Ubuntu WSL 和本地 Docker Engine。先核对 Go 版本与 `source/backend/go.mod` 完全一致，Node 22、pnpm 9、Python 3.12+、PyYAML 6.0.3、golangci-lint 2.14.0、Git、Make、Bash、GNU coreutils 和 redis-server 已安装。本地 Docker 必须可以构建并执行 Linux amd64、arm64；缺少工具、跨架构模拟、磁盘不足或需要安装软件时先问我，不得静默跳过，不要借用远程服务器或远程 Docker。依赖可以从其公开来源下载，不需要我的 GitHub Token、SSH 密钥或任何真实业务凭据。保留脚本的独立 HOME、Docker/npm/Git 配置，禁止复用宿主机 registry 登录，禁止给构建加入生产环境变量或真实凭据。

在统一交接目录中执行：

```bash
python3 source/tools/release-handoff/build.py --bundle "$PWD" --output /本机空间充足的目录/sub2api-build-output --jobs auto
```

把输出路径替换成本机实际目录，必须位于交接目录之外。这台目标电脑为 Ryzen 7 9800X3D（8 核 16 线程）、48 GB RAM，SSD 约剩 600 GB，请以尽可能全速的本地构建为目标，保留默认 `--jobs auto`。质量门禁和前端先按必要依赖完成，然后直接同时启动 5 个 Go 编译和 2 个运行包构建任务；Linux 对应程序打包完成就立即构建其 Docker 镜像，不等其他平台。全部构建结束后执行 native smoke 与数据库迁移验证。

脚本给各 Go 进程分配 CPU 与堆预算，为同时运行的 Docker 阶段预留内存和宿主机余量，缓存共享但输出日志独立。资源充足时两份运行包、两份镜像都可同时运行，不要人为固定两路或给每份编译限定 4 GB。先确认 Linux/WSL 能看到 16 个逻辑 CPU 和充足内存，本地 Docker 也获得足够资源。若 WSL/Docker 配额偏低，请明确提醒我并征得同意后调整，不能悄悄保持低配限速；如果实际资源不足或出现资源错误，可以保护性降低并发，必须记录原因，不要无脑造成内存溢出。

脚本会校验所有源码文件哈希，在独立工作副本构建；只创建本次随机标记的本地 PostgreSQL 18.1、Redis 测试容器，端口仅映射本机回环地址。禁止把环境变量指向生产数据库。不要改变清理范围，不要删除其他数据库、镜像或容器。

必须执行脚本中的质量门禁，不得删除测试、改断言、关闭 lint、跳过支付/退款、头像严格验证/邮箱保护、租户隔离、管理路由权限策略覆盖、推理 ID、上游 IPv6、分站可空倍率、迁移或一键更新/回退测试。`test-manifest.json` 列出的用例（包括 `TestRechargeLeaderboardAvatarValidation` 和 `TestAdminRoutePolicyCoverage`）必须真实通过而不是 skipped。其他环境专用 skipped 项要如实保留，不能说成已验证。全部成品必须在本机从这份源码新构建，不能拿旧包改名或导入其他成品。需要嵌入正式前端，产出五个平台标准程序包、两个 Linux 重新登录运行包、两个 Linux Docker 镜像归档，以及两层正确的 `checksums.txt`。

两种架构的 Docker 镜像必须来自本次 Linux 程序和原始 `Dockerfile.goreleaser`，由本地 Buildx `--load` 新构建，绝不能 `--push`。每种架构都必须完成原生 IPv6 依赖、文件能力和非 root 命令的离线容器 smoke，确认镜像平台、版本、来源提交及最终 `/app/sub2api` 的 SHA256 与相应程序包一致。临时 smoke 的 `--network none --cap-add NET_ADMIN` 只用于检查依赖，不要修改网络或应用到生产环境。跨架构检查失败就交回诊断，不能把缺少验证写成通过。

出现错误就判定本轮失败，保留原始日志，等待脚本中已经启动的图任务收尾，再返回生成的 `FAILED` 诊断 ZIP 并说明原因。Docker 预留是调度预算而非容器硬内存上限；资源不足也必须如实报告。不要为获得成功状态擅自修改业务源码、替换上游版本、删除功能或上传半成品。需要代码修复时，仅提出 patch 和原因，交回原维护者审查后再重新领取源码包。不要伪造测试通过或把旧版本改名当新版本。

成功后运行 `verify_return.py`，传入最终 ZIP 和原始 `SOURCE_MANIFEST.json`，确认全部校验通过。最终只需把 `sub2api_1.0.2_return_<随机号>.zip` 发给我；它必须包含真实 `manifest.json`、`artifacts/` 的 7 个标准归档与标准校验文件、`images/` 的 amd64/arm64 Docker tar、根目录校验文件和脱敏构建/测试日志。镜像不能放进 `artifacts/`，避免一键更新错误选包。ZIP 不得包含整个工作目录、node_modules、缓存、.git、.env、真实密钥、生产日志或数据库；交回前检查日志没有意外泄漏。不要自行将 ZIP 内部文件上传 GitHub。

如果能够进行浏览器视觉检查，请额外对公开排行榜在桌面/手机、浅色/深色下检查完整用户名、部分邮箱、自定义头像及失败回退、三个不同 SVG 领奖图标是否正常，将截图作为附加证据交回。做不到要明确说明，不能声称视觉已通过。

完成后简要报告：ZIP 绝对路径、ZIP SHA256、版本、来源提交、各阶段真实结果以及跳过/未验证项目。

---
