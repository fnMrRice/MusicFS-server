# 在线资料刮削插件

各插件的数据来源、实际请求和上游文档见[刮削与在线音乐源的接口来源](../plugins/provider-api-sources.md)。

在线资料搜索失败后，由用户手动再次搜索。平台返回 HTTP 错误时，可通过响应中的 `error.scraper.pluginId`、`reason` 和 `upstreamStatus` 核对来源和状态码。`upstream` 表示本次访问收到了平台响应，`cooldown` 表示前一次平台响应要求的等待时间尚未结束，本次搜索会直接返回。`busy` 表示 MusicFS 的并发搜索已满。平台给出有效等待时间时，响应会带上 `Retry-After` 和 `error.retryAfter`（秒）。页面上的请求编号可用于在服务日志内找到对应原因。

打开作品详情中的「搜索在线资料」，或从曲目入口搜索歌词、封面。选择内容和来源，核对候选的版本、来源页面及预览后选用。作品资料按字段保存，并保留来源编号；后续编辑作品标题或简介会保留已选曲目表和图像。选用来源曲目的歌词或封面会发布到媒体对象库，并通过现有媒体修订与人工锁生效。

「曲目列表 → 专辑」打开具体专辑后，点击专辑名右侧的「详情」可查看已保存资料和平台页面。在详情中点击「刷新资料」左侧的「搜索」，可查询专辑详情、完整曲目表和封面。先选择发行版，再以同一来源编号读取全部曲目，预览后一并保存；上游未返回完整曲目时不发布半份资料。MusicBrainz、iTunes、Bangumi、网易云音乐和 QQ 音乐都支持填写相应的 HTTPS 专辑页面。插件从页面地址提取发行版编号，再向平台目录查询。「未知专辑」没有独立专辑身份，不提供此入口。

选用结果按当前音乐专辑和字段保存，并在同一事务补齐专辑曲目：优先复用专辑内唯一精确匹配的已有曲目，缺少音源的曲目建为资料条目，以灰色显示；按平台碟序和曲序排列。相同发行版重刮按位置复用身份，保留人工编辑及真实来源，不重复建档。原来额外关联的曲目继续保留，排在平台曲目之后。「全部曲目」仍使用有来源过滤。保存校验专辑修订并支持幂等重试，刷新、重启后仍可读取。

首次读取平台专辑详情和曲目表后，再次预览同一发行版时优先使用缓存。要核对平台的最新资料，可在预览中点击「刷新预览」，或从已关联专辑的「刷新资料」入口重新读取。刷新成功后展示新资料，写入曲库仍需确认选用或合并。

专辑依次选用已选封面、专辑详情图片、专辑原图、曲目和当前可见来源的封面。曲库返回同源的鉴权地址。对于第三方图片，首次读取时由对应插件按账号的代理设置下载，服务端校验图片并保存在本地。再次打开、刷新列表或重启服务都会复用缓存。专辑详情中的「更新封面」会重新下载，成功后替换旧图，失败时仍可查看原图。

专辑名可在编辑页面手动修改。只读的 `originalName` 保留首次名称。

曲目和歌手可分别保存多种语言的名称。曲目接口使用 `localizedTitles`，歌手使用 `localizedNames`。每项包含 BCP 47 语言标签 `language` 和名称 `title`，同一语言可有多个别名。使用曲目名称或已保存的别名均可查询。在线资料中的主名和别名可在曲目主行的「更多 → 搜索在线资料」中确认，歌词和封面按所选来源版本保存。

在同一专辑中勾选曲目并指定保留的主曲目后，`POST /api/v1/library/albums/{id}/merge-tracks` 一次提交选中的有来源及无来源曲目。请求带专辑修订、录音关联修订、每首曲目修订及幂等键。多个独立来源合为同一录音时，结果可以取得新的录音编号，调用方按响应中的 `trackId` 读取结果。当前专辑的手工合并在同一发行版重刮时生效。如果这些歌曲同时占用了另一张专辑的不同平台曲位，服务端返回 `ALBUM_TRACK_SLOT_CONFLICT`，用户可先核对另一张专辑。

iTunes 刮削以所选商店的名称为主。查找日文作品时，在「更多查询条件 → 查询地区」填写 `JP`，或粘贴带 `/jp/` 的 Apple Music 专辑页面。日本商店的搜索和读取均显式请求日语（`lang=ja_jp`）。日区专辑候选按编号批量补查歌曲行，优先使用同一发行版歌曲行中一致的专辑名。补查失败、缺少名称或名称冲突时，保留原有专辑候选。具体写法取决于 Apple 收录的资料。留空地区时默认美国商店；使用专辑页面时，以链接中的地区为准。

插件会向日本、美国和台湾商店批量查询曲目及歌手的其他写法。同一首歌须同时匹配 Apple 曲目编号和专辑编号。曲名和完整艺人署名都参与专辑曲目匹配，合作曲按完整署名核对。独立歌手资料按 Apple 艺人编号取得别名。商店没有返回语言标签时，其他名称以 `und` 保存，可在曲库里再指定语言。地区无授权、补充查询失败或超时，仍可选用所选商店的资料。Bangumi 的中文章节名使用 `zh`，MusicBrainz 的别名保留其提供的语言标签。

Bangumi 的音乐章节可以把艺人署名写在曲名里。插件会将能够识别的署名单独放入艺人栏，将本曲明确标注的作曲者放入作曲栏。同名曲的不同演唱版本各占一个曲序。此前已保存的专辑可从「刷新资料」选择 Bangumi，读取后勾选「曲目表」并合并。服务端按章节编号更新可确认的旧刮削占位曲目，已编辑的显示名和本地音源资料会保留。

专辑可以同时关联多个平台。在专辑详情中点击「搜索」，每次选择一个资料平台。切换平台可继续查找其他来源，点击「编辑资料」可新增、修改或移除各平台的页面。专辑的 `sourceLinks` 为 `{pluginId,url}` 数组，每个平台可以保存一个无凭据的 HTTPS 页面。旧版保存的链接在升级时迁入。选用新来源的资料也会关联其页面。单独保存链接后，可在「刷新资料」中选择平台，再读取完整详情和曲目表，比较后勾选要合并的字段。

对比合并支持名称、歌手、发行日期、发行商、音乐风格、说明、封面和曲目表。只发布明确勾选的字段，未选的已保存详情也保持；部分日期保留年份／年月精度，完整日期才写主发行日期。选择封面时替换旧专辑封面选用，选择曲目表时才同步实际曲目与顺序。名称修改不改变原名，合并不修改用户已保存的关联页面。详情的来源编号与页面记录最近一次合并平台，保留下来的人工或旧字段不会因此被覆盖，也不表示这些字段全部来自最近平台。专辑修订保护关联变更后的旧比较，保存回执支持候选失效后的幂等重放。

| 插件 | 声明的内容 | 查询方式 |
| --- | --- | --- |
| 网易云音乐 | 曲目详情、歌词、专辑详情、完整专辑曲目、封面、歌手详情及图像 | 按名称或相应的歌曲、专辑、歌手编号搜索。支持 `music.163.com/album?id=…` 及 `/#/album?id=…` 专辑页面。 |
| QQ 音乐 | 曲目详情、歌词、专辑详情、完整专辑曲目、封面 | 按名称、歌曲 MID 或专辑 MID 搜索。专辑页面可使用 `y.qq.com/n/ryqq/albumDetail/{MID}` 或 `/n/ryqq_v2/albumDetail/{MID}`。 |
| MusicBrainz | 曲目详情、专辑详情、专辑曲目、歌手详情 | 名称、对应实体的 MBID，或录音的 ISRC。[接口](https://musicbrainz.org/doc/MusicBrainz_API) |
| Cover Art Archive | 专辑封面 | 具体发行版 MBID，或用专辑名找到对应版本。[接口](https://musicbrainz.org/doc/Cover_Art_Archive/API) |
| LRCLIB | 歌词 | 歌名、艺人、专辑、时长，或歌词记录编号；返回同步 LRC 或纯文本。[接口](https://lrclib.net/docs) |
| iTunes Search | 曲目详情、专辑详情、完整专辑曲目、歌手详情及接口提供的封面 | 名称、商店编号或专辑页面。地区使用两位国家或地区代码，例如 HK、TW；页面地区可直接用于查询。封面采用接口实际返回的地址，不猜测放大地址。[接口](https://performance-partners.apple.com/search-api) |
| Bangumi | 作品及专辑详情、专辑曲目、封面、歌手详情和歌手图像 | 搜音乐条目或人物，或提供相应的条目／人物编号。图像取自条目封面或人物头像。[接口](https://bangumi.github.io/api/) |
| DLsite | 作品详情、封面 | 用 RJ 作品编号精确查询，使用商店页面自身的 JSON 接口。字段和访问能力可能随商店变更。 |
| CUETools Database（CTDB） | CD 专辑详情、曲目表、封面 | 按光盘目录（TOC）精确查询，返回各发行版的资料来源及可用封面。[CUETools 的 EAC 插件说明](https://cue.tools/wiki/CTDB_EAC_Plugin) |
| GD3 | CD 专辑详情，内含该发行版的曲目 | 用获得应用授权的 Web Service 账号按 TOC 查盘，再按 GD3 发行编号读取详情。[GD3 接口指南](https://www.getdigitaldata.com/GD3_Web_Service_Guide.pdf) |
| AcoustID | 录音识别 | 提供整曲 Chromaprint 指纹与时长（秒），返回候选 MusicBrainz 录音编号。部署时在 Server 进程设置环境变量 `MUSICFS_ACOUSTID_API_KEY`，重启后启用。免费服务适用非商业使用。[接口与注册](https://acoustid.org/webservice) |

网易云音乐和 QQ 音乐从各自的公开目录读取资料，无需启用对应的音乐源或登录平台账号。网易云歌词正文只有「纯音乐，请欣赏」时，插件跳过该候选。如果该来源没有其他匹配歌词，自动搜索会继续尝试下一来源。QQ 音乐按歌曲 MID 查询歌词，上游提供时间标记时返回 LRC 格式。

歌词自动搜索默认依次尝试本地、网易云音乐、QQ 音乐。账号可以增加 LRCLIB、移除来源或调整顺序。`GET /scrapers/lyrics-auto-settings` 返回当前修订和 `pluginOrder`，保存时通过同一路径的 PUT 提交 `expectedRevision` 和完整顺序。空数组关闭自动查找。`POST /scrapers/lyrics-auto-search` 只返回首个命中来源的候选。指定 `localOnly` 和 `sourceTrackId` 可单独查询该曲目的本地歌词，即使自动顺序中已移除本地，也可使用此方式查询。本地候选仅可选回对应的曲目和文件版本。

作品以来源链接保存图片，预览时由浏览器向相应站点加载。对曲目选用封面时，Server 按图片主机声明验证下载和重定向，再经媒体服务校验图片字节。每个字段展示的候选取决于上游实际收录。在线查询在用户主动操作时发起，本地目录扫描保持原有导入策略。

## 根据抓轨目录查找 CD 资料

在「创建专辑」或 CD 专辑详情的「搜索在线资料」中，选择 CTDB 或 GD3。扫描抓轨目录时，如果能从 EAC 日志提取光盘目录，页面会填入「光盘目录（TOC）」。也可手工输入。各轨起始扇区按顺序用冒号分隔，最后一项是末轨结束扇区加一。例如两轨 CD 的起点为 0 和 14920，最后一个扇区为 32844，应填写 `0:14920:32845`。数据轨起点用负号标记。ASMR、电台及普通曲库专辑的自动刮削使用各自的资料来源。

CTDB 按原盘布局查询发行资料，可能找到具有相同布局的多个版本。选用前可比较来源、发行日期和曲目次序。MusicFS 通过只读的元数据接口查询，发给 CTDB 的是扇区布局。封面随上游收录情况提供。[CUETools Database](https://cue.tools/wiki/CTDB)

GD3 需要 Get Digital Data 授权给本应用的 Web Service 账号。向服务方取得账号后，在 Server 进程设置 `MUSICFS_GD3_USERNAME` 和 `MUSICFS_GD3_PASSWORD` 并重启。缺少任一凭据时，插件列表显示为不可用。服务方另行提供的 EAC 试用及订阅面向 Exact Audio Copy。[GD3 应用授权说明](https://www.getdigitaldata.com/GD3_Web_Service_Guide.pdf) · [EAC 账号说明](https://www.getdigitaldata.com/AppSignUp/EACSignUp)

GD3 先使用 `MatchCDID` 查盘。有且仅有一个精确匹配的发行编号时，插件调用一次 `RetrieveAlbum` 并在同一份专辑详情中返回上游提供的曲目。匹配含糊时先列出候选摘要，点击候选上的「读取此发行的完整资料」，或在「GD3 发行编号」输入候选编号再次搜索，即可读取该版的曲目。专辑封面可选用目录图片、手动上传的图片或其他刮削来源的封面。每次实际读取详情可能消耗账号配额，主动刷新预览也会重新访问上游。[GD3 Web Service 契约](https://gdwebservice.getdigitaldata.com/GD3.asmx?WSDL)

## 专辑自动刮削

`GET /library/albums?unscrapedOnly=true` 在分页前按当前账号筛出尚无已保存刮削字段的专辑，可叠加来源和名称筛选。仅搜索、预览或编辑平台链接不会改变这一状态。

`POST /library/albums/{id}/auto-scrape` 使用专辑中的实际音源选择刮削平台。请求体可传入 `providerInstanceId` 指定当前查看的来源，或使用 `{}` 自动判断。单张和批量自动刮削使用相同规则。已从音源确认发行编号、且对应刮削插件在当前搜索范围内可用时，直接按编号读取详情和曲目表。平台返回其他编号或原曲核验失败时，跳过这次选用。

按名称查找时，先从真实音源的首位署名中，选出覆盖不同曲名最多的一位艺人。每个平台先用专辑名和这位艺人检索，再单独用专辑名查找合辑等发行版。两次查询共用该平台的搜索时限，同平台的相同发行版只核对一次。

服务端按专辑名匹配度、艺人署名和平台优先级排序，最多核对三个发行版的曲目表。只有至少一首曲目的曲名和一位署名艺人同时匹配当前范围内的同一首真实音源曲目时，才返回该发行版的详情令牌 `candidateToken` 和曲目表令牌 `albumTracksToken`。无合适候选时返回空列表。Web 使用 `PUT /library/albums/{id}/auto-scrape` 提交配对令牌、原专辑修订、来源范围及幂等键。保存事务复核匹配，证据失效返回 HTTP 422 和 `ALBUM_TRACK_MISMATCH`。批量任务使用相同的保存条件。

本地来源默认按 MusicBrainz、Apple Music（iTunes）、网易云音乐查找。网易云音乐或 QQ 音乐来源优先使用对应的平台。`GET /scrapers/album-auto-settings` 读取当前曲库的 `revision` 和 `localPluginOrder`。`PUT` 同一路径时提交 `expectedRevision` 和按优先级排列的插件 ID，至少保留一个来源。

## 每个插件的代理设置

在「插件管理」中点击对应刮削插件的「配置」，可为当前账号的这个插件选择网络方式。默认「跟随服务端环境」使用 Server 进程的 `HTTP_PROXY`、`HTTPS_PROXY` 和 `NO_PROXY`，不会自动读取浏览器、Windows 系统代理或 PAC；「直连」忽略环境代理；「自定义代理」要求填写代理地址。

自定义地址支持 `http://`、`https://`、`socks5://` 和 `socks5h://`，例如 `http://127.0.0.1:7890`。地址以 Server 所在主机为准；部署在容器中的 `127.0.0.1` 指向容器本身。当前自定义地址不支持用户名和密码，也不接受路径、查询参数或片段。需要认证的服务端环境代理仍由 Go 的环境代理机制处理，其凭据不会进入配置页或插件管理快照。

设置按账号和插件独立保存，重启后保留，保存后新请求立即生效；正在进行的请求继续使用开始时的设置。搜索、同一插件内部的跨站查询、Server 的曲目封面下载及允许的图片重定向使用同一代理配置；Cover Art Archive 内部的 MusicBrainz 查询也遵循 Cover Art Archive 的设置。作品／专辑页面直接展示的远程图片由浏览器访问，不经过服务端代理。图片主机与重定向白名单仍生效。

在线插件通过 `sdk/scraper.SettingsProvider` 自行声明 `scraper-proxy-v1` 设置页，字段为 `proxyMode`（`environment`、`direct`、`custom`，默认 `environment`）和 `proxyUrl`（默认空字符串）。宿主复用 `GET/PUT /api/v1/plugin-settings/{pluginId}` 及现有每用户持久表，保存前执行插件校验；非法地址不会覆盖已保存值。设置保存使用乐观修订，过期请求返回 `CONFLICT`；响应不确定时重新读取确认，不提供设置写入的成功幂等重放。

## 插件与 HTTP 契约

插件实现 `sdk/scraper.Plugin`，提供 `Descriptor` 和 `Search`。声明包括 `type=scraper`、稳定的插件编号、支持的 `fields` 和配置状态。图片来源通过 `imageHosts` 显式声明。插件管理按 `scraper` 用途列出，内置能力直接取插件声明。

- `GET /api/v1/scrapers` 列出在线插件及其字段。`requiresDiscToc: true` 表示查询时必须提供 `query.discToc`。例如向 `/api/v1/scrapers/musicfs.scraper.ctdb/search` 发送 `{"field":"albumDetails","query":{"discToc":"0:14920:32845"}}` 可仅凭 TOC 搜索。服务端校验扇区顺序、数据轨位置和整碟终点。GD3 还接受 `query.externalId` 指定本次 TOC 匹配的发行编号。本地提取实例按原有 `GET /api/v1/scraper-instances` 查询。
- `POST /api/v1/scrapers/{id}/search` 接受一个字段和结构化查询，查询结果包括来源信息及短期候选令牌。Server 在内存中缓存 `albumDetails` 和 `albumTracks` 的查询结果，按曲库、插件、设置修订和查询条件区分。缓存最多保留 24 小时，在容量不足或服务重启后重新读取。客户端可在请求顶层传入 `"refresh": true` 主动访问上游。刷新失败时返回错误并保留此前成功的结果。命中缓存的搜索也会签发新的选用令牌。
- `PUT /api/v1/works/{id}/scraped-fields/{field}` 人工选用作品的一个字段。请求提供 `pluginId`、`candidateToken`、`expectedRevision` 和幂等键。用 `GET /api/v1/works/{id}/scraped-fields` 读取已保存的资料。
- `GET /api/v1/library/albums/{id}/scraped-fields` 读取曲库音乐专辑已选用的资料；`PUT /api/v1/library/albums/{id}/scraped-fields/{field}` 按音乐专辑修订选用 `albumDetails`、`albumTracks` 或 `artwork`，请求提供 `pluginId`、`candidateToken`、`expectedRevision` 和幂等键，成功返回新的 `revision`。重放相同成功请求不依赖短期候选仍然有效。
- `PUT /api/v1/library/albums/{id}/scraped-fields` 原子选用详情和全部曲目，请求为 `{expectedRevision,pluginId,candidates:{albumDetails,albumTracks,artwork?}}`，候选值均为短期令牌；要求同插件、同发行版，且曲目表非空。成功后统一递增专辑与曲库修订并返回 `{revision}`。单字段接口仍可独立选封面。
- `PUT /api/v1/library/albums/{id}/metadata-merge` 请求为 `{expectedRevision,pluginId,candidates:{albumDetails,albumTracks},fields:[...]}`，完整两候选仍须同插件及发行版；`fields` 为非空去重白名单：`name`、`artist`、`releaseDate`、`publisher`、`genre`、`description`、`cover`、`tracks`。选中的可空值缺失时清空该字段；名称不能为空。预览和合并分别进行，保存成功返回新的 `{revision}`。
- `PUT /api/v1/source-tracks/{id}/scraped-fields/{field}` 支持 `lyrics` 和 `artwork`。请求还需提供 `assetId` 与 `assetVersion`；修订从该来源曲目的媒体选择接口读取。成功后通过现有媒体接口读取正文与来源。
