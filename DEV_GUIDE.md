# 本分支开发指南

日常维护流程见[中文维护教程](docs/personal-maintenance.md)，源码来源见[基线记录](docs/upstream-baseline.md)。本文件不记录任何生产服务器地址、密码或数据库连接串。

## 版本与环境

- 个人仓库：`CanYanQwQ/sub2api`；直接上游：`ranxi2001/sub2api`；原始项目：`Wei-Shaw/sub2api`。
- 版本文件：`backend/cmd/server/VERSION`。个人 1.0 系列的首个完整程序版本为 `1.0.0`，标签为 `v1.0.0`；后续按 `1.0.1`、`1.0.2` 等递增。
- Go 版本以 `backend/go.mod` 为准；Node.js 版本和前端命令以 `frontend/package.json` 为准。
- 前端使用 pnpm 与已提交的 `frontend/pnpm-lock.yaml`，不要混用 npm 安装项目依赖，也不要无理由重写锁文件。
- 开发数据库与 Redis 必须和生产环境隔离，凭据只保存在本地配置或受控密钥管理中。示例文件只允许占位内容。

升级工具链时，同时检查 `backend/go.mod`、相关 Dockerfile、GitHub Actions 和版本断言，避免本地构建能通过而正式发布失败。

## 修改原则

1. 从当前个人分支合并上游修改，不把上游旧标签整体覆盖到个人分支。
2. 先核对差异，再修改必要模块；不删除现有功能、许可证、第三方声明或历史技术文档。
3. 接口变化时同步测试 stub/mock；修改 Ent schema 后，按现有生成流程更新生成代码与迁移，并检查数据库兼容性。
4. 前端增加管理员可见入口时，检查 [CONTRIBUTING.md](CONTRIBUTING.md) 中的新功能提示登记规范。
5. 不在生产服务器安装编译依赖或执行构建。使用自己的电脑，或 GitHub 托管运行器完成测试与打包。

## 本地检查

以下命令分别在标注目录执行。pnpm 使用与发布流水线一致的版本。

前端目录 `frontend`：

```bash
pnpm install --frozen-lockfile
pnpm exec vitest run src/components/account/__tests__/CreateAccountModal.spec.ts src/components/account/__tests__/EditAccountModal.spec.ts
pnpm exec vitest run src/components/modelPlaza/__tests__/ModelPlazaView.spec.ts src/components/modelPlaza/__tests__/PlazaCatalog.spec.ts
pnpm run build
```

后端目录 `backend`：

```bash
go test -tags=unit ./...
go test -tags=integration ./...
```

集成测试应在隔离测试环境执行；执行前阅读对应测试要求，不给测试传入生产数据库凭据。按改动范围先跑针对性测试，再跑必要的完整检查。构建、lint 和安全扫描以 `.github/workflows` 中实际配置为准。

仓库根目录：

```bash
git diff --check
git status --short
git diff --cached --stat
git diff --cached
```

提交前逐个确认暂存文件。`.gitignore` 不会自动清除 Git 已跟踪的文件，更不能替代凭据扫描；发现凭据泄漏时应立即吊销并轮换，不要认为删除最新文件就已清除历史。

## 正式发布

源码提交不等于发布。版本文件、标签、程序压缩包、校验文件与镜像必须对应同一个提交。

例如发布下一版 `1.0.1`：先修改版本文件、完成测试和提交，再创建并推送 `v1.0.1` 标签。本仓库的 Release 工作流固定完整发布，同时产出程序包、`checksums.txt` 和镜像，无需选择发布模式；不要通过允许版本不匹配选项掩盖错误的标签。

发布后确认 GitHub Release 非草稿、非预发布，并具备目标平台程序压缩包与 `checksums.txt`；同时核对 GHCR 镜像版本、源码提交和产物校验值。后台更新及 Docker 更新的操作边界见[维护教程](docs/personal-maintenance.md)。

## 常见误区

- 模型映射或白名单影响调度，批量编辑前按平台分组并保留原配置，不要用删除全部账号来试错。
- 修改前端后必须重新生成嵌入资源再编译正式后端，不能混用不同提交的前后端产物。
- Docker 镜像标签不代表容器内一键更新后的实际程序版本；排查时要同时核对镜像和运行程序。
- 数据库迁移不是普通程序回滚的一部分。回退镜像或程序前，必须确认旧程序与当前数据库兼容，必要时按已验证的备份恢复方案处理。
- 不关闭数据库认证、不公开数据库端口、不清空数据库、Redis 或数据卷来解决发布问题。
