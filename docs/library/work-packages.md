# 作品包导入

作品包导入读取 Server 已授权的来源目录。CD 专辑从 CD 专辑插件自身的抓轨来源选择目录，ASMR 与电台从各自可用的文件来源选择目录。已有的包按原来源实例读取。

## 配置 CD 抓轨目录

在 Server 的 `resourceLocations` 声明存放抓轨文件的位置，将它的子目录授权给 CD 专辑实例，再在该实例的目录设置中选为音乐根。下面的 YAML 片段把 WebDAV 上的 `rips` 目录设为初始音乐根。已通过管理界面保存过目录设置的实例，可在界面选取同一位置。

```yaml
resourceLocations:
  - {id: albums, protocol: webdav, root: 'https://dav.example.net/music/', username: reader, passwordEnv: MUSICFS_DAV_PASSWORD}
plugins:
  - pluginId: musicfs.plugin.content.cd_album
    enabled: true
    instances:
      - instanceId: b2a29f99-13d2-5345-b074-3f41be3cd3b0
        enabled: true
        permissions:
          readDirectories: ['resource://albums/rips']
        config:
          musicRoots:
            - {id: discs, name: CD 抓轨, path: 'resource://albums/rips'}
```

本地、SMB、NFS、FTP 和 WebDAV 位置都可以保存包含音轨、CUE、日志和封面的完整目录。HTTP(S) 位置的虚拟根只列出配置 URL 指向的一个文件。客户端选择来源、根和相对目录，由宿主调用该位置的资源获取插件。[各协议的位置配置](../plugins/plugin-configuration.md#服务端可读位置)

## 创建专辑时的目录草稿

创建 CD 专辑前，可通过 `GET /api/v1/cd-album-draft/package-sources` 列出 CD 抓轨来源，使用 `GET /api/v1/cd-album-draft/package-directories` 选择授权目录。草稿只读取候选 CUE、日志和封面的正文，完整音轨在作品包预览、导入及播放时读取。

`POST /api/v1/cd-album-draft/inspect` 接受 `{providerInstanceId,rootId,path,kind:"cd_dump"}`，返回供编辑的标题、简介和署名。有效 CUE 的碟名、表演者、实际曲号与曲名用于填写资料，缺少碟名时取目录名。多份 CUE 的曲目分组列出。可核验的单碟 EAC 日志扇区表产生 `discToc`。命名为 cover、front、folder、封面或ジャケット的 JPEG、PNG 或 GIF 图片会转为最长边 768 像素、最多 512 KiB 的 JPEG 草稿封面 `coverImage`。用户确认创建时才保存资料。

## 使用流程

1. 在对应来源实例的目录设置中选择服务端已授权的位置。
2. 进入作品详情，选择导入副本，指定普通目录或 CD 抓轨副本，再选择可用的来源、授权根和文件夹。
3. 查看完整目录树和目录／音轨／附件数量；确认后一次保存。
4. 在详情选择包，展开目录，播放单条音轨或明确选中的目录，预览或下载附件。
5. 文件变更后重新选择同一位置导入，更新原包及修订，不创建重复包。

包边界由用户选择，不自动按 RJ 或专辑名猜测。目录、空目录、正篇／特典、有／无 BGM、WAV／MP3 副本均原样保留，路径数字自然排序。音乐可用相同流程保留 CD1／CD2 目录，目前没有独立发行或碟片实体。识别到的音频按完整文件播放；CUE、字幕、抓轨日志等作为附件保存，不生成分段音轨或同步字幕。

副本类型 `kind` 为 `directory`（普通目录）或 `cd_dump`（CD 抓轨副本），描述文件包的来源形式。CD 专辑和 ASMR 音声都可以同时拥有抓轨副本和普通目录副本。抓轨文件可来自手工抓轨或下载；本功能不读取实体光盘，不根据 CUE 或文件名自动认定抓轨来源。

确认归属后，ASMR、电台音轨各自在本类作品中浏览；CD 专辑可在作品资料中开启 `showInTrackList`，使全专辑已导入音轨同时进入普通音乐。副本的 `kind` 记录文件归档形式。作品、包、音轨、附件和既有歌单保持原身份。[曲库查询](catalog-query.md#普通音乐范围)

## API 与响应

以下路径均以 `/api/v1/works/{id}` 为前缀，仅能访问曲库作品。无登录返回401，他人作品或包返回404。精确字段见 [OpenAPI](../contracts/openapi.yaml)和[HTTP Schema](../contracts/http.schema.json)。

| 方法与路径 | 输入／结果 |
| --- | --- |
| `GET /package-sources` | 返回可用的目录来源及授权根的 ID、名称 |
| `GET /package-directories` | 必需 `providerInstanceId/rootId/path`；返回当前路径和直接子目录 |
| `POST /package-previews` | 必需 `{providerInstanceId,rootId,path,kind}`；返回 `previewId/expiresAt/package/counts/warnings` |
| `POST /packages` | `{previewId}` 及 `Idempotency-Key`；确认导入并返回包 |
| `GET /packages` | `{items:[...]}`；返回保存的树及当前匹配资产的音轨 |
| `GET /packages/{packageId}/attachments/{nodeId}` | 安全预览；`?download=1` 下载原件 |

`path` 是使用 `/` 的授权根相对路径，根目录为 `.`。拒绝绝对路径、上跳、反斜杠、特殊控制字符及符号链接／链接祖先。目录选择最多返回1000个直接子目录，超限报错，不截断或伪装完整列表。

包包含 `packageId/workId/kind/providerInstanceId/rootId/relativePath/name/revision/importedAt/nodes`。节点包含稳定 `nodeId/parentId`、包内 `path/name`、`kind/order`、MIME和大小；节点种类为 `directory/audio/attachment`，与包的副本类型分别表达不同含义。音频带 `sourceTrackId/assetId/track`；资产或文件版本不再匹配时 `track` 为 null。附件带 `attachmentKind`，值为 `image/text/download`。内部根身份、文件版本、资源引用及服务器绝对路径不发送到浏览器。

预览节点 ID 使用当前相对路径，确认后才分配持久节点 ID。客户端不能将预览 ID 用作附件读取或播放身份。预览不创建来源曲目；只有确认后的音轨才能进入播放链。

## 完整性、身份与重试

宿主先完成授权范围内的遍历与格式识别，再交给内容插件的 `PackageOrganizer` 决定完整显示顺序。插件不能增加／删除路径、放宽权限或写数据库。包始终递归读取，最多5000节点、32层、总路径2 MiB；来源的隐藏项、`.nomedia` 与排除规则仍生效，但普通扫描的递归／深度设置不截断作品包。超限、读失败、遍历中变更都拒绝整个方案。

确认绑定预览的根身份、来源配置修订、目录及文件版本、作品修订和已有包修订。确认期间再次检查完整快照，目录来源为音频分配与常规扫描相同的身份，宿主探测音频后在同一事务发布包、音轨及幂等结果。来源扫描持有发布租约时拒绝导入，防止旧扫描覆盖新数据。包外曲目保留原有状态。

同曲库、来源、根和相对位置对应同一包；同一位置不能同时归入该用户的不同作品。每个作品最多64包。未变路径保留节点 ID；重导入时可明确识别为同一来源文件的音轨移动保留节点 ID。复制产生的新文件、歧义硬链接和整个包根移动不保证原身份，当前没有移动包根的重定位操作。移出包的节点从树移除，但不删除来源曲库中的曲目。

重新导入同一位置可显式修改副本类型，包 ID 与来源音轨身份保持稳定，包修订递增；旧确认的幂等回执保留当时类型。`GET /api/v1/works?packageKind=cd_dump` 按当前包类型筛选作品，不限定内容类型，同一作品有多个抓轨包也只返回一次；可以和 `contentType/tag/q/credit` 取交集。

预览在内存保留15分钟，每用户最多4个待确认预览，全局32个，同时最多4个导入／预览操作。重启后未确认预览失效；确认结果及其幂等信息在数据库保存24小时，响应丢失应以相同预览 ID、相同幂等键重试，不先换键重做。未知结果在 Web 中锁定参数；明确资源变化或修订冲突后重新预览。

目录浏览最多 30 秒，CD 草稿检查最多 90 秒。完整作品包的预览和确认各允许 15 分钟，以便在远端逐字节核对专辑。预览和确认校验 Origin，请求正文最多 64 KiB。作品资料不会被文件名或音频标签覆盖，包重导入不修改作品资料修订。SQLite `027_work_packages.sql` 新增包表，完整树作为有界文档与关联音轨、既有幂等表回执原子保存。`028_work_package_kinds.sql` 增加副本类型索引，并将旧包和对应导入回执补为 `directory`；不在业务代码增加旧库兼容分支。

## 附件与生命周期

附件保存源文件的版本引用。每次打开重新校验作品所有者、来源权限、路径与固定版本。本地文件由受保护的句柄提供，远端文件经资源获取插件生成临时只读快照，内容摘要须与导入时一致。读取器持有来源租约，关闭或取消时释放资源。文件替换、离线或权限不足时返回错误。

UTF-8 文本最多1 MiB，以纯文本预览；PNG／JPEG／GIF 最多16 MiB、4000万像素。Web 获取并验证后以本地对象 URL 展示图片，关闭预览即释放。PDF、SVG、WebP、未知文件和非 UTF-8 文本可下载，不作为页面脚本执行。下载使用附件响应及原文件名，交付期限30秒；不保证无限时的大文件传输。附件读取不等于自动设置作品封面。

## 验证与剩余范围

存储测试覆盖重开持久化、稳定身份、令牌认证、幂等、事务回滚、修订冲突、来源扫描互斥、并发导入、包数限制及旧库迁移。HTTP 合同测试覆盖本地目录的精确观察、嵌套树、音频关联、附件、源变更拒绝与授权。WebDAV 端到端测试通过 CD 专辑实例读取 CUE 和封面，确认预填草稿时音轨正文读取次数为零，并验证重扫后仍能从作品包播放、同大小替换的附件会被拒绝。Web 的模拟接口测试覆盖失败重试、未知确认结果、目录分组与附件；真实 Server 浏览器测试覆盖 WAV 播放、PNG 显示、中文文本／下载、重导入和重启持久化。

尚未提供自动包发现、目录监听同步到作品树、人工树编辑、包删除／迁移、自动 RJ 资料抓取、内容版本关系、CUE 分段、作品封面绑定及作品续听。普通来源扫描可更新曲库，但不能视为作品包树已自动更新。
