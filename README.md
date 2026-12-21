# Sxbot

开源的 Telegram 双向机器人，使用 Go 与 PostgreSQL 构建，将用户私聊与客服群组中的独立话题连接起来，让客服在 Telegram 内完成接待与回复。

```text
用户私聊 → Sxbot → 客服群组中的用户话题
用户私聊 ← Sxbot ← 主人或已启用管理员的回复
```

## 功能

- **双向消息**：在用户私聊与客服话题之间传递文本，并通过消息复制处理 Telegram 支持的其他消息类型。
- **话题工作区**：为用户创建独立客服话题，保存用户与话题的对应关系。
- **会话管理**：支持永久会话、十分钟无用户消息后结束、手动结束三种模式。
- **欢迎内容**：配置多条欢迎消息，支持文本、媒体、启停、预览和优先级选择；同最高权重的消息随机选取。
- **交互键盘**：配置内联按钮、底部键盘及按钮返回内容。
- **人员管理**：主人管理客服管理员，支持启用、停用和移除；在会话中拉黑用户、清空话题。
- **持久化配置**：使用 PostgreSQL 保存用户、欢迎内容、键盘、管理员和会话状态，启动时通过 GORM 自动迁移表结构。
- **网络配置**：通过环境变量选择 Telegram 直连或代理连接。

## 运行要求

- Go 1.25 或更新版本，具体要求见 `go.mod`。
- 可访问的 PostgreSQL 数据库，以及允许建表和迁移的数据库账号。
- Telegram Bot Token、主人账号的数字 ID。
- 一个已开启话题功能的客服超级群组及其数字 ID。
- 机器人在客服群组中具备收发消息、管理话题与删除消息所需权限。

管理面板的表格渲染当前调用 `sendRichMessage`，部分编辑请求使用 `rich_message` 字段。实际 Telegram API 环境需要支持这些请求；本仓库尚未提供完整的普通文本管理面板回退方案，请在部署环境中验证兼容性。

## 快速开始

### 1. 获取源码

```sh
git clone https://github.com/i0vo/Sxbot.git
cd Sxbot
go mod download
```

### 2. 准备配置

创建 PostgreSQL 数据库，然后复制配置模板：

```sh
# Linux / macOS
cp .env.example .env
```

```powershell
# Windows PowerShell
Copy-Item .env.example .env
```

编辑 `.env`，至少填写 `BOT_TOKEN`、`OWNER_ID`、`GROUP_ID` 以及数据库连接信息。数据库应预先存在，程序负责迁移表结构，不负责创建数据库。

### 3. 启动机器人

在项目根目录手动执行：

```sh
go run ./cmd/bot
```

成功连接数据库与 Telegram 后，控制台会输出类似日志：

```text
level=INFO msg=started app=Sxbot bot=@your_bot proxy=false
```

也可以先构建，再从存放 `.env` 的工作目录运行生成的可执行文件：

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

程序从当前工作目录读取 `.env`，也支持直接注入环境变量；已有进程环境变量优先于 `.env`。

## 配置说明

| 变量 | 默认值 / 示例 | 说明 |
| --- | --- | --- |
| `OWNER_ID` | `123456789` | 主人 Telegram 数字 ID，必填 |
| `BOT_TOKEN` | `123456:replace_me` | 机器人 Token，必填 |
| `GROUP_ID` | `-1001234567890` | 开启话题的客服群组 ID，必填 |
| `TG_API` | `https://api.telegram.org` | Telegram API 地址；当前仅允许官方主机或本机地址，HTTP 仅允许本机 |
| `TG_PROXY_ENABLED` | `false` | 是否启用配置的代理 |
| `TG_PROXY_URL` | `http://127.0.0.1:7890` | 代理地址，启用代理时必填 |
| `DB_HOST` | `127.0.0.1` | PostgreSQL 主机 |
| `DB_PORT` | `5432` | PostgreSQL 端口 |
| `DB_USER` | `postgres` | 数据库用户名 |
| `DB_PASS` | 由部署者设置 | 数据库密码，勿使用模板值部署 |
| `DB_NAME` | `pao` | 数据库名称，保留旧默认值以兼容已有部署；新部署可设置为 `sxbot` |
| `DB_SSL` | `disable` | PostgreSQL SSL 模式，根据部署环境设置 |
| `DB_MAX` | `10` | 最大连接数与最大空闲连接数，必须大于零 |

配置在启动时读取，修改连接信息后需要由部署者重新启动进程。

## 使用流程

1. 将机器人加入客服群组，开启群组话题并配置所需权限。
2. 主人私聊机器人发送 `/start`，进入配置面板，设置欢迎内容、底部键盘和会话模式。
3. 在管理员配置中添加客服账号并启用。主人可直接回复，其他客服需为已启用的管理员。
4. 普通用户发送 `/start` 查看欢迎内容，通过“联系客服”入口建立会话并发送消息。
5. 主人或管理员在对应用户话题中发送回复，机器人将消息传递给用户。

首次配置后，请使用独立用户账号验证文本、媒体、管理员回复与会话结束流程。未配置欢迎内容时，`/start` 默认回复 `Hi`。清空消息操作会删除对应客服话题及会话关联，执行前请确认。

## 项目结构

```text
cmd/bot/             程序入口与退出信号处理
internal/app/        数据库、网络与机器人组装
internal/bot/        消息分发、双向会话与管理面板
internal/config/     环境变量读取与配置校验
internal/netmode/    Telegram 网络传输与代理
internal/store/      数据模型、持久化与自动迁移
.env.example         环境变量模板
```

## 开发与检查

```sh
go test ./...
go vet ./...
go build ./...
```

当前仓库尚无自动化测试用例；以上命令不能替代真实 Telegram 与 PostgreSQL 环境下的功能验证。Air 配置属于本地开发文件，不纳入版本控制。

提交问题时请提供复现步骤、Go 版本和已脱敏的错误日志。提交改动前运行上述检查，保持现有目录结构，并同步更新受影响的使用说明。

## 数据与凭据

`.env`、本地 Air 配置、构建产物、日志和数据库备份均已加入 `.gitignore`。提交前仍应检查暂存内容，勿上传真实 Token、数据库凭据或用户数据。

用户资料及会话关联保存在 PostgreSQL 中。升级前备份数据库；源码回退不会自动撤销数据库迁移或恢复已删除的数据。

## 许可证

本项目公开提供源码，目前尚未指定开源许可证。复制、修改与分发的授权范围需待维护者选择并添加 `LICENSE` 后明确。
