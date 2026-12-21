# Pao

Go Telegram Bot，使用 PostgreSQL 保存用户，支持运行时切换 Telegram 直连和代理。

## 启动

1. 创建 PostgreSQL 数据库 `pao`。
2. 修改已经生成的 `.env`，填写 Telegram 和 PostgreSQL 配置。
3. 启动：

```powershell
go mod tidy
go run ./cmd/bot
```

开发热重载：

```powershell
air
```

启动成功后控制台输出一行简洁日志：

```text
level=INFO msg=started app=pao bot=@机器人用户名 proxy=false
```

机器人菜单只注册一个 `/start` 命令。主人执行 `/start` 时通过 Telegram `sendRichMessage` 返回简洁配置页面，展示欢迎文案、配置状态、工作区群组、机器人用户名、拉黑数量、底部键盘数量和总用户数量。其他用户执行 `/start` 收到 `Go`，其他命令和普通消息不响应。

数据库通过 Go 模型自动创建和迁移 `usr` 表，不使用 SQL 文件。字段如下：

| 字段 | 用途 |
| --- | --- |
| `id` | 自增主键 |
| `name` | 用户名称 |
| `uname` | Telegram 用户名 |
| `uid` | Telegram 用户 ID，唯一索引 |
| `reg_at` | 注册时间 |
| `active_at` | 最后活跃时间 |
| `status` | `正常` 或 `封禁` |

用户首次使用时注册，后续使用会动态更新 `name`、`uname` 和 `active_at`，保留注册时间和状态。

代理由 `.env` 的 `TG_PROXY_ENABLED` 控制，`true` 开启，`false` 关闭；代理地址通过 `TG_PROXY_URL` 配置。
