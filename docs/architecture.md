# Server 架构

跨端职责、身份和播放行为以[总体架构](../../docs/architecture.md)为准；精确接口以本仓库 [OpenAPI 与 Schema](contracts/README.md)为准。使用与专题入口见[文档导航](README.md)，未完成验证见[待验收清单](validation/README.md)。

## 模块与交付

内容类型和手工作品资料由 `src/library/contenttypes`、`src/library/works` 管理。CD 专辑、ASMR 和电台在 `plugins/content` 中分别声明独立库；用户可按 CD 专辑将曲目同时纳入普通音乐。`src/library/workpackages` 负责作品包预览、事务发布和附件授权，音频复用已有来源身份和播放链。当前范围见[作品资料](library/works.md)与[本地作品包](library/work-packages.md)。CUE 分段播放等后续项见[作品库实施阶段](../../docs/content-library.md)。

Server 是 Go 模块化单体，统一管理来源、曲库、歌单、资料补全和音频交付。宿主按七类职责组织，子包说明见[源码导航](../src/README.md)。

| 模块 | 职责 |
| --- | --- |
| src/app | 程序入口、服务组装、HTTP 鉴权与请求转换 |
| src/core | 身份、配置、结构化日志、共享类型与生命周期 |
| src/library | 来源与资产、扫描、查询、专辑、歌单、推荐与曲库收藏、历史 |
| src/metadata | 摘要/指纹、人工关联、独立 Scraper 调度与受限写回 |
| src/playback | 来源/输出选择、会话、音频处理、流、定位恢复与缓存 |
| src/plugins | 内置插件宿主、可选进程通信、协议、实例配置、凭据和受控资源 |
| src/storage | Backend 契约、后端选择与通信、媒体文件及备份恢复 |

目录按功能聚合，扫描、识别、补全和写回由各业务调度。具体插件位于 `plugins/` 下，公共 SDK、HTTP 文件读取与在线平台实现各有独立 Go 模块。[开发说明](development/README.md)

默认运行只启动 `musicfs`，所有官方内置插件编译到 Server 主进程：Local Files、CD 专辑抓轨目录、FFmpeg、NCM、本地 Scraper、网易云、QQ 音乐、Apple Music、Bilibili、SQLite，以及指纹、标签、评分和缩略图实现。安装包中的 `musicfs-plugins` 提供各插件的命令入口，只有显式外部进程配置才执行；它不再是默认运行前提。SQLite 使用专用存储接口和部署配置，不参加普通插件自动发现。FFmpeg、ffprobe、fpcalc 仍可作为受控外部工具运行。分拆构建与安装配置见[部署](operations/deployment.md)。

当前具备目录来源扫描、原流/处理/NCM 播放、识别与人工关联、内容补全与受限写回、在线资料与歌单接口、缓存、备份和生命周期协议。网易云与 Bilibili 的平台音频按需读取，各来源的账号、元数据和播放验收范围见[在线来源](providers/online.md)和 [Bilibili 实现说明](providers/bilibili.md)。目录来源已可读取本地、SMB、NFS、HTTP(S)、FTP 和 WebDAV 位置，实体 NAS 兼容性仍待验收。

## 身份、权限与版本

| 对象 | 语义 |
| --- | --- |
| 曲目 / 歌手 / 专辑 | 曲目可在取得音频前建档。署名与专辑成员分别关联，曲目本身保存曲名、封面、流派、年份、星级及时间。详见[实体关系与接口](library/music-catalog.md) |
| Recording | 一个录音版本；Live、Remix、翻唱分别建模 |
| SourceTrack | providerInstanceId + externalId 唯一；未匹配也能播放 |
| SourceAsset | 某来源、音质的不可变字节版本；内容变化创建新资产 |
| RecordingSourceLink / MatchExclusion | 人工关联、排除、证据与修订；关联保留全部来源 |
| MediaObject / MediaBinding | 不可变内容文件，以及资产或来源专辑上的选择与人工锁 |
| PlaylistSnapshot / EntryProvenance | 固定修订条目及全部出处；展示行不是持久身份 |
| PlaybackSession / PlaybackAttempt | 用户会话及固定输入、输出表示和代次的一次尝试 |
| TimelineEvidence | 绑定双方资产版本、适用区间和处理条件的独立时间映射 |

歌名、歌手、ISRC、时长只作证据，不作唯一身份。码率与摘要属于 SourceAsset，未知值为 null。fileSha512 只表示 Server 对稳定版本完整文件字节的 SHA-512；Provider 申报值另存，标签变化也会改变整文件摘要。后台摘要不阻塞入库或播放。

指纹在用户 DSP 之前提取，明细存文件；相似度只支持待确认候选，不自动合并录音或生成时间轴证据。用户可明确发起按候选分数或同名同作者的全库批量合并；宿主在同一事务内保留完整录音成员并校验排除、修订与幂等。当前本地提取使用固定工具与参数，见[资产识别](metadata/identification.md)；关联、排除、拆分及批量合并见[匹配](metadata/matching.md)。

部署令牌授权访问整个曲库，所有设备共享收藏、播放历史、歌单、任务与设置。每个在线来源实例持有独立的平台账号凭据。

## 插件与配置

宿主保留身份、权限、状态所有权、调度与事务发布；Provider 负责来源发现、基础元数据和资源解析，Scraper 独立提供歌词/封面候选，音频插件处理任务授权的输入。它们不能隐式共用凭据，不能直接改宿主核心表。

宿主业务通过可信注册能力及公共接口调用插件；官方实现的身份和工厂集中于装配层。目录配置、作品包、在线登录与资源规则、音频处理/解码、DSP、Scraper、分析和标签格式均支持受信任实现替换，具体边界见[插件架构](plugins/plugin-architecture.md)。配置预加载和私有状态使用所选存储驱动，不以 SQLite 文件存在与否决定读取。该扩展方式需要重新装配构建，不等于已实现第三方动态安装。

既有来源、解码和 Scraper 内置适配在每实例或任务独立的内存流上运行版本化 JSON-RPC，DSP gain 保留内存流上的 PCM 帧协议，SQLite 直接使用后端接口。音频、NCM 和 Scraper 正文仍走任务限定的私有二进制通道。普通插件只有显式 `execution: process` 才通过 stdio 启动外部程序；内置代码与 Server 共享地址空间，取消和退出依靠协作，不提供崩溃、内存破坏或卡死隔离。外部进程也不等于操作系统沙箱。当前按已支持身份与角色接入，任意 manifest 不能自动安装为新插件，见[插件架构](plugins/plugin-architecture.md)。

| 新增内置插件 | 接口 | 当前实现与宿主边界 |
| --- | --- | --- |
| `plugins/analysis/chromaprint` | `fingerprintworker.Extractor` | 现有 Chromaprint 指纹；授权读取、调度、资产绑定与结果保存由宿主执行 |
| `plugins/tags/flac` | `sdk/tagformat.Format` | FLAC 标签重写；字段授权、原件保护、摘要校验、替换与恢复由宿主执行 |
| `plugins/matching/standard` | `candidates.Scorer` | 标签、时长、摘要及指纹的标准候选评分；人工排除、确认与录音关联由宿主执行 |
| `plugins/transform/thumbnail` | `sdk/contenttransform.Thumbnailer` | PNG/JPEG 缩略图；对象权限、缓存、父对象版本与发布由宿主执行 |

四个插件各自声明发行版本，通过 Go 接口注入。BPM、调性、ID3/MP4、歌词对齐及任意第三方评分加载仍未实现。内置实现随 Server 构建并交付，插件发行版本与协议、算法、配置版本分别管理。平台账号和实例 UUID 仍独立。

普通插件停用只保存期望配置，当前 Worker、任务、播放及新工作准入保持，重启 Server 后生效。启用和实例设置可动态应用；restartRequired、effectiveEnabled、appliedRevision 区分保存意图与实际运行。旧 drain/force 不再触发热停用，见[插件管理](plugins/plugin-management.md)。

YAML 保存部署、权限和普通插件开关；Local Files 的实际目录及扫描/监听设置由管理 API 保存到宿主管理的插件配置数据库。permissions.readDirectories 是授权范围，添加目录不扩大权限，保存不自动扫描；默认授权及迁移见[实例配置](plugins/plugin-configuration.md)。插件声明角色、名称、版本和多实例能力，实例 UUID、插件 ID 和实例别名彼此分离。

存储后端由部署配置选择。默认 SQLite 和可选 PostgreSQL 均在主进程运行，显式进程配置可选独立 SQLite Worker。PostgreSQL 的原生迁移与实例状态位于 `plugins/database/postgres`。SQLite 主库的 Schema、内嵌 SQL 和迁移加载器位于 `plugins/database/sqlite/migrations`，实例状态库的建表、迁移及只读读取位于 `plugins/database/sqlite/state`；插件完成初始化后才返回可用后端。宿主保留业务数据与事务契约、后端选择、数据锁和生命周期协调，配置预加载只读且不建库。内置 DSP 提供增益、EQ、压缩器和混响，有状态定位从曲首重建后裁切；独立声道转换先确定 stereo/5.1/7.1 布局，再交给多声道效果链及 MP3/Opus 编码。外部 MFD1 v1 仍仅支持无状态双声道。数据库、声道转换与 DSP 在管理列表只读展示，变更部署配置后重启，见[存储插件](plugins/storage-plugins.md)及[DSP 与声道转换](plugins/dsp-effects.md)。

## 来源与歌单

Local Files 访问 Server 本机或已挂载文件系统；远程客户端的路径不会自动变为 Server 来源。文件打开从授权根受控进行，拒绝越界及链接逃逸。稳定身份不使用路径或摘要替代；可靠重命名保留 SourceTrack，歧义不强行认作移动。

目录来源通过资源获取插件访问服务端授权的位置。本地文件读取提供 `file`，NAS文件读取提供 `smb`、`nfs`，FTP 与 WebDAV 分别提供 `ftp`、`webdav`。HTTP 文件读取提供 `http`、`https`，每个固定文件 URL 对应一个只含该文件的虚拟根。列表支持文件、子目录和混合筛选。扫描复核所选根的身份，完整扫描后发布新修订。离线、取消、未遍历完整或检测到身份变化时保留旧库。[扫描](library/scanning.md) · [资源获取范围与验证](design/nas-providers.md)

`src/tasks` 提供[曲库任务队列](library/tasks.md)，展示目录刷新、专辑批量自动刮削和全库重复音乐合并。普通所有设备共享曲库任务。目录刷新将扫描与后续元数据处理汇总为同一任务。专辑与合并操作共用持久队列，按提交顺序执行，等待时可取消，离开页面后继续处理。

在线业务能力与平台授权分别检查；网易云、QQ 音乐和 Apple Music 请求要求已校验账号，Bilibili 当前仅提供匿名公开内容。资料、推荐、歌单和音频播放分别声明及验收。Provider 不决定全局匹配或去重，资源不向客户端泄露凭据，见[在线来源](providers/online.md)。来源插件在 Manifest 声明 `sourceType: local|network`；网络来源先获取元数据和格式描述，实际播放才打开音频响应，不提前下载或计算整文件哈希。总长度和时长可核实时，浏览器可在同一次下载中按字节定位；其余使用顺序流，见[Bilibili 与网络播放](providers/bilibili.md)。

远程歌单先完整读取再发布固定修订；没有可靠远端快照版本时，缺失先标疑似移除，后续完整同步或独立查询复核后才移除贡献。失败保留旧内容。聚合按绑定及原顺序合并，已确认录音去重、未知来源按 SourceTrack 去重，保留全部出处；隐藏规则绑定持久身份，不写回平台，见[歌单](library/playlists.md)。

Bilibili 和网易云来源直接调用各自平台的账号、元数据与播放地址接口。需要媒体正文时，来源调用与 Server 共享的 HTTP 资源获取模块。读取模块每次打开或跟随重定向前，都会经 Worker 向宿主申请当前音频任务的 HTTPS 源站授权。宿主核对活动任务及该平台的可信 CDN 规则，读取模块使用公共网络传输连接目标。来源的能力声明和平台返回的临时 URL 都不能扩大授权。[调用图](diagrams/nas-bilibili.puml)

## 内容、写回与持久化

歌词、封面、缩略图、刮削文档和指纹明细存独立文件；数据库保存索引、相对路径、摘要、绑定和任务状态。客户端只获得受鉴权引用。更新先写入并校验不可变文件，再事务切换引用；阶段记录用于恢复，回收保护引用和活动任务，见[媒体存储](metadata/media.md)。

刮削预览不发布，人工选用校验修订；默认关闭的自动补缺不能覆盖人工锁。上传和编辑不依赖在线插件，不自动开启原件写回，见[资料补全](metadata/metadata.md)。

原件写回默认关闭，当前仅支持逐根授权的 Windows 本地 NTFS FLAC。核心协调读写、备份与恢复，成功生成新资产和摘要并保留曲目身份；NAS、Linux 或其他格式不能据通用设计宣称支持，见[写回](metadata/writeback.md)。

SQLite WAL 放本地文件系统；备份同时保存数据库及被引用的媒体和恢复状态，缓存可重建。凭据由宿主按实例保护，配置、日志和客户端响应不得暴露；见[配置](operations/configuration.md)与[备份](operations/backup.md)。

日志由 `src/core/logging` 统一管理，使用 `log/slog` 与 `lumberjack` 同时输出控制台及服务端、插件独立文件。默认 `info`，同一 UTC 日期的服务端与插件历史切片合并为一个 `logs-YYYY-MM-DD.tar.gz` 并保留30天；配置文件提供默认等级与插件覆盖，`GET/PUT /admin/logging` 可原子调整当前进程的等级且不持久化。文件与诊断边界见[日志](operations/logging.md)。

## 播放与生命周期

客户端通过 `/api/v1/control` 的 `musicfs.control.v1` WebSocket 发送播放控制、显式租约续期及连接心跳，接收能力、本机生命周期和后台活动通知。目录刷新队列按连接订阅直接推送任务首屏、活动数量和历史任务变更。扫描、插件后台任务及远程歌单同步发生变化时，客户端按需读取当前视图。握手时检查令牌及 Origin，首帧发送 auth。音频使用 HTTP 流交付，HTTP 控制端点也可用于管理。协议与边界见[控制通道](contracts/control-channel.md)。

每次播放固定来源资产与输出表示。原流或 NCM 解密表示使用自身长度和验证器；处理输出不继承输入 Range。timeRestart 按曲目时间生成新尝试，客户端使用返回地址和起点映射；处理链进入表示、缓存与恢复身份，见[音频处理](playback/audio-processing.md)。

恢复限制次数、目标来源和总时长。跨源继续须同时满足同一 Recording、双方资产上的有效独立时间映射及可定位的目标输出；否则提示从头播放，不凭指纹猜偏移，见[播放恢复](playback/recovery.md)。

独立 Server 不因客户端退出而结束；client-managed 仅本机启用并以鉴权租约维持，最后租约结束或首次认领超时后有界收尾。升级先停机、备份和迁移，不覆盖运行程序，见[生命周期](operations/lifecycle.md)。

[组件图](diagrams/components.puml)保留可编辑 PlantUML 源码；新角色、资源通道和部署环境的未完成工作统一见[待验收清单](validation/README.md)。
