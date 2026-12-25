# 账号与模型提示词注入

管理员在「智能运维 → 提示词注入」选择账号并编辑规则。功能默认关闭，可选前置或后置；原有系统指令、用户消息、回复及工具记录的内容保留，不提供替换模式。

## 规则选择

- 可同时选择多个账号，把当前配置保存给这些账号；也可选择单个账号分别设置。
- 「全模型默认规则」应用于没有专用规则的模型。
- 模型专用规则按最终发往上游的模型 ID 精确匹配，优先于默认规则。关闭一条专用规则表示该模型不注入，不回退到默认规则。
- 模型列表合并所选账号的发现结果，显示已配置的请求别名。获取列表不会应用或覆盖模型映射；发现失败时可手工填写准确的上游模型 ID。
- 批量保存只覆盖本功能的配置，保留账号的其他设置；页面分别报告成功和失败的账号。

每条提示词最多 64 KiB，每个账号最多 256 条模型专用规则，总配置最多 1 MiB，一次最多保存 1000 个账号。

## 外观与设备适配

页面沿用系统「配色和菜单」中的主色、中性色、明暗模式、圆角与字体设置。按钮、开关、账号复选框、操作链接和选中菜单随站点配色变化；菜单显示与隐藏继续使用智能运维的现有配置。小屏下表单换行，模型下拉列表保持在视口内，输入字号至少 16px。

## 协议与会话

仅正式用户请求的 Chat Completions、Responses、二者转换及相关 WebSocket 路径应用此规则。按实际出站协议和模型匹配；原生 Claude、Gemini 等其他协议、独立媒体生成、历史压缩、计数和后台检测不应用。

每次发送前读取当前账号规则，在系统指令区域清理本功能以前的管理片段，再按照当前规则组成一份。不会根据「这个会话以前注入过」而跳过检查；客户端删掉管理片段后，下次请求会补回。修改规则后，已有 WebSocket 的后续轮次也读取当前配置。

- Chat 在原有 system/developer 指令的前部或后部插入管理片段。
- Responses 按顶层 instructions、input 中既有 system/developer 的顺序定位前后；没有现成指令时使用顶层 instructions，不为每轮注入新增 input 历史消息。
- 原指令的完整字符串或独立文本块与提示词相同（忽略首尾空白）时，保留原文并跳过新增。引用、否定或仅包含这段文字的更长指令不算已注入；普通用户消息、AI 回复和工具内容中的相同文字也不算。无管理标记的用户原文不会被去重或删除。
- 本功能管理的片段具有保留标记，不应将该标记写入配置的提示词中。关闭规则时会清理当前可见指令中的旧管理片段。

网关只能检查当前可见的请求。previous_response_id 引用的上游隐藏历史、密文或压缩内容中的旧指令无法追溯删除；本功能不承诺模型永久记忆、必然服从指令或上游缓存必然命中。提示词本身仍可能计入上游输入用量。

## 存储与验证

配置存储在账号 extra.system_prompt_injection 中，沿用现有账号更新与调度快照发布，不新增数据库表或迁移。管理接口沿用管理员认证、审计与限流；观察员和受限管理 Key 不自动获得新接口权限。

主要回归检查在 backend 目录执行：

```sh
go test -tags=unit ./internal/service -run 'Test(ValidateAccountPromptInjection|InjectAccountSystemPrompt|AccountPromptInjection|GatewayPromptInjection|PromptInjection)' -count=1
go test -tags=unit ./internal/handler/admin ./internal/repository ./internal/server/routes ./internal/server -run 'Test(AccountPromptInjection|SchedulerMetadataRetainsAccountPromptInjection|AdminRoutePolicy)' -count=1
```

前端使用 PromptInjectionView、promptInjection API、智能运维导航、路由权限和翻译回归；完整类型检查使用 pnpm run typecheck。测试和正式构建应使用隔离环境，不连接生产模型或数据库。
