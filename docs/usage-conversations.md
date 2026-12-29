# 使用记录查看对话

管理员「使用记录」的 IP 列右侧新增「查看对话」。点击后显示本次请求中最后一条实际用户问题和本次 AI 回答：用户在左、AI 在右。AI 回答支持 Markdown 标题、列表、表格和代码块。

## 开启与权限

在管理员使用记录页面点击「对话记录」，手动打开采集总开关。默认关闭；仅开启后的新请求可保存，未保存过的历史对话不能恢复。关闭开关停止新正文入库，已经保存的正文仍按原到期时间保留。

只有主站真人 JWT 管理员可以读取、删除正文和修改采集开关。普通用户、观察员、分站身份、管理 API Key 和 MCP 授权不会自动获得正文权限。设置修改和正文删除遵循站点已有的二次验证规则。

存储使用部署中已有的 `TOTP_ENCRYPTION_KEY` 派生独立用途的 AES-GCM 密钥。未配置有效密钥时不能开启采集，原有服务继续运行。多节点应部署同一代码版本并使用相同密钥；替换密钥会使旧正文无法解密，应按原有密钥备份与轮换流程管理。

## 内容与保留规则

- 支持 Chat Completions、Responses、Claude Messages、Gemini generateContent/Interactions，以及相应 SSE；Responses WebSocket 按轮次关联。
- 只按协议字段白名单提取用户文本和最终回答，不保存 system/developer、思考过程、工具调用及工具结果。工具续轮只在本次请求携带的历史中寻找实际用户问题，不跨使用记录拼接会话。
- 用户在问题中主动粘贴的提示词，或 AI 在最终回答中复述的提示词，属于可见正文，仍会显示。没有模型参与内容提取，也不执行正文中的指令。
- 图片、文件、音频等仅显示附件未保存标记，不保存二进制、文件 URL 或 base64。断流回答标注不完整，达到采集上限时标注截断。
- 正文从请求时间起保留 30 天，到期立即禁止读取，后台每 10 分钟分批删除过期正文。可以在弹窗内确认后提前删除正文。
- **正文过期和正文删除都不删除使用记录、Token、费用或计费去重证据。使用记录永久保留，只有管理员原有手动清理操作可以删除。** 原运行日志的独立保留策略不受影响。

## 安全和容量边界

正文加密关联请求 ID、API Key ID 和用户 ID；详情必须从实际使用记录主键读取，不能用客户端提交的会话标识查找别人的对话。详情响应禁止缓存；审计只记访问对象和结果，普通日志、使用记录列表及 Excel 导出不包含正文。

Markdown 禁止执行原始 HTML、脚本、SVG、iframe 和事件属性，不自动加载远程图片或其他嵌入资源。只有显式 HTTP/HTTPS 外链可以由管理员主动打开，并隔离窗口与来源信息。

问题、回答各最多保存 256 KiB；请求/响应 JSON 解析上限为 2 MiB，SSE 单事件 512 KiB，累计响应观察上限 8 MiB，并限制 JSON 深度、字段数和文本段数。超大请求、歧义 JSON、重叠 WebSocket 轮次或无法确定归属时跳过正文，不回退到显示原始 JSON。

采集有独立的进程并发预算和有界存储队列。容量不足或正文存储失败时可显示未保存对话，正常推理与计费继续执行；已结束请求等待异步计费关联最多 30 秒，活动采集最多 30 分钟。Serverless 的实际处理节点也需要相同版本与采集配置。

## 开发验证

普通解析、加密、关联测试：

```sh
go test ./internal/usageconversation
go test -race ./internal/usageconversation
```

独立 PostgreSQL 测试使用显式 `SUB2API_CONVERSATION_TEST_DSN`，并创建和销毁随机测试 schema；不能传入生产连接。测试新迁移、加密、跨 Key 隔离、过期读取、正文清理和删除后不复活：

```sh
go test -tags=integration ./internal/usageconversation -run '^TestUsageConversationPostgres$' -v
go test -tags=integration ./internal/integration/usageconversation -v
```

数据库升级使用现有 SQL 迁移流程，新增 `450_usage_conversations.sql`。上线需要同一份源码构建前端和后端；本功能不替代发布和生产验收。
