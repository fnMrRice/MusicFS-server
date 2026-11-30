# 个人歌单：绑定、出处与隐藏

个人歌单支持本地追加、[远程快照](remote-playlists.md)绑定、嵌套组合与独立隐藏意图。用户还可关联本人可写的网易云歌单。此后新增歌曲时，服务端可将曲库中匹配的网易云版本追加到远程歌单。聚合规则、隐藏和排序在 MusicFS 内生效。[账号歌单与关联](source-playlists.md)

## 有序绑定和稳定身份

登录后 `POST /api/v1/playlists` 创建歌单，必需name和bindings。名称去两端空白后1—256个Unicode字符，不作为身份。bindings有序，每项kind为以下之一：

| kind | 输入 | 含义 |
| --- | --- | --- |
| local | entries 数组，每项带 source | 本人曲目。曲目可以没有播放来源 |
| remote | targetId为本人已显式导入的远程歌单ID，entries空 | 引用其当前本地快照；不会自动访问远端 |
| playlist | targetId为本人另一个个人歌单ID，entries空 | 引用该歌单构建后的固定子快照 |

例如创建一个手动列表：

```json
{"name":"我的歌单","bindings":[{"kind":"local","entries":[{"source":{"trackId":"曲目编号"}},{"source":{"trackId":"另一首曲目编号"}}]}]}
```

省略新绑定或新条目的编号时由宿主生成。编辑时保留已有的 bindingId、entryId 和 trackId。用 `PUT /playlists/{id}` 提交 `expectedRevision/name/bindings` 调整顺序，旧修订返回 409。

本地条目和收藏保存规范曲目 ID，播放时读取曲目的当前默认来源。无来源曲目也可加入歌单。数据库迁移保留已有条目的顺序、加入时间和隐藏意图。远程快照独立记录平台提供的出处。

本地歌单条目的可选 `addedFrom` 记录这首歌从哪里加入该歌单。例如从搜索结果添加时可填写 `{"kind":"search","query":"现场版"}`。从歌单、专辑或歌手页面添加时可填写 `kind`、MusicFS 资源编号 `id` 和当时的显示名称 `name`。已知平台资源时，可同时填写 `providerInstanceId` 和平台原始编号 `platformId`。缺少原添加页面的条目省略这个字段。

向关联的网易云歌单投递新增曲目后，MusicFS 用平台返回的成员加入时间确认这次添加。浏览该账号和歌单的曲目页时，匹配的条目返回 `items[].addedFrom`。平台已有成员、无法确认加入时间的成员以及删除后在平台重新加入的成员，均不会继承此前的出处。

创建或编辑本地绑定时，各成员可分别提交 `entries[].addedFrom`。通过 `POST /playlists/selection` 或 `POST /playlists/{id}/selection` 批量创建、追加时，顶层的 `addedFrom` 应用于本次选择的成员。保留 `entryId` 的重排、重试和嵌套歌单重建均保留原添加页面。聚合行读取第一个有记录的可见贡献的 `addedFrom`。全部隐藏时按贡献顺序读取。每个贡献的具体记录可从 `provenance[].addedFrom` 查看。

每个歌单最多128个绑定、显式追加总数最多10000；图最多128个个人歌单、深度16，展开贡献最多20000。HTTP仍采用既有64 KiB控制请求上限，没有因为理论条目上限放宽上传预算。普通创建、编辑、重建及隐藏修改都要求Cookie、允许Origin和8—128字符幂等键，24小时内同键同规范参数重放原结果，异参数冲突。

## 三种修订与固定分页

`ruleRevision` 从1开始，记录名称和绑定修改；`hideRevision` 从0开始，记录隐藏意图修改；`snapshotRevision` 从0开始，指向最后构建结果。三者相互独立。`GET /playlists/{id}` 和 `GET /playlists?after=…&limit=50` 返回规则及stale状态，limit为1—100。列表不固定跨页快照；子快照、远程本地快照、匹配或隐藏变化会使相关结果需要重建。

`POST /playlists/{id}/rebuild {"expectedRuleRevision":1}` 在事务内固定规则、隐藏、当前人工匹配修订和子快照依赖。返回快照收据：playlistId、revision、ruleRevision、hideRevision、matchingRevision、dependencies、needsConfirmation、createdAt；不一次展开所有贡献。有效输入未变时可复用原不可变快照，同键重放仍返回原收据。

`GET /playlists/{id}/snapshots/{revision}?offset=0&limit=50` 按固定本地修订分页，只返回至少一个贡献未隐藏的条目。offset是可见条目序号，position保留原聚合位置，隐藏后可能不连续；nextOffset为空表示结束。每次读取仍检查来源所有权，持有历史编号不绕过权限。旧快照不会因后来的规则、匹配或隐藏修改而重写。

桌面可传 `order=addedDesc`，按成员加入已发布歌单的顺序从新到旧分页，`position` 对应可见条目在该顺序下的零基排名。成员跨修订连续存在时保留加入先后，调整绑定位置、嵌套歌单重排及隐藏操作均保留此顺序。成员退出已发布快照后再次出现时视为新加入。同一修订一起加入的成员按首次发布时的原位置倒序排列。普通歌单的 `addedAt` 是成员首次进入当前连续发布区间的时间。历史记录只从该区间首个快照的发布时间回填，时间未知时省略。收藏与最近播放使用条目的创建时间。未指定排序时，最近播放仍按最近一次播放时间排列。

聚合按绑定顺序和原出现顺序展开。多个来源、子歌单或远程出处指向同一库内曲目时，展示为一个成员。未入库的远程曲目按其平台条目标识聚合。每个成员保留完整的绑定路径、原歌单、原条目编号及隐藏状态。选择「下一首播放」时，个人歌单中的曲目按版本 0 进入本机队列。

## 隐藏意图与确认

`GET /playlists/{id}/hidden-rules` 返回独立revision与规则。`POST` 同一路径必填 `expectedRevision/source`，scope省略时为allSources；可选范围如下：

- allSources：隐藏当前已知关联成员的所有出处，不传bindingPath/entryId。
- binding：提供完整bindingPath，限制该绑定及其下游贡献，不传entryId。
- entry：同时提供完整bindingPath与原entryId，仅限制一次实际出现。

隐藏普通曲目时提交条目中的 trackId。隐藏显式贡献时提交对应的来源编号。锚点及指定出处必须在当前组合中实际存在；全曲隐藏不会删除来源，也不会更改播放权限。只要去重条目仍有一个未隐藏的贡献，它仍可见。

整曲隐藏跟随规范曲目。绑定或单次出现的规则按绑定路径和原条目编号生效。调用 `PUT /playlists/{id}/hidden-rules/{ruleId}` 并提交 `expectedRevision/active/confirm` 可修改规则。移除绑定只会移除相应贡献。

每个歌单最多1024条隐藏规则，用户应根据最新hideRevision操作。

`GET /playlists/{id}/changes?after=0&limit=50` 返回create/edit/hide/changeHidden审计，记录ruleRevision、hideRevision与可空ruleId。after为上页nextAfter十进制序号，limit1—100；重建快照与人工规则变更分开，不伪造远端写回记录。

## 运行边界

不增加新的YAML开关。本地引用沿用Provider授权，远程引用必须先[显式导入与同步](remote-playlists.md)；聚合重建不会联网同步。禁用在线实例后，已有本地远程快照和本人聚合历史仍可读取。原始WAV播放、Range与停止沿用既有播放接口，隐藏只是歌单展示规则，不是禁止播放来源。

公开模型见 [OpenAPI](../contracts/openapi.yaml)与 [HTTP Schema](../contracts/http.schema.json)。网易云关联歌单支持追加歌曲，真实账号授权和写入的验收范围见[账号登录](../providers/platform-login.md)。
