# 交给朋友编译的源码包

本目录只提供导出、编译和验收工具。维护者导出源码后，朋友在自己的 Linux 或 Ubuntu WSL 电脑上编译，最终返回一个 ZIP。脚本不上传 GitHub、不连接生产服务器、不需要任何 API Key、账号池凭据或生产数据库配置。

## 交接目录

```text
sub2api-1.0.2-build-input/
  SOURCE_MANIFEST.json
  README.md
  AI_PROMPT.md
  source/                       # 固定提交的完整源码，不含 .git
    tools/release-handoff/
```

`SOURCE_MANIFEST.json` 记录版本、原始提交、上游提交、每个源码文件的 SHA256 和重新登录组件的输入摘要。没有 `.git` 是有意设计；构建脚本使用清单中的真实提交号，设置 `-buildvcs=false`，不会创建假的 Git 提交冒充来源。

哈希用于核对传输及构建输入一致性，不代替可信来源。接收方应核对发送者另外提供的源 ZIP SHA256；维护者验收返回包时应使用自己保留的原始 `SOURCE_MANIFEST.json`，不要改用朋友包里另附的同名文件。

## 维护者：只导出，不编译

先完成合并、版本更新及代码提交，检查工作区干净，并扫描即将分享的源码中没有真实凭据。然后运行：

```bash
python3 tools/release-handoff/export_source.py \
  --repository . \
  --output /本地新目录/sub2api-1.0.2-build-input \
  --upstream-commit bea437f4857ae581a703b8175ba6a05d4a7b0e7c
```

输出目录必须是新的、位于仓库之外。脚本保留全部跟踪文件、校验与 Git 清单一致，不复制历史记录、忽略文件、`node_modules`、本地日志或数据库。源 ZIP 在该目录旁边生成。此命令不运行 Go、Node、Docker 构建。

归档时关闭平台默认换行转换，避免 Windows 将 Git 中的 LF 测试夹具变成 CRLF；运行包输入摘要按相对 POSIX 路径排序，确保 Windows 与 Linux 校验一致。

修改构建工具后也必须重新提交并导出源码，生成对应新提交的 `SOURCE_MANIFEST.json`；不能拿修改后的工具配合旧清单冒充同一份源码。

这次需要的全部程序、重新登录运行包和 Docker 镜像都在朋友电脑重新构建。导出目录不携带历史成品，也没有导入历史成品的参数。

## 朋友：准备环境

推荐 Ubuntu 24.04 或其 WSL 环境，工作和输出目录放在空间充足的本机磁盘。不要使用远程 Docker context、SSH Docker 或生产主机。

必要工具：Python 3.12+ 与 PyYAML 6.0.3、`backend/go.mod` 指定的 Go 版本、Node 22、pnpm 9、golangci-lint 2.14.0、Git、Make、Bash、GNU coreutils、`redis-server`、本地 Docker Engine 与 Docker Buildx。脚本只检查工具，不自动安装或修改系统；缺少工具时由电脑所有者确认后安装。本机 Docker 必须能够构建并执行 Linux amd64 和 arm64；跨架构模拟不可用时构建失败，不允许静默跳过，不自动安装需要特权的 binfmt 配置。

需要联网下载公开依赖和容器镜像，但不需要登录个人 GitHub、OpenAI 或生产数据库。脚本使用独立 HOME、Docker、npm 和 Git 配置，不读取宿主机 registry 登录或 Git 凭据，不继承代理与业务环境变量。默认只连接 `/var/run/docker.sock`；本地 rootless Docker 可事先设置指向本机 Unix socket 的 `DOCKER_HOST`。禁止远程 Docker、SSH Docker、真实凭据和生产数据库配置。原包 `source/` 保持不变，脚本复制到输出目录中的独立工作副本，完成后复验源码摘要。

## 一条构建命令

从解压后的统一目录执行；把两个路径替换为本机实际路径：

```bash
python3 source/tools/release-handoff/build.py \
  --bundle "$PWD" \
  --output /本机空间充足的目录/sub2api-build-output \
  --jobs auto
```

默认 `--target all` 生成完整五平台产物。若只为 amd64 Linux 服务器编译，在本机 amd64 Linux/WSL 环境使用：

```bash
python3 source/tools/release-handoff/build.py \
  --bundle "$PWD" \
  --output /本机空间充足的目录/sub2api-linux-amd64-output \
  --target linux/amd64 \
  --jobs auto
```

单目标仍执行同一套测试、lint、前端构建、源码校验、native/迁移和镜像验证，只省略其他平台的成品构建。它并行启动一个 Go 和一个 amd64 运行包任务，Linux 程序完成后触发对应镜像。测试包并发与发布目标数独立，不会因为只有一个发布目标而强制把测试 `-p` 降为 1。8 逻辑 CPU、约 8 GiB 可用内存时，Go 包编译并发也按内存控制，给同时运行的 Docker 留出空间。该模式不生成或声称验证 Windows、macOS 和 arm64 成品。

输出目录必须在交接目录之外。默认 `--jobs auto` 使用本机实际可见 CPU/内存，不是固定两路。质量门禁与前端先按依赖完成，随后同一个 7 任务线程池同时启动五个平台 Go 编译和两份运行包构建；某个 Linux 程序打包完成后立即触发对应镜像，不等另外几个平台。所有构建完成后，再执行 native smoke 和数据库迁移验证。依赖使用同一隔离 HOME 中的缓存，输出与日志独立。

每个 Go 编译进程分配总 CPU 的相应份额，内存预算为并行 Docker 构建预留空间，并给宿主机留有余量，不给每个进程重复分配整机资源。Docker 使用独立信号量，资源充足时两份运行包和两份镜像可同时运行，不人为限制两路。`manifest.json` 与终端输出记录实际并发、Go 堆预算、Docker 预留内存和降并发原因。Docker 预留只是调度预算，不是容器硬内存上限，不能保证不会发生资源不足。某个任务失败后取消未开始任务，已启动的图任务（包括正在等候资源的任务）收尾后生成失败包。

本次目标电脑为 Ryzen 7 9800X3D（8 核 16 线程）、48 GB RAM，SSD 剩余空间约 600 GB。资源充足时默认直接同时启动 5 个 Go 和 2 个运行包任务，尽可能全速在本机完成全部程序包、运行包和 Docker 镜像，同时保留全部质量门禁。Linux/WSL 应能看到 16 个逻辑 CPU 和充足内存，Docker 也要获得对应资源；脚本会打印真实可见量和不足提示，不会自行修改 WSL 或 Docker 设置。若 WSL/Docker 仅获分少量资源，先请电脑所有者确认是否提高分配。可手动用 `--jobs 1` 至 `--jobs 5` 降低 Go 任务并发，低内存时脚本会保护性下调并记录原因。

脚本不调用 GitHub 发布 API，不启动或更新生产站点。它只创建带本次随机标记的 PostgreSQL 18.1、Redis 测试容器，端口随机映射到 `127.0.0.1`，结束时仅清理自己创建的容器、镜像标签和临时数据库。

普通单元测试只接收专用测试 DSN；`DATABASE_*` 和临时 JWT 只传给迁移命令，避免覆盖配置默认值测试。PostgreSQL 使用 TCP 就绪检查，等待初始化临时进程退出后才创建测试库。

门禁包含完整 Go unit 套件、嵌套收款模块、repository integration、全仓库 lint、指定前端回归和正式前端构建。`test-manifest.json` 中列出的关键用例必须实际通过，不能 skipped；其他环境专用跳过项保留在日志和 manifest 中，不得描述成已经测试。上游 IPv6、分站可空倍率、新迁移、实付排行榜、公开头像严格验证、管理路由权限策略覆盖、推理 ID、一键更新及回退均纳入验收。

程序包按选定范围生成并嵌入前端；额外对当前 Linux 架构执行版本及重启协议检查，并在独立测试库运行完整迁移、再次迁移和只读迁移验证。所选 Linux 架构的重新登录组件均从源码 Dockerfile 使用 `--no-cache` 新建，执行 Dockerfile 内置的协议测试、Alpine 与 Ubuntu 可移植性检查，并额外执行当前 Linux 架构 smoke。

所选 Linux 镜像分别使用本次刚编译的程序和原始 `Dockerfile.goreleaser`，用本地 Buildx `--load` 构建，绝不 `--push`。镜像只接收所需源码和程序，不发送整个工作目录。每种所选架构都执行隔离容器 smoke：检查 `ip`、`setpriv`、`getcap`、PostgreSQL 客户端、curl 与 `su-exec`，确认原生 IPv6 依赖、文件能力和普通用户运行。此临时 smoke 容器使用 `--network none --cap-add NET_ADMIN`，仅检查命令，不修改网络。随后导出 Docker tar，并静态校验镜像平台、版本、来源提交、依赖包，以及最终 `/app/sub2api` SHA256 与对应正式程序完全一致；任何检查缺失都不算通过。

## 交回文件

成功时最终文件名为 `sub2api_1.0.2_return_<随机号>.zip`，结构如下：

```text
manifest.json                   # PASSED、真实提交号、阶段结果、跳过记录
checksums.txt                   # 覆盖 manifest、artifacts 和 images
artifacts/
  sub2api_1.0.2_linux_amd64.tar.gz
  sub2api_1.0.2_linux_arm64.tar.gz
  sub2api_1.0.2_windows_amd64.zip
  sub2api_1.0.2_darwin_amd64.tar.gz
  sub2api_1.0.2_darwin_arm64.tar.gz
  sub2api-reauth_1.0.2_linux_amd64.tar.gz
  sub2api-reauth_1.0.2_linux_arm64.tar.gz
  checksums.txt
images/
  sub2api_1.0.2_amd64.docker.tar
  sub2api_1.0.2_arm64.docker.tar
logs/                           # 脱敏后的真实构建、测试输出
```

以上为 `all` 模式。`linux/amd64` 模式只包含 `artifacts/` 的 amd64 程序包、amd64 运行包及标准 `checksums.txt`，以及 `images/sub2api_1.0.2_amd64.docker.tar`；根校验文件、日志和来源清单验证不减少。

失败时返回文件名包含 `FAILED`，内部有 `FAILED.txt`，不携带可误发的半成品程序包或镜像。日志会清除临时数据库密码、URL 用户信息和常见密钥字段；交回前仍应人工检查，脱敏不是可以使用真实凭据的理由。不要删除测试、关闭断言、跳过门禁或改业务代码使其变绿。需要修复时，保留原始错误与建议 patch 交回维护者审查，不能把修改后内容冒充原始提交。

交回前可运行：

```bash
python3 source/tools/release-handoff/verify_return.py \
  /输出目录/sub2api_1.0.2_return_实际随机号.zip \
  --source-manifest SOURCE_MANIFEST.json
```

单目标返回包必须由接收方明确选择同一范围：在上述验包命令追加 `--target linux/amd64`。验包器不会根据返回包自行决定接受哪个范围；默认仍严格要求完整五平台，选错范围、缺少所选架构成品或夹带其他架构都会失败。

此命令检查所选范围的所有程序包、重新登录包、镜像归档、校验文件、命名、阶段和必需测试，以及程序头架构、嵌入的来源提交与镜像中的实际程序；不执行收到的程序，不导入镜像。维护者收到 ZIP 后仍要独立复验，才上传自己的正式 Release。`artifacts/checksums.txt` 只包含所选范围的网站一键更新标准包（完整模式七份、单目标模式两份），镜像独立放在 `images/`，不混进一键更新选包列表。

## 升级边界

后台一键更新使用程序包，不自动更换 Docker 镜像。此次上游新增原生 IPv6 依赖及容器能力；旧镜像仅替换程序不能自动获得这些依赖和权限。交回的镜像供后续独立审核，构建脚本不会部署它。不要为编译验证修改生产镜像、运行权限或数据库，也不要删除或重命名两份 `445_` 迁移。
