# 容颜漫库 / RYPIC

飞牛 fnOS 原生应用（FPK）：一个只读本地目录的漫画库，供个人在浏览器与飞牛 App 中阅读。

- 应用名称：容颜漫库
- 包名（appname）：`rypic`
- 目标平台：fnOS 1.2.1202 / x86_64
- 形态：普通原生应用（非 Docker），Go 单二进制
- 访问方式：fnOS 统一网关（Unix Socket），不监听对外端口
- 用户模型：单用户，无登录

使用者请直接看 [使用说明](docs/使用说明.md)；下面是开发、构建与打包相关内容。

## 当前状态

**v1.0.0，上架收尾**：M0–M3 完成，真机覆盖安装、打开、停启、网关身份均验收通过；开发者证书已申请，`rypic.fpk` 已完成签名打包，四张 1920×1080 商店截图与介绍文案也已就绪，剩余审核说明与提交上架（见 [规划](docs/规划.md) 第 11 节）。

**主链路**：授权目录 → 扫描入库 → 书架（继续阅读 + 系列墙 + 系列详情）→ 阅读器（翻页、RTL、进度续读、条漫模式）。

安全与隐私已按上架要求核查并加固：Unix Socket `0600`、写请求校验来源、诊断字段仅管理员可见、管理操作（增删库/扫描/清缓存）仅管理员，详见 [隐私说明](docs/隐私说明.md)。

模块：`internal/store`（SQLite）、`library`（授权目录与白名单）、`naming`（第 6 节解析）、`comicinfo`（ComicInfo.xml 元数据）、`scanner`（增量扫描）、`archive`（CBZ/ZIP 随机读页）、`pdf`（页数与整页图像抽取）、`cover`（封面缓存）、`pages`（页图缓存）、`server`（网关路由与 API）。

已支持格式：PDF（图像型直出）、散图文件夹、CBZ/ZIP（按中央目录随机读页，GB18030 文件名回退解码）。若卷内或卷目录里有 `ComicInfo.xml`，会用它修正系列名、作者与卷号（Series / Writer / Volume / Number）。

范围上只围绕「图像型 PDF + 散图目录」做深：压缩包（CBZ/ZIP）已有能力保留可用，但不再扩展；CBR/RAR、7z、EPUB 不做。

扫描仅手动触发（定时扫描经评估不做，见需求文档 v1.1），扫描中可在设置页取消；处理失败的文件会列在设置页「扫描问题」里（路径 + 原因），修好后重新扫描即自动清空。封面与页图缓存上限 512MB，超限按 LRU 淘汰，设置页可查看占用并一键清理。

库目录可以添加多个（每个授权目录一个库），添加时能命名、之后可重命名；书架上有两个以上库时会显示库名并在顶部给出「全部库 / 各库」筛选。每个库单独扫描。

阅读器支持双击放大、双指缩放与放大后拖动查看细节（翻页自动复位）；另有「条漫」竖向连续模式，整卷拼成一条滚动阅读，模式按书记忆。没手动选过模式的卷会按首屏比例判断：高度超过宽度 2.2 倍的自动进条漫模式并记住，之后手动切回单页就固定为单页。

应用入口即书架：支持标题/作者搜索、按最近阅读/最近添加/标题排序（标题按拼音排，数字按自然序，字母在汉字前）、每页 60 个系列的「加载更多」；系列详情里每卷可标为已读/未读，阅读器底栏的按钮也在「标为已读 / 标为未读」之间切换（点错了直接点回去），翻到最后一页会自动记为已读，读完的卷不再出现在「继续阅读」。一个系列的所有卷都读完后会从书架移到顶部「已读」分类，在那里把任一卷标为未读就会回到书架（多卷在详情里改，单卷直接进阅读器改）；两种分类都只是按进度展示，不删也不动原始文件。右上角「设置」进入扫描与诊断页面。扫描会自动把磁盘上已消失的卷下架（库根目录不可访问时跳过，避免误删）。文字版（矢量）PDF 不在支持范围，阅读器会给出具体原因。

## 技术栈

| 层 | 选型 |
| --- | --- |
| 后端 | Go（`CGO_ENABLED=0`，交叉编译 linux/amd64） |
| 数据库 | SQLite（`modernc.org/sqlite` 纯 Go 驱动，无 CGO） |
| 前端 | 原生 HTML/CSS/JS，相对路径，适配网关前缀 |
| 打包 | fnpack（原生模板） |

## 目录

```
rypic/
├── cmd/rypicd/            主程序：Unix Socket 监听、优雅退出
├── internal/
│   ├── server/            HTTP 路由、网关前缀处理、诊断/库目录/扫描接口
│   ├── library/           授权目录解析、路径白名单、只读访问
│   ├── archive/           CBZ/ZIP：条目列举、自然排序、GB18030 文件名
│   ├── cover/             封面提取与缓存（PDF 首页图 / 目录首图 / 压缩包首图）
│   ├── naming/            文件名解析与排序键：标签、作者、标题、卷号、拼音
│   ├── comicinfo/         ComicInfo.xml 元数据解析（系列、作者、卷号）
│   ├── pages/             页图缓存：PDF 抽页 / 散图直读
│   ├── pdf/               PDF 探测与页图抽取：页数、整页图像判定
│   ├── scanner/           增量扫描：垃圾过滤、系列归组、进度落库
│   ├── store/             SQLite 持久化：迁移脚本、数据模型、核心读写
│   └── web/               内嵌前端（embed），编译进二进制
├── deploy/fnos/           FPK 打包源
│   ├── manifest
│   ├── cmd/               生命周期脚本（main 及 8 个钩子）
│   ├── config/            privilege + resource
│   ├── wizard/            install 向导（M0 为空）
│   └── app/               rypicd 与 ui/（二进制构建产物不入库）
├── assets/icon/           1024 / 256 / 64 图标
├── scripts/build.ps1      编译 + 复制图标 + 可选打包
└── docs/规划.md
```

## 构建

需要 Go 1.27+ 与 fnpack 1.3.4 在 PATH 中。

```powershell
# 编译 Linux 目标并复制图标
powershell -ExecutionPolicy Bypass -File .\scripts\build.ps1

# 同时打包出 rypic.fpk（无签名，仅本地测试）
powershell -ExecutionPolicy Bypass -File .\scripts\build.ps1 -Pack

# 上架用：签名打包（需先 fnpack cert import 导入开发者证书）
powershell -ExecutionPolicy Bypass -File .\scripts\build.ps1 -Pack -Sign

# 编译 Windows 调试版到 dist\rypicd.exe
powershell -ExecutionPolicy Bypass -File .\scripts\build.ps1 -Windows
```

## 本地调试

```powershell
$env:TRIM_PKGVAR="$PWD\dist\var"
$env:TRIM_APPDEST="$PWD\dist"
.\dist\rypicd.exe -addr 127.0.0.1:18081 -socket "$PWD\dist\dev.sock"
```

- 直接访问：`http://127.0.0.1:18081/`
- 模拟网关前缀：`http://127.0.0.1:18081/app/rypic/`
- 诊断接口：`/api/health`、`/api/env`（默认只回状态与网关身份，加 `?detail=1` 才返回进程号、数据目录、socket 等细节）

## 安装（自测）

1. 打开飞牛应用中心 → 手动安装 → 选择 `rypic.fpk`；
2. 安装位置选 **SSD 所在的存储空间**；
3. 安装完成后从桌面图标或飞牛 App 打开；
4. 安装后在应用设置页授权漫画目录。

无签名包仅用于本地自测，提交商店前必须重新签名打包。

## 约定

- 漫画文件只读，应用不重命名、不移动、不删除原始文件。
- 不上传、不内置、不下载任何漫画资源；不接入在线书源。
- 开发者私钥与证书（`developer.key` / `developer.crt`）绝不提交入库。
- 提交信息使用中文，前缀 `feat:` / `fix:` / `docs:` / `chore:`。

## 文档

- [使用说明](docs/使用说明.md)（安装、扫描、书架、阅读器、已读、常见问题）
- [隐私说明](docs/隐私说明.md)（数据读取范围、本机存储、网络行为、卸载与删除）
- [需求文档](docs/需求文档.md)
- [产品与技术规划](docs/规划.md)
