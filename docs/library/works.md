# 内容类型与作品资料

本文描述手工作品资料；文件关联通过显式[导入本地作品包](work-packages.md)完成，不因建档自动关联 SourceAlbum、Recording 或来源曲目。总体阶段和界面目标见[内容库设计](../../../docs/content-library.md)及[作品库页面](../../../docs/ui-works.md)。

## 内容类型

登录后 `GET /api/v1/content-types` 返回 `{items:[...]}`。每项包含 `id/pluginId/pluginVersion/name/description/creditRoles/externalIdNamespaces/views`。具有独立作品库的插件还声明 `library`，其中 `order` 决定曲目列表之后的入口顺序，`icon` 指定图标，`trackListOptional` 决定是否可按作品将音轨纳入普通曲目列表。

`sdk/contenttype` 定义声明、标识符与资源限制，`src/library/contenttypes` 管理只读注册表。内置插件在 `plugins/content` 定义并在 Server 启动时装配。调用方取得独立声明副本。

| 类型 | 默认作品库入口 | 进入普通曲目列表的条件 |
| --- | --- | --- |
| `cd_album` | CD专辑，光盘图标 | 用户在该专辑开启 `showInTrackList` |
| `asmr` | ASMR | 仅在音声库浏览 |
| `radio` | 电台 | 仅在电台库浏览 |

普通音乐专辑在宿主曲目列表的专辑视图浏览。旧「音乐专辑」内容插件（`music`）已退役，存量作品及其已导入的文件包仍可按原作品 ID 读取。

CD 专辑支持艺术家、作曲、演奏者及发行目录编号。ASMR 支持社团、声优、脚本、插画和 `dlsite` 编号。电台插件管理本地录音作品。署名和编号由用户录入。

当前固定支持 `work-list/work-detail`，不允许自定义脚本、HTML或动作URL。内置声明随 Server 构建，尚无动态安装、类型启停管理、任意自定义字段或复杂视图组合。既有通用 Provider/Scraper Manifest 不增加或复用角色。

## 作品接口

| 请求 | 行为 |
| --- | --- |
| `POST /api/v1/works` | 新建曲库作品，校验已注册类型及其角色／编号命名空间 |
| `GET /api/v1/works/{id}` | 读取曲库作品；未知作品返回404；类型不再注册仍可读 |
| `GET /api/v1/works/{id}/cover` | 读取创建时保存的 JPEG 或 PNG 封面，按作品归属鉴权，缺少图片返回 404 |
| `PUT /api/v1/works/{id}` | 按 `expectedRevision` 替换基础资料，`discs` 可独立保留或清空，内容类型固定 |
| `GET /api/v1/works` | 在曲库中检索，返回 `items/nextAfter`，省略每项的 `discs` |
| `DELETE /api/v1/works/{id}` | 在数据库标记作品已删除，成功返回 204。清理前重复删除也返回 204 |
| `POST /api/v1/database/cleanup` | 清理曲库中已标记的作品及其资料、包和 CD 专辑关联，返回 `deletedWorks` 数量 |

删除立即从作品库隐藏该作品，其详情、封面和包随即无法访问。设置中的“清理数据库”执行后才永久移除作品记录。来源曲目由曲库独立管理，清理保留音频文件和来源曲目，只移除该作品和音轨的关联。

创建正文必须显式提供 `contentType/title/description/externalIds/credits/tags`；编辑用 `expectedRevision` 替代 `contentType`。空资料使用空字符串或空数组，不使用 null。修改要求允许的 Origin 和8—128字符的幂等键。同曲库、同操作、同键同参数重放原结果，不同参数409；窗口沿用内容操作的24小时。编辑修订不符返回409，不自动覆盖。

创建和完整替换均可传布尔值 `showInTrackList`，省略时取 `false`。仅声明 `library.trackListOptional` 的类型可请求 `true`。作品读取与列表均返回当前值。切换 CD 专辑展示后，新建的普通音乐查询使用新值，无需重扫或重新导入文件。

```json
{
  "contentType": "asmr",
  "title": "雨夜音声",
  "description": "手工录入的作品资料",
  "externalIds": [{"namespace": "dlsite", "value": "RJ123456"}],
  "credits": [{"role": "circle", "name": "示例社团"}, {"role": "voice_actor", "name": "示例声优"}],
  "tags": ["雨声"]
}
```

标题最多256字符，简介最多16384字符；外部编号最多32项，编号值最多256字符；署名最多128项，名称最多256字符；标签最多64项，每项最多64字符。字符串按规范去除首尾空白，简介允许换行及制表符，其他字段拒绝控制字符。角色、命名空间及类型使用小写 ASCII 标识符。相同编号允许出现在不同作品，不自动合并；单个作品的重复编号、署名和标签拒绝。

CD 专辑创建请求可携带 `discToc`，按 CUETools 格式记录各轨起点和导出区起点。可选 `coverImage` 接收 JPEG 或 PNG 的 base64 data URL，图片最多 512 KiB、宽高各不超过 2048 像素。选用在线封面时可改传 `coverUrl`，地址须使用 HTTPS 且属于已注册刮削来源声明的图片主机。初始专辑封面在编辑基础资料时保留。

返回 `workId/contentType/title/description/externalIds/credits/tags/showInTrackList/revision/createdAt/updatedAt`，时间为 UTC。作品列表与详情按需返回 `discToc` 和只读的 `coverPath`。封面依次取显式选用的 `artwork`、创建时设定的封面、详情配图和 `albumTracks` 配图。详情配图在 CD 专辑优先取 `albumDetails`，其他类型优先取 `workDetails`。本地图片返回作品封面端点路径，在线图片返回原地址。未知／停用类型可读，写入需要该类型仍注册。

## CD 分碟资料

`cd_album` 在创建和编辑时可写入 `discs`。作品详情按保存的顺序返回碟片和曲目。列表只给出专辑摘要，编辑前需读取详情。下面的片段展示两张碟都含有第 1 首的情况。

```json
{
  "discs": [
    {"number": 1, "tracks": [
      {"number": 1, "composer": "林海", "title": "序曲", "source": "Disc 1/01.wav"}
    ]},
    {"number": 2, "tracks": [
      {"number": 1, "composer": "", "title": "终曲", "source": "Disc 2/01.flac"}
    ]}
  ]
}
```

- 每张专辑最多 99 碟。碟号 `number` 取 0 至 999，在专辑内唯一，0 表示未编号。每碟必须带 `tracks` 数组，可为空，最多 999 首。曲号在同一碟内唯一，取 1 至 999。
- 每首必须有 `number`、`title` 和 `composer`。曲名和作曲各最多 256 个字符，曲名必填，未知作曲可用空字符串。可选的 `source` 为[作品包](work-packages.md)内相对音频路径，最多 4096 字节，使用正斜杠。同一路径绑定多曲时，每曲均须携带 `cue`，区间在整张专辑内互不重叠。未绑定时省略 `source` 或传入空字符串，同时省略 `cue`。该字段不授予文件访问权限。
- `cue.startFrames` 为起点，`cue.endFrames` 为不包含的终点，省略终点表示播放至文件尾。每秒 75 帧。保存时按起点校验区间，保留原数组顺序。详见[整轨 CUE 示例](../playback/cue.md#区间规则)。
- 每碟可提供 `coverImage`，格式和尺寸限制与本地专辑封面相同。没有独立封面时使用专辑封面。所有碟片连同内嵌封面序列化为 JSON 后合计最多 6 MiB。编辑请求正文上限为 6 MiB 加 64 KiB，创建时另为专辑封面预留空间。
- 编辑时省略 `discs` 保留原资料，传入数组替换整组，传入 `[]` 清空。未保存分碟时详情省略该字段。相同幂等键下，“省略”和“清空”是不同的请求。单碟可保存 `discToc`，创建多碟时需省略该字段。单碟改为多碟后清除旧 TOC。

## 检索与分页

`contentType` 精确类型、`q` 字面子串搜索标题／简介／编号命名空间及值／署名名称、`tag` 精确标签、`credit` 精确署名名称，条件之间取交集。`q` 使用 SQLite 的 ASCII 大小写折叠，中文原样匹配，不承诺 Unicode 大小写或拼音检索。SQL 参数绑定，`%` 与 `_` 不解释为通配符。

各作品库按 `contentType=cd_album|asmr|radio` 分别查询，刚建档且没有副本的作品也能列出。可额外指定 `packageKind=directory|cd_dump` 筛选至少持有一个对应副本的作品，同类型的多个包仍只返回一次。副本标记在[作品包导入](work-packages.md)时选择。

`limit` 为1—100，默认50。按稳定作品编号升序，用响应 `nextAfter` 作为下一请求的 `after`；结束为 null。分页不是固定快照，创建或编辑可能改变后续结果；切换筛选必须清空旧分页并从头读取。无总数、创建时间排序或“播放全部作品”承诺。未知、重复、空查询参数及非法值返回400。

## 存储、迁移与验证

SQLite `026_works.sql` 新增作品、外部编号、署名与标签索引；业务合同归 `works.Repository`，SQLite 后端执行同一事务内的资料与索引发布。已纳入 `storage.Backend` 和生成的持久化 RPC 客户端；外部存储制品需配套构建。数据库备份继续覆盖整库，作品资料无需另设缓存文件。

针对性验收包括 SDK／注册表校验、作品重开持久化、账号隔离、并发修订、幂等、筛选分页、025→026迁移和HTTP／Schema校验。Web 提供手工资料入口，浏览器验证由 Web 仓库维护。

分碟资料随作品文档持久化。HTTP 合同测试可用 `go test -count=1 -run '^Test(WorkDisc|CDDisc|CDAlbumDraft)' ./tests/contract/api` 复验。CUE 解析见 [SDK 说明](../../sdk/cuesheet/README.md)。作品列表省略分碟，编辑或播放前应读取完整详情。
