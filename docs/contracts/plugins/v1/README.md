# 插件控制协议 1.0

服务端与 Worker 使用 JSON-RPC 2.0 协商能力、提交任务和取消调用。编译内原生实现使用内存流，Wasm 使用宿主管理的标准输入输出。实现新适配器时，先核对对应角色的 Schema。

| 角色或模型 | 协议定义 |
| --- | --- |
| 帧、握手、来源、音频与本地刮削 | [公共 Schema](protocol.schema.json) · [消息样本](fixtures/) |
| 在线来源描述与账号 | [在线来源 Schema](online.schema.json) · [账号 Schema](account.schema.json) · [账号作用域](account.md) |
| 目录来源身份 | [目录身份与重新绑定](directory-identity.md) |
| 专用工作进程 | [存储后端协议](../../../plugins/storage-plugins.md) |

各实例读取配置、私有状态以及申请和使用出站网络的方法见[执行与授权](../../../plugins/execution.md)。

## 帧与握手

- 每帧以 `Content-Length: <UTF-8 正文字节数>\r\n\r\n` 开头，后跟一个 JSON 请求、响应或取消通知。单帧最多 1 MiB，每页最多 200 项。外部进程的 stdout 专用于协议，英文诊断写 stderr。音频、PCM、图片等正文使用二进制通道。
- 宿主请求的 ID 前缀为 `h-`，Worker 请求为 `w-`。协议不接受 batch。帧间 EOF 表示对端结束，帧内 EOF 表示协议失败。握手与调用均有截止时间，取消或超时通过关闭受控通道唤醒读取。
- `host.hello` 绑定实例 UUID、配置修订和本次随机 nonce。响应须回显 `instanceId` 与 nonce，并在清单中声明 `protocolVersion=1.0`。每个角色实例使用独立 Worker，曲库范围和平台授权实例取自固定的启动上下文。
- 清单中的 `pluginVersion` 为至多 128 字符的有效 SemVer。宿主分别校验协议、插件发行版本和配置修订。管理接口优先返回有效握手版本，未取得握手结果时使用[随包版本声明](../../../../sdk/bundledplugin/releases.go)。

## 身份、能力与展示

| 字段 | 语义 |
| --- | --- |
| `instanceId` | 规范小写的非空 UUID，在实例配置生命周期内保持稳定 |
| `plugin` | 提供 `id/name/desc/type/execution`、译名和显示分类，名称及翻译由插件提供。在线实例优先展示已验证账号的用户名 |
| `supportsMultipleInstances` | 来源与刮削等插件按实际能力声明。单实例插件至多保存一个实例，包括已禁用实例 |
| `sourceType` | 来源插件须声明 `local` 或 `network`，宿主据此选择播放路径 |
| `taskId` | FFmpeg/NCM 的 `DecoderHello` 必填，与请求及 nonce 一起绑定任务通道；本地与在线来源握手省略 |

在线来源的描述修订为 `online-resource-v5`。`provider.online.describe` 须返回与握手一致的身份，清单中启用的能力须与描述中 `supported=true` 的集合一致。必需的 `resources` 提供资源规则，可选的 `login` 描述登录方式；宿主检查规则和结果。[身份与名称](../../../plugins/plugin-identity.md) · [Go SDK](../../../plugins/plugin-sdk.md)

可选展示统计为 `{value,unit,localizedUnits}`。`value` 的整数范围为 0–9007199254740991，单位及每项译名限 1–128 个 Unicode 字符，`localizedUnits` 必填且可为空。在线插件通过[账号响应](account.md)提供统计，管理查询使用缓存。宿主根据本地音乐已选择的扫描目录计算数量，初始值为零。Worker 的 `plugin.displayCount` 只接受当前选中根的 `{instanceId,rootIds}`。

## 在线曲目评论

评论按来源实例和平台曲目编号定位。插件独立声明查看、发表和回复能力。每次调用都校验握手实例、用户、任务和超时，结果回显同一 `context`。请求和响应结构见 [online.schema.json](online.schema.json)。

| 能力 | 方法 | 请求与结果 |
| --- | --- | --- |
| `comments.list` | `provider.online.trackComments` | `CommentQuery` → `CommentPage` |
| `comments.post` | `provider.online.postTrackComment` | `CommentPost` 省略 `replyTo` → `CommentReceipt` |
| `comments.reply` | `provider.online.postTrackComment` | `CommentPost` 携带原评论编号 `replyTo` → `CommentReceipt` |

查看时选择 `hot` 或 `latest`，每页 1—50 条。游标由插件绑定账号、登录代次、曲目、排序与分页大小。末页省略 `nextCursor`。评论及其引用均为纯文本。头像地址可省略，提供时须为符合该插件 `resources.imageHosts` 规则的 HTTPS 地址。

发送正文最多 140 个 Unicode 码点，允许换行。插件须在账号锁内核对 `accountId` 与 `accountRevision` 后发送。仅在平台明确确认后返回回执，允许省略平台未提供的新评论编号。超时或结果不明时禁止自动重发。

## Local Files 配置与扫描

Manifest 的 `configuration` 为插件提供的导入选项声明；不支持导入配置的音频插件发送null。Local Files 0.3.0声明 `local-import-v7`，字段为 `schemaRevision/importOptionsSchema/importDefaults/unavailableOptions`，标题与说明为纯文本。声明限制32 KiB、8层、每对象32属性；受限Schema支持有界字符串数组，拒绝外部引用/执行扩展。`ImportOptions` 和 `ScanScope` 保留必需 `excludePatterns` 数组，最多32条、每条UTF-8最多256字节；Host与发布范围共用根相对glob语义，见[扫描说明](../../../library/scanning.md)。规则排序绑定PlanDigest，cursor/grant不能在同任务中换规则。

`ImportOptions`、`ImportOverrides` 与 `ScanScope` 包含可选布尔字段 `skipHidden` 和 `respectNoMedia`。新实例默认均为 `true`，分别跳过点开头及 Windows 隐藏属性条目、跳过含 `.nomedia` 的目录及子树。旧持久计划省略时继续按 `false/false` 解释，旧摘要保持不变；配置声明的 `importDefaults` 则总是显式发送两个字段，包含 `false`。

宿主实际执行根授权、递归上限和排除，不依赖worker自行过滤后声称完整。Host 将隐藏内容与 `.nomedia` 的动态排除附加到内部发布证据，并校验 Worker 返回页与该 Host 枚举页一致；排除证据不增加 wire 字段，Worker 无权声明。数据库对账保留被排除范围的旧记录。默认开启的 `importLyrics:true` 与 `importArtwork:true` 分别接入扫描后的持久歌词、封面补缺；已有显式关闭的配置继续生效。导入需要可用本地Scraper，逐目标失败不伪装成功；封面保存到部署数据目录中的媒体存储，见[自动补缺](../../../metadata/metadata.md#导入歌词与自动补缺)。

`provider.scan` 携带 scope（rootId/rootIdentity/recursive/maxDepth）、planDigest 和 Host 生成的单页 grantId。Worker 调用 `host.entries` 必须携带该 grantId；授权绑定任务、代次、范围和游标，不能跨任务、根或选项重用。返回页包含 scanId/generation/page/planDigest，末页 complete 还须结合 issues 和根身份决定是否可以发布完整请求范围。recursive=true 且 maxDepth=0 表示不限深度，不能映射为64；recursive=false/maxDepth=0 只覆盖根本层，正数深度1—64保持既有语义。Host目录遍历、目录监听和数据库缺失对账使用同一范围规则；范围外曲目不能被标记缺失。

本地 Entry 的 fileIdentity 为原始文件身份，linkCount 为实际硬链接数。NAS 按已核对的根身份、相对路径和协议文件标识区分来源，缺少协议文件标识时使用内容摘要。每个路径独立建档，linkCount 为 1，跨路径的重命名和硬链接归并均待另行验证。持久来源身份由 Host 命名空间状态维护。`provider.resolve` 返回受限资源引用，rootId/relativePath 只在受信任控制面使用，浏览器看不到它们；Host 实际打开时仍需验证根、版本和授权。

本地作品包使用 `provider.observePackage` 精确观察接口，请求为 `PackageObserveRequest{entries: Entry[]}`，结果为 `PackageObserveResult{items: Observation[]}`。它仅适用于已握手的 Local Files 实例，宿主核对当前所有者、实例读租约、授权根、根身份和配置修订后，将完整包快照中经音频插件实际内容检测的音频条目发送给插件。每批 1—200 项，请求参数 JSON 最多 349525 字节；宿主按编码字节预算拆批，为返回名称和 JSON-RPC 信封保留空间。结果必须等长、同序，逐项匹配根、相对路径、版本、大小和 MIME；`sourceRef` 必须等于当前 `externalId`，批次和整包均不能出现重复身份。插件沿用常规扫描的文件身份、硬链接规则及 `track-{externalId}` 状态，后续仍通过现有 `provider.resolve` 播放。

作品包枚举由宿主完成，插件不得扩展请求、调用目录扫描补充条目、凭相对路径读文件或发布数据库记录。宿主在调用前后复核条目并重新比较整个包快照，必要的音轨元数据探测使用宿主受权读句柄。包仅代表选定目录，观察结果没有 `complete` 或扫描覆盖凭据，**不能调用完整扫描 Publish，也不能将包外曲目标记为缺失**；持久化必须使用作品包的精确新增或更新事务。普通扫描依旧使用 `provider.scan` 及其独立范围凭据。

宿主对包读取实行 30 秒期限、5000 个枚举节点（含遍历中遇到的排除项）、32 层深度、累计 2 MiB 相对路径字节和单路径 4096 字节上限，超限或读取不完整直接失败。目录选择一次最多返回 1000 个子目录，并限制检查条目数量；不截断结果。包保留全部有效目录树，忽略常规扫描 `recursive/maxDepth` 裁剪，但遵守当前根的隐藏项、`.nomedia` 和排除规则。拒绝绝对路径、盘符、反斜杠、父目录、非规范路径、链接祖先及遇到的链接条目；文件使用版本引用，根与包内每个目录身份纳入快照。附件正文不进入控制协议，受权稳定读取绑定实例租约，取消实例操作会关闭读取保护。当前仅 PNG/JPEG/GIF 可归为图片预览，普通文本归为文本，其余文件（含 WebP）仅供下载。

观测字段中必需但可为 `null` 的 `bitrateMode` 与 `providerSha512`：模式仅接受 `cbr/vbr/unknown`，摘要必须是 128 个小写十六进制字符。`bitrateBps` 仅接受正整数或 `null`，质量档位不能作为数值。Provider 的摘要与码率属于申报证据，不能自行声明 `verified` 或选择 `bitrateOrigin`；Host 单独记录其实际探测来源，并将证据绑定到当前资产、版本、扫描代次和算法配置。未知值须显式发送 `null`。

`track.details` 能力使用 `provider.trackDetails`，请求为 `ResolveRequest`，结果为插件提供的 `TrackDetails` 有序纯文本分组。在线版本使用 `provider.online.trackDetails` 与 `OnlineReference`。宿主只在校验曲库内的来源实例后调用；本地详情额外校验当前文件版本。此详情接口允许用户查看来源内的相对路径和根标识，仍不暴露服务器绝对路径。结构、上限与错误语义见[来源曲目详情](../../../library/source-track-details.md)。

## 取消、错误与 Host 服务

`$/cancelRequest` 是无 ID 通知，其 params.id 指向在途调用。已返回后取消幂等；已取消的晚结果只可回收，不可发布。重复终态、重复活跃 ID、未知响应 ID 都视为协议错误。取消不是强制 OS 沙箱；拒绝退出的受管 Worker 由 Host 在宽限期后回收。

JSON-RPC 数值码：-32700 解析错误、-32600 非法请求、-32601 未知方法、-32602 非法参数、-32603 内部协议错误；业务失败统一 -32000，并在 data 给出稳定 code/retryable/retryAfterMs。明确不支持的已识别能力返回 `UNSUPPORTED`。不能以空成功响应代替未实现功能。

Local Files的文件通知由宿主按实例 `config.watch` 调度，不新增Worker自行遍历或提交任意路径的能力。通知只产生合并扫描提示，仍使用当前声明、已授权根、实例默认范围和新的受限任务授权。通知丢失/不可用以周期完整复核补漏；活动或重试等待中的任务不会被事件洪峰重复替换，paused停止自动提交。协议中的增量扫描仍须完整覆盖声明scope才可发布；不得把通知列表冒充完成观察。目录监听与资源上限见[扫描说明](../../../library/scanning.md)。

Host 的 `host.entries` 返回固定根身份的 Entry 页；`host.state.get/compareAndSet` 使用实例隔离的 key/revision/value。value 是限额 512 KiB 的状态字节（Go `[]byte` 的 Base64 JSON 编码），仅保存身份等小型状态，不能承载音频正文。`host.resource` 由 Host 检查受限相对路径后分配不透明引用；Worker 不自行签发引用。

来源插件可在 `provider.scan` 调用期间通过 SDK 的 `Peer.ListResources` 调用 `host.resource.list`。传入本次调用的 `grantId`、`rootId` 和目标目录的相对 `path`，根本身用 `.`。宿主从该授权根枚举直接子项，执行深度、排除、隐藏和 `.nomedia` 规则，跳过链接。范围内的歌词、封面、文本等普通文件也可列出。调用结束或任务取消后授权立即失效，跨实例、跨根请求被拒绝。

`kind` 可省略或取 `all`、`file`、`directory`。`limit` 取 1–200，`offset` 从 0 起，最多 100 万。返回 `entries` 包含名称、类型及已知的文件字节数。HTTP 响应未声明长度时省略 `sizeBytes`。翻页时复用相同目录及筛选条件并使用 `nextOffset`，省略表示结束。分页按底层直接条目计数，筛选后为空的页仍可能有下一页。列表调用仅授予枚举权限，完整扫描仍需 `host.entries` 生成发布凭据。

## 音频处理

在线来源在 `provider.online.audioOpen` 内通过 `host.resource.authorizeHTTP` 申请读取媒体。请求包含相同的 `context` 和 HTTPS `origin`。宿主按活动任务、实例及平台登记的 CDN 复核，成功返回空对象。HTTP 文件读取插件对首次请求和每次重定向都执行此检查，媒体签名路径、查询参数与凭据保留在读取方。新旧在线 Worker 通过 `online-resource-v5` 修订区分。

音频 Worker 的 hello 额外接收已由 Host 探测的 capabilities。`audio.describe` 返回实际工具摘要、profile 和 PCM；`audio.prepare/start` 接收固定计划与 loopback input/output 任务通道。音频二进制由任务限定的 loopback HTTP 传输，不写入控制面。宿主注入的 FFmpeg 绝对路径和可执行文件摘要仅在受信任配置边界使用，不发送给 Web。取消仍使用统一取消通知。

分段播放使用 `audio.cue.prepare` 和 `audio.cue.start`。两者要求 `plan.cue` 携带每秒 75 帧的起止位置，`plan.positionMs` 使用相对该区间起点的偏移。宿主将连续曲目合并为一个总区间，处理器只需输出一条连续的音频流。普通 `audio.prepare` 和 `audio.start` 禁止携带 `cue`。旧 Worker 无法处理分段请求时终止该次播放，防止误播整轨。参见[分段播放](../../../playback/cue.md)。

服务端调用音频 Worker 时始终设置 `disableEffects=true` 和 `disableChannelMix=true`。Worker 只完成必要的编解码及输出格式适配。

安装包的 `release.json` 记录官方 FFmpeg Worker 的实现版本，Host 对其 pluginId 与 pluginVersion 作精确匹配。旧版本在发送音频请求前被拒绝。`plan.profile` 包含实际目标码率：MP3 立体声使用 `mp3-<kbit/s>`、单声道使用 `mp3-mono-<kbit/s>`，Opus 的非默认目标使用 `opus-<布局>-<bit/s>`；Host 与 Worker 从同一 ID 解析确切编码参数，动态 Opus ID 的码率后缀必须等于描述中的 `bitrateBps`。范围与默认值见[音频处理](../../../playback/audio-processing.md)。Server 与显式外部音频 Worker 必须配套升级；其他 Provider/NCM/Scraper 的 Worker 版本不因本扩展改变。

`plan.decodeOutput` 可省略以沿用 `pcm_f32le`，也可指定 `pcm_s16le`。实际解码输出使用 WAV 携带原声道掩码；此字段不改变播放编码 profile。`capabilities.decodeOutputs` 声明实际可用的 PCM 输出，`transcodeFormats` 声明显式转码支持的格式。`audio.decode` 与 `audio.transcode` 使用 `AudioCodecRequest`：前者只接受两种 PCM，后者接受 MP3、FLAC、Opus/WebM 或 WAV；两者均不执行播放 DSP，正文通过任务通道传输。`maxOutputBytes` 在宿主与 Worker 两端校验，上限为 1 GiB，SDK 调用省略时为 256 MiB；随机读取结果由任务临时文件承载，关闭、取消或错误时回收，不能改写来源文件。完整链式语义见[音频编解码插件](../../../plugins/audio-codecs.md)。

Capabilities 的 `normalization` 明确报告是否具备指纹 PCM 规范化能力。`audio.normalize` 使用单独计划 `taskId/assetId/startMs/durationMs` 与宿主限定的输入、输出通道；起点范围为0—86400000毫秒，请求长度10000—120000毫秒，拒绝增益或其他 DSP 参数。输出固定为11025 Hz、单声道、s16le，规范化版本为 `s16le-mono-11025-floor-range-v1`，两端点按绝对样本位置向下量化。控制响应只含实际格式、样本起点/数量和解码器版本/摘要，不含 PCM 字节；宿主复核实际字节数、范围和工具身份。尾部不足请求长度不能补零扩窗，后续指纹质量判断与实际覆盖分开记录。

## NCM

此节定义 NCM 解密 Worker 的任务绑定与二进制通道。[容器格式与播放路径](../../../playback/ncm.md)

NCM Worker 使用 `musicfs.plugin.decoder.ncm` 标识、`audio` 角色与 `audio.decrypt` 能力，默认在主进程运行，不依赖 FFmpeg。`host.hello` 的 instanceId 为配置实例 UUID，configRevision 为 `1`；nonce 是 24 个随机字节的 48 位小写十六进制串。一个 Worker 只接受一次 `ncm.open`，绑定 taskId、assetId、nonce、inputUrl 和加密输入 size，拒绝重新绑定。返回同一任务身份、outputUrl、解密后的 size 与 metadata；format/MIME 由解密正文确认，仅支持 MP3/FLAC，未知标签省略，不下载封面或任何外部资源。请求中没有源路径、原始音频或密钥。

外层有封面时，`ncm.open` 额外返回可选 `artwork: {url, size}`。封面服务使用独立的随机 loopback 端口，URL 必须为 `http://127.0.0.1:<port>/<nonce>/artwork`，固定本次任务的 nonce 和 artwork 路径；`size` 为有效 `coverLength`，不包含预留容量，缺少封面则省略整个字段。音频偏移仍按 `coverCapacity` 计算，封面通过独立 Range 读取器提供，不改写 MP3/FLAC。Host 将其转换为音频 SDK 的 `artwork` 附件，再交本地 Scraper 验证；NCM Worker 不生成图片候选或缩略图。内置与显式外部执行使用同一字段及通道约束。

NCM 的 input、output 及可选 artwork 通道均只监听 `127.0.0.1` 随机端口，路径包含本次 nonce；接收方校验完整任务绑定及精确 URL。音频与封面只允许单段显式 `bytes=start-end` GET，每段最多 64 KiB；返回必须为 `206` 且 Content-Range 的起止/总长、Content-Length 完全一致，禁止重定向、代理、压缩响应及其他地址。每个通道最多接受 8 个连接、4 个并发请求，设定标头、读写及空闲超时。内置实现固定于受信任 Server 构建；显式外部模式由 Host 校验 Worker SHA-256，每次打开也复核；默认同时最多 2 个任务，最多可配置 8 个。启动及打开共限 5 秒，单任务最长 2 分钟。上层须在生命周期内读取或拷贝解密内容与附件；取消与 Close 一并回收音频、封面能力 URL、控制管道、所有任务 HTTP 服务及任务上下文，只有显式外部模式回收插件进程，不保留可复用输入能力。

## 本地 Scraper

本节定义本地提取协议。支持的标签、图片格式和依据见[本地歌词与封面](../../../../plugins/scraper/local/README.md)。

独立 `musicfs.scraper.local` 使用 `scraper` 角色和 `scrape.search/scrape.fetch/lyrics/artwork` 声明。专用 `host.hello` 固定实例、owner/task上下文、来源/资产版本、媒体修订及一次性 loopback baseUrl。一次会话最多30秒，只能搜索一次；`scrape.search` 接受已授权资源描述、字段、语言和可选查询信息，返回最多64个候选及问题。候选以字段、声明语言、格式、大小、SHA-256、embedded/container/sidecar 来源依据和资源版本描述内容，不含正文。当前wire保留原声明语言，业务层将常见ID3别名规范为主语言，封面语言归空，并明确拒绝不支持的非空查询修正。

容器封面使用 `Resource.kind=artwork`、`Resource.match=containerEmbedded`，与音频资源独立传入；正文读取仍受任务资源引用、大小和来源版本约束。Scraper 校验图片后返回 `origin=container`、`basis=containerEmbedded` 候选，不能将容器附件伪装成音频标签或同目录文件。附件由宿主从解码链汇集，Scraper 不连接 NCM 专用通道，也不需要解析 NCM。

`scrape.fetch` 只能提取同会话已搜索的候选，目标及输出引用必须匹配。Host 提供最多32个资源，资源/输出引用均为48位小写随机十六进制标识，不是路径；旁置输入总预算32 MiB，音频仅通过受限读取器访问。正文走本次nonce限定的 `127.0.0.1` 二进制通道，每段读取最多64 KiB，不经控制JSON/Base64。禁止代理、重定向和插件指定路径，宿主二次校验实际格式、长度、摘要及源稳定状态。公开HTTP候选移除内部资源引用/版本，预览内容交由MediaStore权限管理；插件本身不能选择内容、写原文件或合并录音。

Schema 校验消息结构，运行时另行检查 nonce、端口、输入输出长度和会话生命周期。内置插件共享宿主进程，显式外部进程使用其操作系统账户权限。

## 本地插件配置持久化

Local Files 目录与导入/监听设置通过管理 API 持久化到 Server 的插件配置数据库。本机音乐根引用「本地文件读取」的 `readRoots`（`local://标识`），远程音乐根引用远程读取插件 YAML 中的 `locations`（`resource://位置ID`），两者都可选择对应子目录。宿主提供按实例隔离的 host.database.get/compareAndSet，受管目录设置仍经权限检查与排空重建。具体接口、旧配置兼容及客户端影响见[插件配置数据库与目录管理](../../../plugins/plugin-configuration.md)。

宿主持久扫描计划 `ScanPlan` 支持可选 `rootOptions` 映射，键限本次所选根 ID，值为该根完整有效导入选项；优先级为插件默认、实例默认、目录覆盖、本次请求覆盖。目录覆盖包含递归、深度、隐藏项、`.nomedia`、排除规则和歌词导入。计划摘要绑定目录选项，扫描枚举、监听目录、发布清理及歌词触发均使用目标目录的有效值。省略映射的旧计划含义及摘要不变；Worker 仍接收现有按根 `ScanScope`，不增加物理路径或权限。新增计划须由更新后的宿主恢复，不能降级为忽略目录选项的旧宿主。任务响应以可选 `effectiveRootOptions` 公开这些目录选项，未列出的目录使用 `effectiveOptions`。
