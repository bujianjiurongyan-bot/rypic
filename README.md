# 容颜漫库 / RYPIC

飞牛 fnOS 原生应用（FPK）：一个只读本地目录的漫画库，供个人在浏览器与飞牛 App 中阅读。

- 应用名称：容颜漫库
- 包名（appname）：`rypic`
- 目标平台：fnOS 1.2.1202 / x86_64
- 形态：普通原生应用（非 Docker），Go 单二进制
- 访问方式：fnOS 统一网关（Unix Socket），不监听对外端口
- 用户模型：单用户，无登录

## 当前状态

规划阶段已完成，尚未开始编码。里程碑见 `docs/规划.md`。

## 技术栈

| 层 | 选型 |
| --- | --- |
| 后端 | Go（`CGO_ENABLED=0`，交叉编译 linux/amd64） |
| 数据库 | SQLite（纯 Go 驱动） |
| 前端 | 原生 HTML/CSS/JS，相对路径，适配网关前缀 |
| 打包 | fnpack（原生模板，`app/` + `cmd/` + `config/` + `wizard/` + `ui/`） |

## 规划中的目录

```
rypic/
├── cmd/rypicd/        Go 主程序入口
├── internal/          scan / pdf / store / httpapi / thumb
├── web/               前端资源
├── deploy/fnos/       manifest、cmd、config、wizard、ui、图标
├── docs/              规划与开发记录
├── scripts/           构建与打包脚本
└── README.md
```

## 构建（待 M0 落地）

```bash
# 交叉编译
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o dist/rypicd ./cmd/rypicd

# 打包（本地调试，不签名）
fnpack build --nosign --directory deploy/fnos
```

## 约定

- 漫画文件只读，应用不重命名、不移动、不删除原始文件。
- 不上传、不内置、不下载任何漫画资源；不接入在线书源。
- 开发者私钥与证书（`developer.key` / `developer.crt`）绝不提交入库。
- 提交信息使用中文，前缀 `feat:` / `fix:` / `docs:` / `chore:`。

## 文档

- [产品与技术规划](docs/规划.md)
