# NAS 与 Bilibili 插件增量实施计划

本文记录远程文件和 Bilibili 音频的读取架构与后续验收。SMB 2/3 和 NFSv3/TCP 已通过回环协议测试，实机待验。HTTP(S)、FTP 和 WebDAV 已接入目录来源。Bilibili、网易云的在线音频由共享 HTTP 文件读取模块按需打开，平台资料与播放地址解析仍由各来源实现。[资源获取范围](nas-providers.md) · [Bilibili 来源](../providers/bilibili.md) · [共同架构](../../../docs/architecture.md)

## 1. 顺序与可独立交付范围

[增量协作图](../diagrams/nas-bilibili.puml)展示来源请求、宿主授权和各协议读取插件之间的调用关系。

下表的 SMB、NFS 工作项分别验收同一个 NAS 插件的两条协议路径。目录来源读取固定的 HTTP 文件时，授权范围来自部署配置。在线来源使用同一 HTTP 插件模块读取平台媒体时，宿主在当前音频任务内逐次校验 CDN 源站和重定向目标。

| 任务 | 依赖 | 交付及完成门槛 |
| --- | --- | --- |
| NP-00 参考与 PoC | 无 | 固定依赖 SHA/许可；分别跑 SMB 只读、NFSv3 只读、B 站匿名音轨、收藏夹和 `au/am` 查询。记录工具链、平台限制和失败，不能用 mock 替代实机 |
| NP-01 冻结契约 | NP-00 | 版本化 Worker/Host 远端资源、错误、版本证据、取消、范围能力与配置字段；更新 OpenAPI/Schema 和兼容测试；设计来源建档与资产迁移 |
| NP-02 受控资源通道 | NP-01 | 配置可读位置及来源授权，把根内枚举、按版本读取和取消交给读取插件，音频正文走二进制通道。先用本地实现验证播放、摘要、NCM 与处理链 |
| NP-03 NAS 的 SMB 协议 | NP-02 | 已验证回环 SMB 服务上的授权子树枚举、文件读取和重解析点拒绝。实机继续验证扫描、共享身份、原流、处理播放及断线恢复 |
| NP-04 NAS 的 NFS 协议 | NP-02 | 已验证 NFSv3/TCP 服务发现、AUTH_SYS、目录枚举、文件读取、取消及符号链接拒绝。独立验收实机链路及导出根替换 |
| BP-01 匿名视频音轨 | NP-02、HTTP(S) 文件读取插件 | 来源解释 ID、分 P 资料和音轨，宿主调度受控 CDN 读取。验证无用户 Cookie 的真实播放、定位和到期恢复 |
| BP-02 公开收藏夹 | BP-01 | 收藏夹分页、分 P 展开预览与策略、RemotePlaylist 导入/绑定、保守同步；大于一页、失效项、重复项和私有化失败测试 |
| BP-03 音频区与独立歌单 | NP-02、BP-01 的公共在线读取边界 | `au` 曲目和 `am` 歌单独立适配、完整分页与播放；按各自证据发布能力，失败不影响收藏夹 |
| BP-04 可选账号 | BP-02 | 评估并接入实际授权交互、重启校验、退出/过期、本人私有收藏夹及隔离；登录不是匿名功能的启动条件 |
| NP-05 交付与联合验收 | 所发布插件对应任务 | 官方插件注册/发现、构建与制品说明、示例配置、Windows/Linux、真实 NAS 和浏览器证据；只打包已通过的能力 |

任何任务未满足能力门槛时保持未实现/实验性，错误不转换为空成功。每项证据记录提交、命令、样本许可、环境、实测结果及剩余边界；不预填通过状态。

## 2. 拟修改模块与仓库分工

| 仓库 / 模块 | 拟修改职责 |
| --- | --- |
| Server 来源插件 | 解释目录内容、平台资源标识及响应，声明来源能力，并向宿主申请读取 |
| Server 资源获取插件 | 本地声明 `file`，NAS 声明 `smb`、`nfs`，FTP 和 WebDAV 各声明对应协议。独立 HTTP 模块声明 `http`、`https`，供 Server 与在线来源共同使用 |
| Server `sdk/resource`、`src/plugins/pluginhost`、`src/plugins/sourceaccess` | 声明协议与只读根。宿主校验位置、子路径和任务授权，选择读取插件，管理取消、内容版本与快照 |
| Server `src/library`、`src/plugins/onlinehost`、`src/playback` | 扫描发布、在线来源/资产建档、代理与处理输入、版本固定和恢复 |
| Server `src/library/playlists`、`src/storage` | 集合命名空间、展开策略、provenance、保守同步及迁移 |
| Server `src/core/config`、`src/plugins/pluginconfig`、`src/plugins/plugincontrol`、`src/app/bootstrap` | 服务端可读位置、凭据引用、来源实例的子目录授权、能力与生命周期 |
| Server `plugins/unified`、`src/app/musicfs-plugins`、`scripts` | 注册统一程序角色与发现；各实例独立 Worker，不提前计入已交付能力 |
| Server `docs/contracts` | 维护精确的 OpenAPI、事件和 SDK 契约，同步资源位置、列表和宿主授权方法 |
| Web | NAS 配置与状态、B 站链接导入、收藏夹/音频歌单类型、多 P 预览、可选账号与权限错误；复用已有播放会话 |
| Client / 主仓库 | 主仓库维护共同语义和图示；桌面 Client 评估新增来源类型、能力与错误兼容，不承诺桌面实现完成 |

## 3. 契约与兼容要求

- 现有 Local Files `Resource` 与在线“仅元数据”模型不能无版本地替换。新增远端描述采用可区分类型与能力协商，旧 Host 拒绝不支持的协议；旧客户端仍使用返回的 streamUrl，不感知 NAS 路径或 CDN 凭据。
- 用户公开 DTO 只包含允许展示的来源信息、能力、状态及受鉴权引用。NAS 连接秘密、内部二进制通道和 B 站授权请求头保留在 Host/Worker。
- 资产版本、attempt、Range、处理后时间轴和恢复预算继续遵守共同架构；受限或预览内容不得标为完整可播。
- 收藏夹和音频歌单复用 RemotePlaylist 接口族，类型与身份独立。集合查询、导入/绑定和可播放性分开；集合失败不清空已发布条目。
- 配置修订、运行代次、重启停用与配置重建租约一并适配；停用保存不能提前阻断当前工作，旧响应不能覆盖新状态。

## 4. 验证安排

`tests/unit` 覆盖 ID、路径、映射、分页和版本判断；`tests/contract/plugins` 覆盖握手、资源/错误 Schema 与旧版本拒绝；`tests/integration/plugins` 启动真实 Worker 并注入断连/取消/迟到响应；Server E2E 验证扫描/同步发布、权限、代理与处理播放。真实 NAS、真实 B 站、真实浏览器分别留证。

共同验收编号为 NAS-01（SMB 闭环）、NAS-02（NFS 闭环）、NAS-03（离线/根替换/内容变化）、BILI-01（匿名视频）、BILI-02（公开收藏夹）、BILI-03（音频区曲目/歌单）、BILI-04（可选账号与私有收藏夹）、REMOTE-01（跨用户、取消、停用及凭据隔离）。REMOTE-01 还须验证拒绝读取时来源插件不会另行连接上游。完整场景见两份插件设计，已验证的 Bilibili 能力见[实现说明](../providers/bilibili.md)。

## 协议依赖与参考

| 目标 | 实现或参考 | 用途 |
| --- | --- | --- |
| SMB | [go-smb](https://github.com/jfjallid/go-smb) | NAS 插件使用客户端进行 SMB 2/3 会话、目录和文件读取，测试使用该库的回环服务端 |
| NFS | [Buildbarn go-xdr](https://github.com/buildbarn/go-xdr)、[go-nfs](https://github.com/willscott/go-nfs) | 插件使用 go-xdr 的 NFSv3、MOUNT 和 ONC RPCv2 协议类型，go-nfs 仅用于测试服务端 |
| HTTP(S) | Go 标准库 `net/http` | 共享 HTTP 插件负责固定文件和在线媒体读取。宿主授权后才向 CDN 请求正文 |
| FTP | [jlaffaye/ftp](https://github.com/jlaffaye/ftp) | 目录列表与只读数据连接 |
| WebDAV | [go-webdav](https://github.com/emersion/go-webdav) | 通过 PROPFIND 获取属性和直接子项，按需打开文件正文 |
| Bilibili | [yt-dlp 提取器](https://github.com/yt-dlp/yt-dlp/blob/master/yt_dlp/extractor/bilibili.py) | 分别核验视频、收藏夹、au/am 与完整分页；优先独立 Go 适配，不默认引入 Python/yt-dlp 运行依赖 |

已采用的 Go 模块版本以 [go.mod](../../go.mod) 和 [go.sum](../../go.sum) 为准。Bilibili 提取规则仍为参考，实际线上能力见来源文档。
