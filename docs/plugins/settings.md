# 插件声明式设置

`sdk/pluginsettings` 定义可由 Web、桌面或其他客户端渲染的设置页面。插件提供页面标题、说明、字段和动作声明；客户端不按插件 ID 或字段名称硬编码控件。渲染层支持 `text`、`number`、`checkbox`、`select`、`multiselect` 和 `directoryList` 字段，以及 `actions` 中的按钮。数字输入可声明 `min`、`max`，选择框声明 `options`，所有字段包含 `defaultValue`。

标题、标签和说明可附 `localizedTitles`、`localizedLabels`、`localizedDescriptions`，键为语言标记。未命中翻译时显示插件默认文案。声明中没有脚本、HTML、宿主命令或动作 URL，宿主只路由已注册的动作 ID。

宿主 `src/plugins/settings` 在会话权限范围内提供：

- `GET /api/v1/plugin-settings/{pluginId}`：读取声明、本人持久设置修订、有效值和后台任务状态。
- `PUT /api/v1/plugin-settings/{pluginId}`：提交 `expectedRevision`、`schemaRevision` 和 `values`，验证字段类型、范围、选项和未知字段，再调用插件提供的可选 `Validate` 校验，全部通过才写入。成功推进修订，过期写入返回 `CONFLICT`。相同原修订重试不会再次写入，设置保存不按 `Idempotency-Key` 成功重放；响应不确定时重新读取当前设置确认。省略的字段恢复插件默认值，因此客户端保存时应提交所有可写偏好。 设置写入的请求正文上限为 1 MiB。
- `POST /api/v1/plugin-settings/{pluginId}/actions/{actionId}`：提交空对象，使用 `Idempotency-Key`。宿主拒绝未声明动作与任意附加请求字段。

插件管理条目的 `settingsAvailable` 表示存在可显示的设置页面。各设备共享 `<dataRoot>/plugin-config/<pluginId>.yaml` 中的插件设置。管理列表返回 `preference` 与 `configuration` 的字段声明和 `runtime` 中的实际值。网页只提交可写偏好，文件专属配置只读展示。[执行声明](execution.md) 内置录音匹配、编解码及在线刮削插件提供上述页面；进程外插件的自定义设置声明和动作 RPC 尚未实现。

具备 `stream.resolve` 的在线来源提供缓存容量和边下边播两个设置。网易云插件还声明七档播放音质。设置保存后用于新建的播放会话，详见[网络来源播放](../playback/network-sources.md)。

自动识别由标准匹配插件提供标题、文件哈希、指纹候选桶与评分策略，也由插件解释自动开关和分数阈值。宿主只提供当前授权证据、持久任务、分批调度、输入输出校验和候选存储。新增设置提供者可注册声明、可选值校验及任务/动作处理函数；没有后台任务的普通设置页返回 `idle`。

在线刮削的 `sdk/scraper.SettingsProvider` 是可选接口：插件提供设置声明、值校验及 `WithSettings`，按有效值派生本次任务的插件与 HTTP 客户端。成功时二者必须非空，派生过程不能修改共享客户端或传输器；宿主在查询结束或媒体正文关闭后清理本次任务的空闲连接。配置页与查询复用插件自己的声明和校验，宿主不按插件编号解释配置项。内置在线刮削插件使用 `scraper-proxy-v1` 声明独立代理，详见[在线刮削](../metadata/online-scrapers.md)。

人工合并、解除和排除始终是 Server 的录音管理能力，独立于匹配插件、自动开关和分数设置。参见[录音聚合曲库](../library/recording-groups.md)。
