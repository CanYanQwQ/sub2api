# CanYanQwQ / Sub2API

这是 `CanYanQwQ/sub2api` 的公开个人维护分支，用于维护自己的定制功能，并从自己的 GitHub Release 和 Docker 镜像更新站点；不是原作者的官方发行仓库。

当前为个人 **1.0 系列**，完整程序版本为 `1.0.1`，发布标签为 `v1.0.1`。个人版本号与上游版本号独立，不能用数字大小判断功能新旧。

插件宿主兼容基线单独使用 `backend/cmd/server/UPSTREAM_VERSION` 中的 `2.32.2`，不改变个人发布版本，也不跳过现有协议及版本兼容检查。插件兼容页面显示该基线不代表程序回退；只有经过验证的上游合并后才更新该文件，第三方插件仍需逐个验收。

## 从这里开始

- [中文维护教程](docs/personal-maintenance.md)：同步上游、检查修改、发布版本、更新站点和回滚注意事项。
- [源码基线记录](docs/upstream-baseline.md)：本分支来自哪里，为什么不能用旧标签覆盖现有功能。
- [开发指南](DEV_GUIDE.md)：本地依赖、测试与构建入口。
- [版本下载](https://github.com/CanYanQwQ/sub2api/releases) · [发布流水线](https://github.com/CanYanQwQ/sub2api/actions) · [问题反馈](https://github.com/CanYanQwQ/sub2api/issues)。

## 本分支的定制

账号的添加、编辑页面增加「**保留推理 ID（兼容上游）**」开关及说明，默认关闭，仅对非官方 OpenAI API Key 上游生效。开启后保留历史 reasoning ID，避免本程序删除 ID 破坏兼容上游的前缀连续性；不会裁剪用户上下文，也不保证每次请求命中缓存。

`1.0.1` 增加「**充值排行榜**」，在「系统设置 → 功能开关」中手动启用，默认关闭。开启后游客可访问 `/recharge-leaderboard`，按网站已完成的余额充值订单统计实际支付净额、扣除成功退款，并按原支付币种分别排名；不计管理员加款、兑换码、赠送或订阅购买。榜单仅返回脱敏名称与金额，每种币种展示前 20 名，顶部为前三名领奖台，跟随网站外观设置。统计有一分钟缓存；关闭功能后服务端立即拒绝新的榜单请求。

现有功能以本仓库源码为准。本次定制基于自己的原有分支提交 `fd19f633053d818341842a691b4704ce0760a318`，没有用较旧的上游 Release 标签替换整个项目，模型广场 V2 等原有功能应在发布前单独验收。

## 更新规则

1. 修改代码并提交，不等于已经发布更新；站点需要可比较的新版本号及完整正式产物。
2. 例如下一版应将 `backend/cmd/server/VERSION` 改为 `1.0.2`，检查通过后发布匹配的标签 `v1.0.2`。
3. 使用完整 Release 流程，发布程序压缩包、`checksums.txt` 和 GHCR 镜像；仅发布镜像不能满足后台左上角「检查更新／一键更新」需要。
4. 后台一键更新与 Docker 拉镜像是两条路径。容器内更新程序后，若用旧镜像重建容器，程序仍会退回旧镜像内容。操作步骤和限制见[维护教程](docs/personal-maintenance.md)。

构建放在自己的电脑或 GitHub 托管运行器，不在生产服务器编译。升级前备份并核对数据库兼容性；不要删除数据卷、清空数据库或使用 `docker compose down -v`。

## 公开仓库安全

只提交源码、测试、文档和发布配置。真实 API Key、OAuth 凭据、密码、SSH 私钥、服务器连接信息、运行时配置、日志、账号导出和数据库备份均不得上传。本仓库的 `.gitignore` 只是防误提交辅助，提交前仍需检查暂存区。

## 来源与许可证

- 原始项目：[Wei-Shaw/sub2api](https://github.com/Wei-Shaw/sub2api)。
- 本分支的直接上游：[ranxi2001/sub2api](https://github.com/ranxi2001/sub2api)。
- 个人维护仓库：[CanYanQwQ/sub2api](https://github.com/CanYanQwQ/sub2api)。

保留并遵守 [LICENSE](LICENSE)、[LICENSES](LICENSES) 和 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。个人维护不改变上游和第三方代码的归属与许可要求。其余部署、协议和功能文档继续保留在仓库中。
