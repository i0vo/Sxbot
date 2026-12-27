<div align="center">

# Sxbot

**Telegram 双向机器人**

用户私聊接入 · 群组话题回复 · 机器人内配置

![Go](https://img.shields.io/badge/Go-1.25%2B-00ADD8?logo=go&logoColor=white)
![SQLite](https://img.shields.io/badge/SQLite-文件存储-003B57?logo=sqlite&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-服务存储-4169E1?logo=postgresql&logoColor=white)

[快速开始](#快速开始) · [配置](#配置) · [使用](#使用) · [开发](#开发)

</div>

---

Sxbot 将 Telegram 用户私聊与客服群组的话题连接起来。每位用户对应独立话题，主人或管理员直接在话题中回复。使用 Go 与 GORM 构建，支持 SQLite 和 PostgreSQL。

```mermaid
flowchart LR
    U[用户私聊] <-->|消息| B[Sxbot]
    B <-->|按用户分配话题| G[客服群组]
    A[主人 / 管理员] <-->|接待与回复| G
```

## 功能

| 能力 | 说明 |
| --- | --- |
| 双向消息 | 私聊与客服话题互通，支持文本及 Telegram 可复制的消息类型 |
| 会话管理 | 永久、十分钟无用户消息后结束、手动结束 |
| 人机验证 | 九宫格、数学或六位字母数字验证码，投票作答；支持概率抽查、超时与失败封禁 |
| 欢迎内容 | 文本与媒体、启停、预览、权重；同最高权重随机选取 |
| 交互键盘 | 内联按钮、底部键盘、按钮返回内容 |
| 客服管理 | 管理员启停与移除、用户拉黑、清空话题 |
| 数据存储 | SQLite 自动建库，或连接 PostgreSQL；启动时迁移表结构 |

## 快速开始

准备 Go 1.25+、Bot Token、主人数字 ID，以及一个开启话题的客服超级群组。将机器人加入群组并授予收发消息、管理话题和删除消息所需权限。

> [!IMPORTANT]
> 配置面板使用 `sendRichMessage` 和 `rich_message` 请求。请确认实际 Telegram API 环境支持这些请求；当前未提供完整的普通文本面板回退方案。

**1. 获取源码**

```sh
git clone https://github.com/i0vo/Sxbot.git
cd Sxbot
go mod download
```

**2. 复制配置**

```sh
# Linux / macOS
cp .env.example .env
```

<details>
<summary>Windows PowerShell</summary>

```powershell
Copy-Item .env.example .env
```

</details>

填写 `.env` 中的 `OWNER_ID`、`BOT_TOKEN` 和 `GROUP_ID`。模板默认使用 SQLite，无需安装数据库。

**3. 启动**

在项目根目录执行：

```sh
go run ./cmd/bot
```

首次启动自动创建 `data/sxbot.db`。连接成功后输出：

```text
level=INFO msg=started app=Sxbot bot=@your_bot proxy=false
```

## 配置

配置模板见 [`.env.example`](.env.example)。修改后重启生效，系统环境变量优先于 `.env`。

| 配置项 | 用途 |
| --- | --- |
| `OWNER_ID` | 主人数字 ID，不是用户名 |
| `BOT_TOKEN` | BotFather 提供的 Token |
| `GROUP_ID` | 客服群组 ID，通常以 `-100` 开头 |
| `DB_TYPE` | `sqlite` 或 `postgres` |
| `DB_FILE` | SQLite 文件路径，默认 `data/sxbot.db` |
| `TG_PROXY_ENABLED` | `true` 开启代理，`false` 关闭 |
| `TG_PROXY_URL` | 代理地址，启用时必填 |

<details>
<summary>PostgreSQL 配置</summary>

提前创建数据库，并在 `.env` 中设置：

```dotenv
DB_TYPE=postgres
DB_HOST=127.0.0.1
DB_PORT=5432
DB_USER=postgres
DB_PASS=replace_me
DB_NAME=Sxbot
DB_SSL=disable
DB_MAX=10
```

`DB_MAX` 为最大连接数；远程连接的 `DB_SSL` 按数据库要求设置。已有部署沿用原数据库名；未设置 `DB_TYPE` 的旧配置继续使用 PostgreSQL，代码保留旧数据库名默认值 `pao`。

</details>

<details>
<summary>路径与网络</summary>

- `.env` 和 SQLite 相对路径均基于启动目录，请从项目根目录启动。
- SQLite 目录与文件自动创建，使用单连接，适合单进程部署。
- `TG_API` 默认 `https://api.telegram.org`，仅允许官方主机或本机地址；HTTP 仅限本机。
- 开启代理时，同时设置 `TG_PROXY_ENABLED=true` 和可用的 `TG_PROXY_URL`。

</details>

> [!NOTE]
> 切换数据库类型不会搬迁数据。升级前备份数据库；复制 SQLite 文件前停止写入，避免备份不一致。

## 使用

1. **配置**：主人私聊发送 `/start`，设置欢迎内容、键盘与会话模式。
2. **添加客服**：在管理员配置中添加并启用客服账号。
3. **接待用户**：用户发送 `/start`，通过“联系客服”入口建立会话并发送消息。
4. **回复消息**：主人或已启用的管理员在对应用户话题中回复。

未配置欢迎内容时，`/start` 默认回复 `Hi`。首次配置后，使用独立用户账号检查文本、媒体、客服回复和会话结束流程。

> [!WARNING]
> “清空消息”会删除对应客服话题及会话关联，执行前请确认。

### 人机验证

主人在配置页面点击“人机模式”，按 **九宫格 → 数学 → 验证码 → 关闭** 切换，默认关闭。启用后，下方显示“验证配置”：

| 配置 | 默认值 | 说明 |
| --- | --- | --- |
| 触发概率 | 20% | 接入客服前抽查；设为 0% 不抽查，100% 每次新会话验证 |
| 失败处理 | 拉黑五分钟 | 可切换为梯度封禁或永久封禁 |
| 验证超时 | 300 秒 | 投票倒计时，到期未通过按失败处理 |

三种题型均有五个选项、一个正确答案。九宫格与验证码会先发送图片，数学题直接在投票标题显示公式。通过后自动接入客服，本次会话免验证；验证期间消息不会转发，也不会在通过后补发。

临时拉黑到期自动解除；梯度封禁从五分钟开始翻倍，最长二十四小时；永久封禁不会自动解除。配置、待答题目和封禁状态存入数据库，重启后继续生效。关闭验证会取消未完成的验证，但不会提前解除封禁。验证结束后清理图片和投票；失败时通知主人，可点击“批准解除”恢复使用。

答案接收后先写入数据库；通知与清理任务随验证状态一起保存，重启后继续处理。明确被 Telegram 拒绝的临时请求会有限重试；发送超时、结果不明的通知不会盲目重发，日志标记为 `uncertain`，需核对送达情况。Telegram 不允许撤回的旧消息会保留失败记录。

九宫格使用 [Twemoji v14.0.2](https://github.com/twitter/twemoji/tree/v14.0.2) 表情，图形由 Twitter, Inc. 及其他贡献者提供，遵循 [CC BY 4.0](internal/bot/emoji/LICENSE-GRAPHICS)。图片资源随二进制内嵌，无需安装系统字体或额外图片服务。

## 开发

```text
cmd/bot/          程序入口
internal/
  app/            应用组装
  bot/            消息、会话与管理面板
  config/         配置读取与校验
  netmode/        网络与代理
  store/          数据模型与存储
data/             SQLite 数据（自动生成，不提交）
.env.example      配置模板
```

**检查**

```sh
go test ./...
go vet ./...
go build ./...
```

真实 Telegram 交互与 PostgreSQL 仍需在部署环境验证；构建通过不代表运行验证完成。

<details>
<summary>构建可执行文件</summary>

```sh
# Linux / macOS
go build -o bin/sxbot ./cmd/bot
./bin/sxbot
```

```powershell
# Windows
go build -o bin/sxbot.exe ./cmd/bot
.\bin\sxbot.exe
```

从项目根目录运行，保持配置与数据路径一致。

</details>

提交问题时提供复现步骤、Go 版本和脱敏日志。提交代码前运行检查，并同步更新相关文档。`.env`、Air 配置、数据文件、日志及备份不纳入版本控制。

## 许可证

源码已公开，尚未指定许可证；以仓库后续添加的 `LICENSE` 为准。
