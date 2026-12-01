# grabber 更新机制改造方案

日期：2026-12-01。状态：已实施；本文保留评审时的设计，运行与发布约定见 [统一更新机制](update-mechanism.md)。源码基线：`d2fbe7f`。

工作区总方案：[四项目统一更新方案](../../docs/unified-update-plan.md)。本文件保留本仓独立可读的改造范围；未来公共协议文档随核心版本同步进各仓。

## 1. 本仓目标

统一更新中心管理 `app`、`scraper`、`dlre`，分别更新 Go 主程序、Python 爬取程序和 N_m3u8DL-RE。FFmpeg 等实际使用的媒体工具默认从系统 PATH 探测并使用，找不到时提示安装并加入 PATH，或在设置中指定可执行文件，不提供下载和更新。

公共规则：GitHub/镜像同时覆盖检查与下载；组件独立版本；签名清单和 SHA-256 验证；下载和应用分开；等待相关任务结束再替换；健康失败恢复旧版；下载目录、任务数据、会话及配置不属于替换目标。

## 2. 当前已有实现与差距

| 源码 | 核对结果 |
| --- | --- |
| [components.go](../go/components.go) | 管理 scraper 和 dlre；镜像、清单缓存、取消下载和 runner 运行中保护；还没有统一 Go 主程序更新单元 |
| [component](../go/internal/component) | 下载、暂存、安装凭据和版本目录；可作为公共核心的组件事务基础 |
| [manifest.go](../go/internal/component/manifest.go) | 清单有 revision，用于上游 commit 信息；新协议需区分受控构建修订与上游原始版本 |
| [locate.go](../go/internal/locate/locate.go) | 配置 → 受管组件 → 随包 → 历史目录 → 开发目录 → PATH；实际来源必须与更新状态统一 |
| [config.env](../tools/config.env) | `COMPONENTS="scraper dlre"`，保持此组件范围，FFmpeg 不加入更新管理 |
| [build.sh](../tools/build.sh) | 将主程序 `$VERSION` 写入 Python `_version.py`，需要解除绑定 |
| [fetch-dlre.sh](../tools/fetch-dlre.sh) | 锁定上游 dlre 版本、平台和哈希，可演进为独立第三方组件发布入口 |
| [release.yml](../.github/workflows/release.yml) | 主程序 `v*` 标签发布；手动触发主要为 artifact 构建；标准/完整包与两类组件一起构建 |
| [app.js](../go/frontend/dist/app.js) | 原生 JS 组件卡片和状态刷新；沿用当前前端，不迁移 React |

## 3. 改造内容

1. 接入公共 `updatecore`，新增 app 更新：下载 `jabgrab_<ver>_<goos>_<goarch>.zip`，精确定位 `JabGrab/` 内的主程序，只替换 exe / `.app`。
2. Python 和 dlre 使用统一组件目录替换事务；Python 包内 exe、`_internal` 和资源一起更新。完整安装包中的其他组件不能在“仅更新 Go”时被覆盖。
3. 现有配置/组件/随包路径统一经过一个生效来源服务；用户显式设置的无效路径继续明确报错，不能静默跑另一份程序。
4. 已有版本目录首次成功更新后迁到固定受管目录；随包 `tools/scraper/`、`tools/dlre/` 继续原位更新。只保留当前版和一份恢复用旧版，清理仅限有应用安装记录的目标。
5. 下载器版本识别同时记录原始上游字符串和项目 revision；同版本重打包、beta 和 commit 信息不能被丢掉，更不能按字符串大小自动降级。
6. 统一任务准入：抓取、下载、合并占用对应组件；下载新包不占用执行组件，到替换阶段才等待并阻止新相关任务进入。主程序重启前保存队列和可恢复任务状态，不强杀下载。
7. FFmpeg 使用统一外部工具解析：“显式可执行文件路径优先，否则探测 PATH”。无效配置明确报错，清空恢复自动探测；提供选择文件、重新检测和安装提示。保存配置后刷新新任务的 downloader 参数和环境，不中断已有进程；修改系统 PATH 后提示可能需重启应用。ffprobe 仅在业务实际需要时提供检测，不额外增加依赖。
8. 原生 JS 展示相同更新中心结构、状态和 Wails API；保留任务页缺失组件提示，转入同一个安装流程。

## 4. 独立发版

- Go 按 `vX.Y.Z`；Python 按 `scraper-vX.Y.Z`；dlre 使用独立版本/revision 标签。组件 Release 均为非 latest；不增加 FFmpeg/ffprobe 发布流程。
- Python `_version.py`、pyproject 包元数据、冻结产物自述保持一个版本源；主程序构建不再强写 Python 版本。
- dlre 使用项目已验证的上游构建；独立下载并验证后重新封装组件 zip，更新索引无需重编 Go。
- 兼容性验证覆盖 dlre 的 argv 参数与 stdout 进度解析，不只执行 `--version`。Python 则验证 argv + 单行 JSON 协议，不与 video_library 的 NDJSON 协议混为一谈。
- 固定 `updates-stable` 提供新索引；过渡期保留老版 `manifest.json` 的兼容组件。索引在所有对应平台资产公开可下载后更新。
- 无主程序更新器的旧版先手动替换到过渡版；此后都从更新中心操作。发布验收必须看 GitHub Release 资产，不能只看 Actions artifact。

## 5. 本仓验收

| 场景 | 结果 |
| --- | --- |
| 只更新 Go | Python/dlre/FFmpeg 文件摘要不变；队列、设置、历史记录和媒体文件保留 |
| 只更新 scraper | Go 摘要不变；真实抓取流程返回原有调用链需要的 JSON/headers |
| 只更新 dlre | Go/Python 摘要不变；版本、路径、参数及进度解析正确 |
| 媒体工具检测与配置 | PATH 可用即使用；缺失有安装指引；显式路径优先，无效时报错，清空恢复自动探测 |
| 下载、抓取或合并中请求应用 | 任务不中断；等待结束；新任务不能抢入替换窗口 |
| 自定义路径、随包副本、用户目录副本共存 | 展示与执行一致；外部程序不被覆盖；主动切换后立即生效 |
| 镜像错误、取消、部分包、启动失败 | 旧版可继续运行或恢复，状态准确 |
| 真实小样本 | 通过现有 scraper → Go downloader → N_m3u8DL-RE 链路下载一个媒体分片，用 ffprobe/ffmpeg 检查真实产物 |

覆盖 Windows amd64、macOS arm64/amd64。实现后的本地验证与需实机确认的项目见 [统一更新机制](update-mechanism.md)。
