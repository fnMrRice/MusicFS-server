# 插件配置数据库与目录管理

Local Files 的目录列表、名称、扫描默认值和监听设置由管理接口维护，持久化到 Server 管理的 `dataRoot/providers/plugin-config.sqlite`。具体建库、迁移及读写由所选数据库插件提供，SQLite 实现位于 `plugins/database/sqlite/state`；配置预加载只读，写入初始化在宿主取得数据锁后进行。数据库按插件 ID 与实例 ID 隔离；普通来源、刮削和音频插件不拿数据库文件路径、连接串或任意 SQL 权限。YAML 继续管理部署信息、启用开关和显式目录访问权限；未显式配置权限时使用下述默认授权。

上述路径属于默认 SQLite 布局，选择 `storage.backend: postgres` 时，私有配置保存在同一个 PostgreSQL 库的 `musicfs_plugin_values` 表中，重启后的只读预加载使用相同的连接配置。目录配置接口适用于可信注册声明了 `Directories` 的 Provider；Local Files 是默认实现。导入 Schema 与默认值来自插件自己的配置声明，逐目录合并、监听、写回根校验和管理权限统一按目录能力执行。注册新的目录插件时仍须提供对应的运行工厂，并遵守相同的实例配置和目录权限约束。

## 部署授权

### 服务端可读位置

在部署 YAML 的顶层配置 `resourceLocations`。每个位置有独立 ID，由声明对应协议的「资源获取」插件打开。

| 插件 | protocol | root 的含义 |
| --- | --- | --- |
| 本地文件读取 | `file` | 服务端本机目录 |
| NAS文件读取 | `smb`、`nfs` | SMB 共享名或 NFS 导出目录 |
| HTTP文件读取 | `http`、`https` | 一个文件的完整 URL，目录选择器将该文件显示为位置的唯一子项 |
| FTP文件读取 | `ftp` | FTP 账号可见的绝对目录 |
| WebDAV文件读取 | `webdav` | WebDAV 集合的完整 HTTP(S) URL |

```yaml
resourceLocations:
  - {id: collection, protocol: file, root: /srv/music}
  - {id: albums, protocol: smb, host: nas.example.net, root: Music, username: musicfs, passwordEnv: MUSICFS_NAS_PASSWORD}
  - {id: archive, protocol: nfs, host: nas.example.net, root: /exports/music, uid: 1000, gid: 1000}
  - {id: concert, protocol: https, root: 'https://media.example.net/live/concert.flac'}
  - {id: incoming, protocol: ftp, host: ftp.example.net, root: /music, username: reader, passwordEnv: MUSICFS_FTP_PASSWORD}
  - {id: library, protocol: webdav, root: 'https://dav.example.net/music/', username: reader, passwordEnv: MUSICFS_DAV_PASSWORD}
plugins:
  - pluginId: musicfs.plugin.source.localfiles
    enabled: true
    instances:
      - instanceId: b1548e96-3081-5c9c-8376-bf290e369d51
        enabled: true
        permissions:
          readDirectories: ['resource://collection', 'resource://albums/Concerts', 'resource://archive', 'resource://concert', 'resource://incoming/Concerts', 'resource://library']
        config:
          musicRoots:
            - {id: live, name: 现场录音, path: 'resource://albums/Concerts'}
```

FTP 默认为被动模式、TCP 21，省略账号时使用匿名登录。FTP 和 WebDAV 都支持读取普通文件、逐层列目录和按类型分页筛选。将 `resource://incoming/Concerts` 授予来源实例后，它只能从该 FTP 子目录向下浏览。FTP 的权限边界还依赖服务端导出和账号可见范围，部署时使用限定到导出目录的只读账号。

WebDAV 的协议和端口写在集合 URL 中，可用 `username` 和 `passwordEnv` 配置 Basic 认证。固定 HTTP(S) 文件的位置直接指向最终 URL，文件名取自路径末段；此模式拒绝重定向，Basic 认证仅用于 HTTPS。管理接口返回位置引用，列表中的文件大小仅在远端提供时显示。

在线来源使用平台解析的临时 CDN 地址。音频打开时，宿主按实例、任务和平台核准每一跳的目标，HTTP 读取插件传输文件。部署的固定文件位置与平台内置的 CDN 授权分别管理。

`file.root` 是服务端路径，相对路径以 YAML 所在目录为基准。`smb.root` 是共享名，子目录在来源授权中指定。SMB 2/3 默认使用 TCP 445，支持通过 `passwordEnv` 引用环境变量和通过 `domain` 指定域。NFSv3/TCP 的 `root` 是导出路径，`port` 指 rpcbind 端口，默认 111。mountd 和 NFS 服务端口由同一主机的 rpcbind 返回，AUTH_SYS 使用配置的 UID/GID。 省略 UID 或 GID 时，对应值为 65534。

显式配置位置后，来源只能选择已声明的位置。省略实例的 `permissions` 时可从全部已声明位置选择，实例的 `permissions.readDirectories` 可以把范围缩小到子目录。顶层 `resourceLocations: []` 禁止读取所有目录。保存来源设置不能新增位置或扩大授权，部署位置变更需重启服务端。SMB 和 NFS 均可直接连接，现有系统挂载点也可以使用 `file`。普通曲目在 NAS 上通过只读快照播放，限制与验证范围见 [NAS 文件读取](../design/nas-providers.md)。

### 未配置全局位置的部署

```yaml
plugins:
  - pluginId: musicfs.plugin.source.localfiles
    instances:
      - instanceId: b1548e96-3081-5c9c-8376-bf290e369d51
        permissions:
          readDirectories: ['D:\Music', 'Z:\SharedMusic']
        config: {}
```

该片段用于已发现随包插件的配置。没有选择音乐目录时，实例处于 `pending_configuration`，Server 仍可启动。授权目录本身不会自动加入曲库；实际音乐目录由接口选择，可以是授权目录或其子目录。相对授权路径以 YAML 所在目录为基准；接口新增目录必须提交 Server 上的绝对路径。

「插件管理」摘要中的“n 个允许访问的目录”统计上述有效授权根，包含当前不可读的授权项，不是已添加音乐目录数量，也不递归统计子目录。统计由掌握部署权限的宿主提供，待配置、禁用或 Worker 未运行时仍可显示。添加、编辑或移除 `musicRoots` 不改变已经确定的授权范围；未选中的授权路径不会为统计而交给 Worker。

未提供 `permissions` 的 Local Files 实例默认允许当前 **Server 运行用户**的 Music 目录：Windows 为 `%USERPROFILE%/Music`，其他平台为 `~/Music`；这不是远程 Client 用户的目录。原 YAML `musicRoots` 路径继续提供兼容授权。显式 `permissions.readDirectories` 完整替换这些默认授权及下面的探测结果，不自动合并；`permissions.readDirectories: []` 明确禁止文件访问。接口不能修改 permissions，也不能修改插件程序路径。

Windows 上，使用默认权限的实例首次启用并启动 Server 时，宿主检查每个逻辑磁盘根目录下的固定目录名：`Music`、`NeteaseMusic`、`CloudMusic`、`QQMusic`、`Kugou`、`KuwoMusic`，例如 `D:\Music` 与 `E:\NeteaseMusic`。仅将存在且可读的目录加入允许范围；与 `dataRoot`、`mediaRoot` 或 `cacheRoot` 重叠的探测路径排除。该过程只检查这些候选目录，不递归搜索整盘，不读取音乐内容，也不自动启动扫描。

探测结果按实例持久化到 `plugin-config.sqlite` 的宿主专用键 `host-default-read-directories`，没有找到目录也保存空结果。后续读取配置和重启使用已有结果，不重复探测；其他平台不探测磁盘根目录。默认授权及探测结果不写回 YAML。新增默认允许目录不会添加或恢复 `musicRoots`，也不会导入音乐；用户仍须通过管理接口选择实际音乐目录，再发起导入。

旧 `musicRoots/importDefaults/watch` 作为数据库尚未保存时的初始值，首次接口保存写入完整设置快照；后续以数据库为准，包括主动清空的目录列表。未选择实际音乐目录时，即使存在默认授权，实例仍处于 `pending_configuration`。

调整 YAML 授权需重启。若授权缩小，数据库设置保留，但越界实例进入待配置且不启动；可通过接口移除越界目录。宿主在设置校验和启动阶段检查路径，在实际读取时从授权目录句柄相对打开所选目录，拒绝通过符号链接或 junction 逃逸。该约束覆盖宿主提供的文件访问接口，不是对插件进程自身 OS 权限的沙箱承诺。

## 管理接口

管理员可在目录浏览接口显式传入 `kind=all` 列出文件和目录，`kind=file` 只列普通文件，`kind=directory` 只列目录。每项返回 `kind`，文件长度已知时附带 `sizeBytes`。列表仅包含直接子项，涵盖非音频文件，分页时须继续传相同的 `path` 和 `kind`。例如浏览上述 NAS 目录可请求 `GET /api/v1/admin/plugin-instances/b1548e96-3081-5c9c-8376-bf290e369d51/directories?path=resource%3A%2F%2Falbums%2FConcerts&kind=all`。省略 `kind` 时沿用下述目录选择器响应。

先调用 `GET /api/v1/admin/plugin-instances/{instanceId}/directories` 查看允许访问的根目录。省略 `path` 时响应的 `path`、`parentPath` 均为 `null`。每项包含名称、路径及可用状态。已配置位置的路径使用 `resource://位置ID/子目录`，旧式本地授权使用服务端绝对路径。离线或不可读的授权根仍显示为 `available: false`。实例处于 `pending_configuration` 时也可浏览。

将选中项的路径作为 URL 编码的 `path` 查询参数请求同一接口。目录选择器省略 `kind`，逐层展示允许根的直接子目录。`parentPath` 最多回到所属授权根，在根本身为 `null`。保存时服务端复核目录权限及与数据、媒体、缓存根的隔离。

响应和每个目录项还包含 `configuredRootId`：已选择的目录返回其音乐根 ID，否则为 `null`；根列表页的顶层值为 `null`。客户端据此保留目录身份、避免重复添加，编辑中先移除再选回时可复用原 ID 并省略 path。Server 按规范路径、符号链接目标及 Windows 不区分大小写规则匹配；保存同一目录到多个 ID 会被拒绝。

查询接受可选的 `path`、`kind` 与 `cursor`，并拒绝空值、重复字段、未知字段及无效编码。路径应沿用上次响应的值。服务端从授权根句柄相对打开子项，拒绝越界访问。权限不足返回 `ACCESS_DENIED`，目录不可读取或链接逃逸返回 `SOURCE_UNAVAILABLE`。

每页最多检查 100 个原始条目，再按类型筛选。`items: []` 仍可能带 `nextCursor`，继续传相同的路径和筛选条件，直到 `nextCursor: null`。游标绑定实例、路径、类型筛选、配置修订和目录修改时间。收到 `CURSOR_EXPIRED` 时重新打开当前目录。条目沿用文件系统顺序，游标偏移最多 100 万条。响应带配置 ETag 和 `Cache-Control: no-store`。

先读取 `GET /api/v1/admin/plugin-instances/{instanceId}/configuration`，取返回的 ETag，然后调用同路径的 PUT：

```json
{
  "musicRoots": [
    {"id": "collection", "name": "我的收藏", "path": "D:\\Music\\Collection", "importDefaults": {"recursive": false, "maxDepth": 0}}
  ],
  "importDefaults": {
    "recursive": true,
    "maxDepth": 0,
    "importLyrics": true,
    "skipHidden": true,
    "respectNoMedia": true,
    "excludePatterns": []
  },
  "watch": {
    "enabled": true,
    "debounceMs": 1000,
    "maxDelayMs": 10000,
    "fullRescanSeconds": 3600
  }
}
```

使用登录令牌、`If-Match` 与 `Idempotency-Key`。GET 继续返回脱敏配置与可写字段 Schema，不公开真实磁盘路径；普通 Provider 接口也只公开根 ID 和名称。设置字段省略时保留，musicRoots/watch/importDefaults 提交时整组替换。已有根可以省略 path 改名；同一根 ID 不可换绑目录。新增目录须存在且可访问。空 musicRoots 表示移除全部目录，实例恢复待配置，不删除已有曲库记录。

GET 返回每个 `roots[]` 条目的完整有效设置 `importDefaults`。PUT 的 `musicRoots[].importDefaults` 是可选覆盖，使用与实例 `importDefaults` 相同的字段和校验：插件默认 → 实例默认 → 目录覆盖 → 单次扫描请求覆盖。更新已有目录时省略此字段会保留其设置。新目录省略时继承实例默认值。目录配置随完整快照持久化，重启后保持；该目录的遍历、文件通知和缺失对账使用同一有效范围。Web 的目录编辑器使用该目录的有效设置初始化表单。

保存返回 202 与 operationId，Server 排空旧实例、重建访问授权和监听器，再更新能力；通过插件操作接口读取实际应用结果。持久化成功与实例就绪是不同阶段。Local Files 配置修改不会回写 YAML，即使 YAML 文件只读也可保存；全局插件开关及其他插件设置仍走既有 YAML 流程；停用只保存开关，重启 Server 后生效。配置重建使用当前运行开关，不提前应用待重启停用。

配置修订由 YAML 字节、各本地实例数据库配置修订和生效的默认授权快照修订共同产生，仍为 64 位十六进制字符串。客户端应视其为不透明值。默认授权不改变现有配置 API、目录或导入参数字段。数据库事务与持久操作日志支持重试和重启恢复；保存中断后按实际持久化结果恢复，不把旧请求重新覆盖到新设置上。

## 插件数据库接口

当前 Local Files 的插件宿主提供 `host.database.get` 和 `host.database.compareAndSet`，沿用 SDK 的 StateRequest/StateValue：key、revision 与 value，value 是 JSON 文档的字节数组，wire 沿用 Base64 编码。不存在的键返回 revision=0；写入必须匹配当前修订，成功加一。键限 1—80 个小写字母、数字、下划线、连字符，值不超过 512 KiB。调用不能指定插件、实例、数据库路径或 SQL，命名空间来自启动时绑定的实例。

插件可独立读写普通配置键；`host-` 前缀为宿主保留，其中 `host-configuration` 是上述管理设置，只允许插件读取，`host-default-read-directories` 由宿主保存首次默认目录探测结果。插件不能自行写入这些键扩大授权；实际音乐目录、扫描默认值与监听设置的修改必须经过管理接口，防止直接数据库写入绕过校验和生命周期。旧 host.state 接口仍维护曲目身份状态，保持原有作用域。其他角色的宿主尚未接入这两个数据库方法。

数据库存放在已有 providers 备份范围内。迁移部署时应使用停服备份/恢复流程，同时保留 YAML、主数据库、providers 状态与插件配置数据库。

## 界面约定

「设置 → 音乐源」的「本地音乐」标题右侧提供「添加本地目录」；下方只列已添加目录，每行提供删除与编辑。添加只选择授权根及子目录，不在添加流程取消已有目录。编辑只改目标目录的名称和查找选项；删除只移除目录配置，保留授权、磁盘文件和已有曲库记录。

递归默认开启、深度为 0（不限）；关闭时保存 `recursive:false/maxDepth:0`。高级选项默认跳过隐藏内容并遵循 `.nomedia`；深度 1—64 限制进入的子目录层数。规则用于实际扫描，不改变授权。取消不保存；保存只更新该目录配置并保留其他目录、歌词导入和排除规则，不自动扫描。
